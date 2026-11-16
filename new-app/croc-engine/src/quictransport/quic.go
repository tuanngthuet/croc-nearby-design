// Package quictransport implements Croc's direct UDP transport. Offers and
// channel binding use the key from Croc's confirmed PAKE session. It contains
// no Internet discovery, STUN, DERP, relay dial or persistent device identity.
package quictransport

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net"
	"strconv"
	"sync"
	"time"

	quic "github.com/quic-go/quic-go"
)

var ErrAuthentication = errors.New("Croc QUIC session authentication failed")

const alpn = "croc-direct-quic/1"

type offer struct {
	Address, Fingerprint, MAC string
	Media                     bool
}

func private(ip net.IP) bool {
	return ip != nil && ip.To4() != nil && (ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast())
}
func tag(key []byte, values ...string) []byte {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(alpn))
	for _, v := range values {
		m.Write([]byte{0})
		m.Write([]byte(v))
	}
	return m.Sum(nil)
}
func decode(raw string, key []byte) (offer, error) {
	var o offer
	if len(raw) > 2048 || len(key) < 32 || json.Unmarshal([]byte(raw), &o) != nil {
		return o, ErrAuthentication
	}
	// Never resolve names from a peer offer, even if its MAC is valid.
	host, portText, splitErr := net.SplitHostPort(o.Address)
	if splitErr != nil || !private(net.ParseIP(host)) {
		return o, ErrAuthentication
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port < 1 || port > 65535 {
		return o, ErrAuthentication
	}
	mac, err := hex.DecodeString(o.MAC)
	if err != nil || !hmac.Equal(mac, tag(key, o.Address, o.Fingerprint, mediaLabel(o.Media))) {
		return o, ErrAuthentication
	}
	fp, err := hex.DecodeString(o.Fingerprint)
	if err != nil || len(fp) != 32 {
		return o, ErrAuthentication
	}
	return o, nil
}
func mediaLabel(media bool) string {
	if media {
		return "datagram"
	}
	return "stream"
}
func ValidateOffer(raw string, key []byte) error { _, err := decode(raw, key); return err }

type Listener struct {
	listener *quic.Listener
	offer    string
	key      []byte
	media    bool
}

func (l *Listener) Offer() string { return l.offer }
func (l *Listener) Close() error  { return l.listener.Close() }
func config(media bool) *quic.Config {
	return &quic.Config{EnableDatagrams: media, HandshakeIdleTimeout: 5 * time.Second, MaxIdleTimeout: 15 * time.Second, KeepAlivePeriod: time.Second, MaxIncomingStreams: 1, MaxIncomingUniStreams: -1}
}
func certificate() (tls.Certificate, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return tls.Certificate{}, err
	}
	now := time.Now()
	t := &x509.Certificate{SerialNumber: serial, NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, t, t, &key.PublicKey, key)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, err
}
func Listen(ctx context.Context, ip net.IP, key []byte, media bool) (*Listener, error) {
	if !private(ip) || len(key) < 32 {
		return nil, ErrAuthentication
	}
	cert, err := certificate()
	if err != nil {
		return nil, err
	}
	l, err := quic.ListenAddr(net.JoinHostPort(ip.String(), "0"), &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}, NextProtos: []string{alpn}}, config(media))
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(cert.Certificate[0])
	o := offer{Address: l.Addr().String(), Fingerprint: hex.EncodeToString(sum[:]), Media: media}
	o.MAC = hex.EncodeToString(tag(key, o.Address, o.Fingerprint, mediaLabel(media)))
	raw, _ := json.Marshal(o)
	result := &Listener{listener: l, offer: string(raw), key: append([]byte(nil), key...), media: media}
	// The owner closes the listener; cancellation also interrupts pending Accept.
	context.AfterFunc(ctx, func() { _ = l.Close() })
	return result, nil
}

// Bundle owns a reliable stream and, for screen sessions, QUIC DATAGRAMs.
// Media bytes must use Conn.SendDatagram, never this reliable stream.
type Bundle struct {
	Conn   *quic.Conn
	Stream *quic.Stream
	once   sync.Once
	stop   func() bool
}

func (b *Bundle) Close() error {
	b.once.Do(func() {
		if b.stop != nil {
			b.stop()
		}
		b.Conn.CloseWithError(0, "stopped")
	})
	return nil
}

type streamConn struct {
	*quic.Stream
	bundle *Bundle
}

func (c *streamConn) LocalAddr() net.Addr  { return c.bundle.Conn.LocalAddr() }
func (c *streamConn) RemoteAddr() net.Addr { return c.bundle.Conn.RemoteAddr() }
func (b *Bundle) Connections() []net.Conn {
	return []net.Conn{&streamConn{Stream: b.Stream, bundle: b}}
}
func bind(ctx context.Context, c *quic.Conn, key []byte, client, media bool) (*Bundle, error) {
	fail := func(err error) (*Bundle, error) { c.CloseWithError(1, "session binding"); return nil, err }
	state := c.ConnectionState().TLS
	binding, err := state.ExportKeyingMaterial(alpn, nil, 32)
	if err != nil {
		return fail(err)
	}
	var s *quic.Stream
	if client {
		s, err = c.OpenStreamSync(ctx)
	} else {
		s, err = c.AcceptStream(ctx)
	}
	if err != nil {
		return fail(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	s.SetDeadline(deadline)
	a := tag(key, "client", hex.EncodeToString(binding))
	b := tag(key, "server", hex.EncodeToString(binding))
	var received [32]byte
	if client {
		_, err = s.Write(a)
		if err == nil {
			_, err = io.ReadFull(s, received[:])
		}
		if err == nil && subtle.ConstantTimeCompare(received[:], b) != 1 {
			err = ErrAuthentication
		}
	} else {
		_, err = io.ReadFull(s, received[:])
		if err == nil && subtle.ConstantTimeCompare(received[:], a) != 1 {
			err = ErrAuthentication
		}
		if err == nil {
			_, err = s.Write(b)
		}
	}
	if err != nil {
		return fail(err)
	}
	if media && (!c.ConnectionState().SupportsDatagrams.Local || !c.ConnectionState().SupportsDatagrams.Remote) {
		return fail(errors.New("Croc peer does not support QUIC DATAGRAM"))
	}
	s.SetDeadline(time.Time{})
	result := &Bundle{Conn: c, Stream: s}
	return result, nil
}
func (l *Listener) Accept(ctx context.Context) (*Bundle, error) {
	c, err := l.listener.Accept(ctx)
	if err != nil {
		return nil, err
	}
	return bind(ctx, c, l.key, false, l.media)
}
func Dial(ctx context.Context, raw string, key []byte, expected net.IP) (*Bundle, error) {
	o, err := decode(raw, key)
	if err != nil {
		return nil, err
	}
	host, _, _ := net.SplitHostPort(o.Address)
	if expected == nil || !expected.Equal(net.ParseIP(host)) {
		return nil, ErrAuthentication
	}
	cfg := &tls.Config{MinVersion: tls.VersionTLS13, NextProtos: []string{alpn}, InsecureSkipVerify: true, VerifyConnection: func(s tls.ConnectionState) error {
		if len(s.PeerCertificates) != 1 {
			return ErrAuthentication
		}
		sum := sha256.Sum256(s.PeerCertificates[0].Raw)
		if hex.EncodeToString(sum[:]) != o.Fingerprint {
			return ErrAuthentication
		}
		return nil
	}}
	c, err := quic.DialAddr(ctx, o.Address, cfg, config(o.Media))
	if err != nil {
		return nil, err
	}
	return bind(ctx, c, key, true, o.Media)
}
func IsExpectedClose(err error) bool {
	var e *quic.ApplicationError
	return errors.As(err, &e) && e.ErrorCode == 0
}
