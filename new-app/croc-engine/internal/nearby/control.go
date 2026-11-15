// Package nearby implements connection setup, native Croc file transfers,
// and authenticated TLS control for streaming and legacy sessions.
package nearby

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"strings"
	"syscall"
	"time"
)

const (
	protocolVersion = 5
	controlALPN     = "croc-nearby-control/5"
	sasLabel        = "EXPORTER-croc-nearby-sas-v1"
	maxControlFrame = 64 << 10
)

var (
	ErrAuthentication        = errors.New("nearby peer authentication failed")
	ErrUnverified            = errors.New("nearby verification declined")
	ErrConnectionUnsupported = errors.New("update Croc on both devices to connect before sharing")
)

type Identity struct {
	certificate tls.Certificate
	Fingerprint string
}

// GenerateIdentity creates the certificate material for an individual device.
// Keep the same identity across sessions to preserve trusted-peer pins.
func GenerateIdentity() (Identity, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return Identity{}, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return Identity{}, err
	}
	now := time.Now()
	template := &x509.Certificate{
		SerialNumber: serial,
		NotBefore:    now.Add(-5 * time.Minute),
		NotAfter:     now.AddDate(10, 0, 0),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth, x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return Identity{}, err
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		return Identity{}, err
	}
	return Identity{
		certificate: tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: leaf},
		Fingerprint: fingerprint(leaf),
	}, nil
}

func fingerprint(cert *x509.Certificate) string {
	digest := sha256.Sum256(cert.RawSubjectPublicKeyInfo)
	return hex.EncodeToString(digest[:])
}

type Verification struct {
	Fingerprint string
	DisplayName string
	SAS         string
	Purpose     string
}

type Options struct {
	// CrocDirect uses Croc PAKE when PairingRequired is enabled.
	ConnectionID      string
	ConnectionKey     []byte
	ResolveConnection func(string, string, string) []byte
	CrocDirect        bool
	PairingRequired   bool
	Pairing           func(context.Context, Verification, string) (string, error)

	Identity   Identity
	Client     bool
	Name       string
	LocalToken string
	Purpose    string
	// ExpectedToken ties the control connection to the discovery observation.
	ExpectedToken string
	// PinnedFingerprint is the key explicitly trusted for this peer.
	PinnedFingerprint string
	Trusted           func(Verification) bool
	Verify            func(context.Context, Verification) (bool, error)
}

type hello struct {
	Name              string `json:"name"`
	Token             string `json:"token"`
	WiFiDirect        bool   `json:"wifi_direct,omitempty"`
	WiFiDirectVersion int    `json:"wifi_direct_setup_version,omitempty"`
	Purpose           string `json:"purpose,omitempty"`
	ConnectionVersion int    `json:"connection_version,omitempty"`
}

type frame struct {
	Version int             `json:"protocol_version"`
	Type    string          `json:"message_type"`
	Session string          `json:"session_id"`
	Request string          `json:"request_id,omitempty"`
	Payload json.RawMessage `json:"payload,omitempty"`
}

type Session struct {
	BoundConnectionID string
	secret            []byte

	conn               net.Conn
	crocDirect         bool
	stop               func() bool
	id                 string
	Peer               Verification
	PeerToken          string
	Connection         bool
	SupportsConnection bool
	WiFiDirect         bool
	bluetoothControl   bool
	cleanup            func()
}

func (s *Session) BluetoothControl() bool { return s.bluetoothControl }
func (s *Session) ID() string             { return s.id }

// Open takes ownership of raw. CrocDirect authenticates via native Croc PAKE
// or a key derived from the accepted session. Canceling ctx
// closes the underlying stream for its lifetime.
func Open(ctx context.Context, raw net.Conn, opts Options) (_ *Session, err error) {
	stop := context.AfterFunc(ctx, func() { _ = raw.Close() })
	defer func() {
		if err != nil {
			stop()
			_ = raw.Close()
		}
	}()
	if opts.CrocDirect {
		if opts.Client {
			return openCrocControl(ctx, raw, opts, stop)
		}
		// Media still speaks TLS on the same listener. Inspect without losing bytes.
		if err := raw.SetReadDeadline(time.Now().Add(15 * time.Second)); err != nil {
			return nil, err
		}
		reader := bufio.NewReader(raw)
		first, peekErr := reader.Peek(1)
		if peekErr != nil {
			return nil, peekErr
		}
		raw = &bufferedControlConn{Conn: raw, reader: reader}
		if first[0] != 0x16 {
			return openCrocControl(ctx, raw, opts, stop)
		}
		if opts.PairingRequired {
			return nil, ErrAuthentication
		}
	}
	cfg := &tls.Config{
		MinVersion:             tls.VersionTLS13,
		MaxVersion:             tls.VersionTLS13,
		Certificates:           []tls.Certificate{opts.Identity.certificate},
		NextProtos:             []string{controlALPN},
		SessionTicketsDisabled: true,
	}
	bluetoothControl := strings.HasPrefix(raw.LocalAddr().Network(), "bluetooth")
	if bluetoothControl {
		// Keep the bootstrap handshake small enough for 19-byte ATT framing.
		// File and media connections retain Go's normal curve preferences.
		cfg.CurvePreferences = []tls.CurveID{tls.X25519, tls.CurveP256}
	}
	var conn *tls.Conn
	if opts.Client {
		// Nearby uses self-managed certificates. Authenticate the TLS peer via
		// a pinned fingerprint or a bilateral exporter-code confirmation.
		cfg.InsecureSkipVerify = true
		conn = tls.Client(raw, cfg)
	} else {
		cfg.ClientAuth = tls.RequireAnyClientCert
		conn = tls.Server(raw, cfg)
	}
	handshakeTimeout := 10 * time.Second
	// The 19-byte GATT control framing needs many ATT transactions for a
	// TLS 1.3 handshake, especially with hybrid post-quantum key shares.
	if bluetoothControl {
		handshakeTimeout = 45 * time.Second
	}
	handshake, cancel := context.WithTimeout(ctx, handshakeTimeout)
	defer cancel()
	if err := conn.HandshakeContext(handshake); err != nil {
		var network net.Error
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, net.ErrClosed) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.ErrClosedPipe) || errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.ECONNABORTED) || errors.Is(err, syscall.EPIPE) || (errors.As(err, &network) && network.Timeout()) {
			return nil, fmt.Errorf("TLS control transport interrupted: %w", err)
		}
		return nil, fmt.Errorf("%w: TLS handshake: %w", ErrAuthentication, err)
	}
	state := conn.ConnectionState()
	if state.NegotiatedProtocol != controlALPN || len(state.PeerCertificates) != 1 {
		return nil, fmt.Errorf("%w: TLS peer protocol or certificate chain", ErrAuthentication)
	}
	cert := state.PeerCertificates[0]
	now := time.Now()
	if now.Before(cert.NotBefore) || now.After(cert.NotAfter) {
		return nil, fmt.Errorf("%w: peer certificate validity period", ErrAuthentication)
	}
	remoteFingerprint := fingerprint(cert)
	if opts.PinnedFingerprint != "" && opts.PinnedFingerprint != remoteFingerprint {
		return nil, fmt.Errorf("%w: pinned peer identity changed", ErrAuthentication)
	}
	secret, err := state.ExportKeyingMaterial(sasLabel, nil, 32)
	if err != nil {
		return nil, err
	}
	sessionBytes, err := state.ExportKeyingMaterial("EXPORTER-croc-nearby-session-v1", nil, 16)
	if err != nil {
		return nil, err
	}
	session := &Session{conn: conn, stop: stop, id: hex.EncodeToString(sessionBytes), bluetoothControl: bluetoothControl}
	verification, cancelVerification := context.WithTimeout(ctx, 60*time.Second)
	defer cancelVerification()
	deadline, _ := verification.Deadline()
	if err := conn.SetDeadline(deadline); err != nil {
		return nil, err
	}

	var remote hello
	if err := session.exchange(opts.Client, "hello", hello{Name: opts.Name, Token: opts.LocalToken, WiFiDirect: true, WiFiDirectVersion: wifiDirectSetupVersion, Purpose: opts.Purpose, ConnectionVersion: 1}, &remote); err != nil {
		return nil, err
	}
	if len(remote.Name) > 128 || len(remote.Token) > 128 || (remote.Purpose != "" && remote.Purpose != "connect") {
		return nil, fmt.Errorf("%w: invalid peer hello", ErrAuthentication)
	}
	if opts.ExpectedToken != "" && opts.ExpectedToken != remote.Token {
		return nil, fmt.Errorf("%w: discovery token changed", ErrAuthentication)
	}
	session.Peer = Verification{
		Fingerprint: remoteFingerprint,
		DisplayName: remote.Name,
		SAS:         fmt.Sprintf("%06d", binary.BigEndian.Uint64(secret[:8])%1_000_000),
		Purpose:     remote.Purpose,
	}
	session.PeerToken = remote.Token
	session.Connection = opts.Purpose == "connect" || remote.Purpose == "connect"
	session.SupportsConnection = remote.ConnectionVersion == 1
	session.WiFiDirect = remote.WiFiDirect && remote.WiFiDirectVersion == wifiDirectSetupVersion
	trusted := opts.PinnedFingerprint != "" || opts.Trusted != nil && opts.Trusted(session.Peer)
	var remoteTrusted bool
	if err := session.exchange(opts.Client, "verify_mode", trusted, &remoteTrusted); err != nil {
		return nil, err
	}
	allowed := trusted && remoteTrusted
	if !allowed && opts.Verify != nil {
		allowed, err = opts.Verify(verification, session.Peer)
		if err != nil {
			return nil, err
		}
	}
	var remoteAllowed bool
	if err := session.exchange(opts.Client, "verify", allowed, &remoteAllowed); err != nil {
		return nil, err
	}
	if !allowed || !remoteAllowed {
		return nil, ErrUnverified
	}
	if err := conn.SetDeadline(time.Time{}); err != nil {
		return nil, err
	}
	return session, nil
}

func (s *Session) Close() error {
	s.stop()
	err := s.conn.Close()
	if s.cleanup != nil {
		s.cleanup()
	}
	return err
}

func (s *Session) exchange(client bool, kind string, outgoing any, incoming any) error {
	if client {
		if err := s.Send(kind, "", outgoing); err != nil {
			return err
		}
		return s.Read(kind, "", incoming)
	}
	if err := s.Read(kind, "", incoming); err != nil {
		return err
	}
	return s.Send(kind, "", outgoing)
}

func (s *Session) Send(kind, request string, payload any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	data, err := json.Marshal(frame{
		Version: protocolVersion, Type: kind, Session: s.id, Request: request, Payload: raw,
	})
	if err != nil {
		return err
	}
	if len(data) > maxControlFrame {
		return errors.New("nearby control message is too large")
	}
	packet := binary.BigEndian.AppendUint32(nil, uint32(len(data)))
	packet = append(packet, data...)
	written, err := s.conn.Write(packet)
	if err == nil && written != len(packet) {
		return io.ErrShortWrite
	}
	return err
}

func (s *Session) Read(kind, request string, payload any) error {
	var prefix [4]byte
	if _, err := io.ReadFull(s.conn, prefix[:]); err != nil {
		return err
	}
	n := binary.BigEndian.Uint32(prefix[:])
	if n == 0 || n > maxControlFrame {
		return errors.New("invalid nearby control frame length")
	}
	data := make([]byte, n)
	if _, err := io.ReadFull(s.conn, data); err != nil {
		return err
	}
	var message frame
	if err := json.Unmarshal(data, &message); err != nil {
		return err
	}
	if message.Version != protocolVersion || message.Session != s.id ||
		message.Type != kind || message.Request != request {
		return errors.New("unexpected nearby control frame")
	}
	return json.Unmarshal(message.Payload, payload)
}
