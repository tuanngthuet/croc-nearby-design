package nearby

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

func TestControlAuthenticatesBothSidesBeforeUsingSession(t *testing.T) {
	first, err := GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	second, err := GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"verify", "pinned", "declined", "key changed", "stale token"} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			clientConn, serverConn := net.Pipe()
			type result struct {
				session *Session
				err     error
			}
			serverResult := make(chan result, 1)
			clientSAS, serverSAS := "", ""
			server, client := Options{
				Identity: second, Name: "Receiver", LocalToken: "token",
				Verify: func(_ context.Context, peer Verification) (bool, error) {
					serverSAS = peer.SAS
					return name != "declined" && peer.Fingerprint == first.Fingerprint, nil
				},
			}, Options{
				Identity: first, Client: true, Name: "Sender", ExpectedToken: "token",
				Verify: func(_ context.Context, peer Verification) (bool, error) {
					clientSAS = peer.SAS
					return peer.Fingerprint == second.Fingerprint, nil
				},
			}
			switch name {
			case "pinned":
				client.PinnedFingerprint, server.PinnedFingerprint = second.Fingerprint, first.Fingerprint
				client.Verify, server.Verify = nil, nil
			case "key changed":
				client.PinnedFingerprint = first.Fingerprint
			case "stale token":
				client.ExpectedToken = "previous-token"
			}
			go func() {
				remote, err := Open(ctx, serverConn, server)
				serverResult <- result{remote, err}
			}()
			local, err := Open(ctx, clientConn, client)
			remote := <-serverResult
			defer cancel()
			switch name {
			case "key changed", "stale token":
				if !errors.Is(err, ErrAuthentication) || local != nil || remote.session != nil {
					t.Fatalf("client = %v, server = %v", err, remote.err)
				}
				return
			case "declined":
				if !errors.Is(err, ErrUnverified) || !errors.Is(remote.err, ErrUnverified) ||
					local != nil || remote.session != nil {
					t.Fatalf("client = %v, server = %v", err, remote.err)
				}
				return
			}
			if err != nil || remote.err != nil {
				t.Fatalf("client = %v, server = %v", err, remote.err)
			}
			if name == "verify" && (clientSAS != serverSAS || len(clientSAS) != 6) {
				t.Fatal("the two peers did not derive the same six-digit SAS")
			}
			sent := make(chan error, 1)
			go func() { sent <- local.Send("transfer_offer", "request", "hello") }()
			var offer string
			if err := remote.session.Read("transfer_offer", "request", &offer); err != nil {
				t.Fatal(err)
			}
			if err := <-sent; err != nil || offer != "hello" {
				t.Fatalf("received offer %q, error %v", offer, err)
			}
		})
	}
}

// Transport interruption must remain retryable instead of accusing a peer's key.
func TestControlHandshakeClosedTransportIsNotAuthenticationFailure(t *testing.T) {
	left, right := net.Pipe()
	right.Close()
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	_, err := Open(ctx, left, Options{Identity: newIdentity(t), Client: true})
	if err == nil || errors.Is(err, ErrAuthentication) {
		t.Fatalf("closed transport classified as authentication: %v", err)
	}
}

// A radio dropping the socket during ClientHello is a transport failure, not
// evidence that the remote certificate or discovery token was invalid.
type interruptedHandshakeConn struct {
	net.Conn
	cause error
}

func (c interruptedHandshakeConn) Write([]byte) (int, error) { return 0, c.cause }
func TestControlDoesNotClassifyResetAsInvalidIdentity(t *testing.T) {
	identity, err := GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	for _, cause := range []error{syscall.ECONNRESET, syscall.ECONNABORTED, syscall.EPIPE} {
		a, b := net.Pipe()
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		session, err := Open(ctx, interruptedHandshakeConn{a, cause}, Options{Identity: identity, Client: true})
		cancel()
		a.Close()
		b.Close()
		if session != nil || errors.Is(err, ErrAuthentication) || !errors.Is(err, cause) {
			t.Fatalf("radio reset classified as identity failure: %v", err)
		}
	}
}

type observedCloseConn struct {
	net.Conn
	closed atomic.Bool
}

func (c *observedCloseConn) Close() error { c.closed.Store(true); return c.Conn.Close() }
func TestDataSocketClosesBeforeItsNetworkInterface(t *testing.T) {
	a, b := net.Pipe()
	defer b.Close()
	raw := &observedCloseConn{Conn: a}
	s := &Session{conn: tls.Client(raw, &tls.Config{InsecureSkipVerify: true}), stop: func() bool { return true },
		cleanup: func() {
			if !raw.closed.Load() {
				t.Error("P2P interface removed before TCP socket close")
			}
		}}
	s.Close()
}
