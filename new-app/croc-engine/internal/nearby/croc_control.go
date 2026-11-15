package nearby

import (
	"bufio"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"github.com/schollz/croc/v11/src/codephrase"
	"github.com/schollz/croc/v11/src/croc"
	"io"
	"net"
	"strings"
	"time"
)

const crocControlPreface = "CROC-DIRECT/1\n"

type bufferedControlConn struct {
	net.Conn
	reader *bufio.Reader
}

func (c *bufferedControlConn) Read(p []byte) (int, error) { return c.reader.Read(p) }

type crocHello struct {
	ConnectionID      string `json:"connection_id,omitempty"`
	Pairing           bool   `json:"pairing,omitempty"`
	Name              string `json:"name"`
	Token             string `json:"token"`
	Fingerprint       string `json:"device_id"`
	Nonce             string `json:"nonce"`
	Purpose           string `json:"purpose"`
	WiFiDirectVersion int    `json:"wifi_direct_setup_version"`
}

// Discovery metadata is untrusted until native Croc PAKE and encrypted
// transcript binding complete. Files retain native Croc TCP transport.
func openCrocControl(ctx context.Context, raw net.Conn, opts Options, stop func() bool) (*Session, error) {
	if err := raw.SetDeadline(time.Now().Add(15 * time.Second)); err != nil {
		return nil, err
	}
	if opts.Client {
		if _, err := io.WriteString(raw, crocControlPreface); err != nil {
			return nil, err
		}
	} else {
		prefix := make([]byte, len(crocControlPreface))
		if _, err := io.ReadFull(raw, prefix); err != nil {
			return nil, err
		}
		if string(prefix) != crocControlPreface {
			return nil, errors.New("incompatible Croc connection protocol; update both apps")
		}
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return nil, err
	}
	local := crocHello{Pairing: opts.PairingRequired, ConnectionID: opts.ConnectionID, Name: opts.Name, Token: opts.LocalToken, Fingerprint: opts.Identity.Fingerprint, Nonce: hex.EncodeToString(nonce[:]), Purpose: opts.Purpose, WiFiDirectVersion: wifiDirectSetupVersion}
	s := &Session{conn: raw, stop: stop, crocDirect: true, bluetoothControl: strings.HasPrefix(raw.LocalAddr().Network(), "bluetooth")}
	var remote crocHello
	if err := s.exchange(opts.Client, "croc_hello", local, &remote); err != nil {
		return nil, err
	}
	decoded, err := hex.DecodeString(remote.Nonce)
	if err != nil || len(decoded) != 16 || len(remote.Name) > 128 || len(remote.Token) > 128 || len(remote.Fingerprint) > 128 || (remote.Purpose != "" && remote.Purpose != "connect") {
		return nil, errors.New("invalid Croc connection hello")
	}
	if opts.ExpectedToken != "" && opts.ExpectedToken != remote.Token {
		return nil, errors.New("Croc discovery token changed; refresh devices")
	}
	material := local.Nonce + remote.Nonce
	if !opts.Client {
		material = remote.Nonce + local.Nonce
	}
	digest := sha256.Sum256([]byte(material))
	s.id = hex.EncodeToString(digest[:16])
	// Prove membership in the current accepted device session before allowing
	// its media offer to skip consent. Never authorize by display name or a
	// claimed fingerprint alone. Both fresh nonces prevent proof replay.
	if local.ConnectionID != "" || remote.ConnectionID != "" {
		id := local.ConnectionID
		key := opts.ConnectionKey
		if !opts.Client {
			id = remote.ConnectionID
			if len(key) == 0 && opts.ResolveConnection != nil {
				key = opts.ResolveConnection(id, remote.Token, remote.Fingerprint)
			}
		}
		if id == "" || len(key) != 32 {
			return nil, ErrAuthentication
		}
		proof := func(role string) []byte {
			m := hmac.New(sha256.New, key)
			m.Write([]byte("croc-connected-stream/1:" + id + ":" + material + ":" + role))
			return m.Sum(nil)
		}
		localRole, remoteRole := "client", "server"
		if !opts.Client {
			localRole, remoteRole = remoteRole, localRole
		}
		var received []byte
		if err := s.exchange(opts.Client, "connection_proof", proof(localRole), &received); err != nil {
			return nil, err
		}
		if !hmac.Equal(received, proof(remoteRole)) {
			return nil, ErrAuthentication
		}
		s.BoundConnectionID = id
		secure, err := croc.ResumeDeviceSession(raw, key, "resumed:"+id+":"+material, opts.Client)
		if err != nil {
			return nil, err
		}
		s.conn = secure
		s.secret = secure.ExportKey("connection")
	}
	if s.BoundConnectionID == "" && (local.Pairing || remote.Pairing) {
		if !local.Pairing || !remote.Pairing || !(local.Purpose == "connect" || remote.Purpose == "connect") || opts.Pairing == nil {
			return nil, ErrAuthentication
		}
		// Remove the short wire-hello deadline while the user enters the code.
		raw.SetDeadline(time.Time{})
		code := ""
		if opts.Client {
			code, err = codephrase.Generate()
			if err != nil {
				return nil, err
			}
		}
		code, err = opts.Pairing(ctx, Verification{Fingerprint: remote.Fingerprint, DisplayName: remote.Name, Purpose: remote.Purpose}, code)
		if err != nil {
			return nil, err
		}
		secure, authErr := croc.OpenDeviceSession(ctx, raw, code, opts.Client)
		if authErr != nil {
			return nil, authErr
		}
		s.conn = secure
		s.secret = secure.ExportKey("connection")
	}
	// Bind discovery metadata to the authenticated channel as well.
	if len(s.secret) == 32 {
		var peer crocHello
		if err = s.exchange(opts.Client, "authenticated_hello", local, &peer); err != nil {
			return nil, err
		}
		if peer != remote {
			return nil, ErrAuthentication
		}
	}
	s.Peer = Verification{Fingerprint: remote.Fingerprint, DisplayName: remote.Name, Purpose: remote.Purpose}
	s.PeerToken = remote.Token
	s.Connection = opts.Purpose == "connect" || remote.Purpose == "connect"
	s.SupportsConnection = true
	s.WiFiDirect = remote.WiFiDirectVersion == wifiDirectSetupVersion
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := raw.SetDeadline(time.Time{}); err != nil {
		return nil, err
	}
	return s, nil
}
