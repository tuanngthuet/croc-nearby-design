package session

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"sync"
	"time"
)

const (
	ControlProtocolVersion = 1
	MaxControlFrameBytes   = 64 * 1024 // 64 KiB max frame per Section 6.2
	SASExporterLabel       = "croc-nearby-sas-v1"
)

// ControlMessageType enumerates Nearby control messages per Section 6.2.
type ControlMessageType string

const (
	MsgHello            ControlMessageType = "hello"
	MsgCapabilities     ControlMessageType = "capabilities"
	MsgVerify           ControlMessageType = "verify"
	MsgPing             ControlMessageType = "ping"
	MsgClose            ControlMessageType = "close"
	MsgTransferOffer    ControlMessageType = "transfer_offer"
	MsgTransferAccept   ControlMessageType = "transfer_accept"
	MsgTransferReject   ControlMessageType = "transfer_reject"
	MsgTransferCancel   ControlMessageType = "transfer_cancel"
	MsgRouteOffer       ControlMessageType = "route_offer"
	MsgRouteResult      ControlMessageType = "route_result"
	MsgCrocInvitation   ControlMessageType = "croc_invitation"
	MsgAttemptStatus    ControlMessageType = "attempt_status"
)

// ControlFrame is the length-prefixed JSON v1 control message.
type ControlFrame struct {
	ProtocolVersion int                `json:"protocol_version"`
	MessageType     ControlMessageType `json:"message_type"`
	SessionID       string             `json:"session_id"`
	RequestID       string             `json:"request_id,omitempty"`
	Payload         json.RawMessage    `json:"payload,omitempty"`
}

// DeviceIdentity holds the local device's TLS 1.3 certificate and trusted peer fingerprints.
type DeviceIdentity struct {
	PeerID      string
	Certificate tls.Certificate

	mu          sync.RWMutex
	trustedKeys map[string]bool // peer_id (SHA-256 SPKI hex) -> trusted
}

// NewDeviceIdentity generates a self-managed ECDSA P-256 certificate for TLS 1.3 Nearby channels.
func NewDeviceIdentity() (*DeviceIdentity, error) {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}

	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil, err
	}

	now := time.Now()
	tmpl := x509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			CommonName: "croc-nearby-device",
		},
		NotBefore:             now.Add(-5 * time.Minute),
		NotAfter:              now.Add(10 * 365 * 24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth, x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
	}

	derBytes, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &priv.PublicKey, priv)
	if err != nil {
		return nil, err
	}
	leaf, err := x509.ParseCertificate(derBytes)
	if err != nil {
		return nil, err
	}

	peerID := FingerprintCert(leaf)
	return &DeviceIdentity{
		PeerID: peerID,
		Certificate: tls.Certificate{
			Certificate: [][]byte{derBytes},
			PrivateKey:  priv,
			Leaf:        leaf,
		},
		trustedKeys: make(map[string]bool),
	}, nil
}

// FingerprintCert computes the canonical PeerID from a certificate's SubjectPublicKeyInfo.
func FingerprintCert(cert *x509.Certificate) string {
	sum := sha256.Sum256(cert.RawSubjectPublicKeyInfo)
	return hex.EncodeToString(sum[:])
}

func (id *DeviceIdentity) IsTrusted(peerID string) bool {
	id.mu.RLock()
	defer id.mu.RUnlock()
	return id.trustedKeys[peerID]
}

func (id *DeviceIdentity) TrustPeer(peerID string) {
	id.mu.Lock()
	defer id.mu.Unlock()
	id.trustedKeys[peerID] = true
}

func (id *DeviceIdentity) RevokePeer(peerID string) {
	id.mu.Lock()
	defer id.mu.Unlock()
	delete(id.trustedKeys, peerID)
}

// TLSConfig builds a strict TLS 1.3 config that requires peer certificates on both sides.
func (id *DeviceIdentity) TLSConfig() *tls.Config {
	return &tls.Config{
		MinVersion:         tls.VersionTLS13,
		MaxVersion:         tls.VersionTLS13,
		Certificates:       []tls.Certificate{id.Certificate},
		ClientAuth:         tls.RequireAnyClientCert,
		InsecureSkipVerify: true, // Verified via SPKI fingerprint + 6-digit SAS / pinned key
	}
}

// DeriveSAS6 computes a 6-digit Short Authentication String (000000-999999)
// from the TLS 1.3 exporter with fixed domain separation per Section 6.1.
func DeriveSAS6(state tls.ConnectionState) (string, string, error) {
	if state.Version != tls.VersionTLS13 {
		return "", "", errors.New("TLS 1.3 required for SAS derivation")
	}
	if len(state.PeerCertificates) == 0 {
		return "", "", errors.New("missing peer certificate")
	}
	remotePeerID := FingerprintCert(state.PeerCertificates[0])

	material, err := state.ExportKeyingMaterial(SASExporterLabel, nil, 32)
	if err != nil {
		return "", "", err
	}
	num := binary.BigEndian.Uint32(material[:4]) % 1000000
	return fmt.Sprintf("%06d", num), remotePeerID, nil
}

// WriteControlFrame writes a length-prefixed JSON v1 control message (<= 64 KiB).
func WriteControlFrame(w io.Writer, frame ControlFrame) error {
	frame.ProtocolVersion = ControlProtocolVersion
	payload, err := json.Marshal(frame)
	if err != nil {
		return err
	}
	if len(payload) > MaxControlFrameBytes {
		return fmt.Errorf("control frame exceeds %d bytes", MaxControlFrameBytes)
	}
	var hdr [4]byte
	binary.BigEndian.PutUint32(hdr[:], uint32(len(payload)))
	if _, err := w.Write(hdr[:]); err != nil {
		return err
	}
	_, err = w.Write(payload)
	return err
}

// ReadControlFrame reads a length-prefixed JSON v1 control message (<= 64 KiB).
func ReadControlFrame(r io.Reader) (*ControlFrame, error) {
	var hdr [4]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return nil, err
	}
	length := binary.BigEndian.Uint32(hdr[:])
	if length == 0 || length > MaxControlFrameBytes {
		return nil, fmt.Errorf("invalid control frame length: %d", length)
	}
	buf := make([]byte, length)
	if _, err := io.ReadFull(r, buf); err != nil {
		return nil, err
	}
	var frame ControlFrame
	if err := json.Unmarshal(buf, &frame); err != nil {
		return nil, err
	}
	if frame.ProtocolVersion != ControlProtocolVersion {
		return nil, fmt.Errorf("unsupported control protocol version: %d", frame.ProtocolVersion)
	}
	return &frame, nil
}

// HandshakeTLS upgrades any reliable stream (LAN TCP or BLE GATT / RFCOMM adapter) to TLS 1.3
// and returns the TLS connection, remote PeerID, and 6-digit SAS code.
func (id *DeviceIdentity) HandshakeTLS(rawConn net.Conn, isClient bool, timeout time.Duration) (*tls.Conn, string, string, error) {
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	_ = rawConn.SetDeadline(time.Now().Add(timeout))
	defer func() { _ = rawConn.SetDeadline(time.Time{}) }()

	var tlsConn *tls.Conn
	if isClient {
		tlsConn = tls.Client(rawConn, id.TLSConfig())
	} else {
		tlsConn = tls.Server(rawConn, id.TLSConfig())
	}

	if err := tlsConn.Handshake(); err != nil {
		return nil, "", "", err
	}
	sas, remotePeerID, err := DeriveSAS6(tlsConn.ConnectionState())
	if err != nil {
		_ = tlsConn.Close()
		return nil, "", "", err
	}
	return tlsConn, remotePeerID, sas, nil
}
