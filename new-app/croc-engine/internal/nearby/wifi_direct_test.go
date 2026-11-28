package nearby

import (
	"context"
	"errors"
	"net"
	"sync/atomic"
	"testing"
	"time"
)

type directTestNetwork struct {
	hosted        atomic.Bool
	closed        atomic.Int32
	ip            string
	prepared      atomic.Bool
	activated     atomic.Bool
	activateDelay time.Duration
	activateErr   error
	other         *directTestNetwork
	delay         time.Duration
}

func (n *directTestNetwork) DeviceAddress() string { return "02:00:00:00:00:01" }
func (n *directTestNetwork) LocalIP() net.IP       { return net.ParseIP(n.ip) }
func (n *directTestNetwork) Close() error          { n.closed.Add(1); return nil }

func (n *directTestNetwork) Prepare(ctx context.Context) error {
	if n.delay > 0 {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(n.delay):
		}
	}
	n.prepared.Store(true)
	return nil
}
func (n *directTestNetwork) Activate(ctx context.Context) error {
	if n.activateDelay > 0 {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(n.activateDelay):
		}
	}
	if n.activateErr != nil {
		return n.activateErr
	}
	n.activated.Store(true)
	return nil
}
func (n *directTestNetwork) Ready(context.Context) error {
	if n.other != nil && !n.other.activated.Load() {
		return errors.New("peer negotiated before connect acceptance")
	}
	if n.other != nil && !n.other.prepared.Load() {
		return errors.New("peer activated before preparation completed")
	}
	return nil
}

type directTestProvider struct {
	host        bool
	preferHost  bool
	network     *directTestNetwork
	failure     error
	failureOnce *atomic.Bool
}

func (p directTestProvider) CanHost() bool    { return p.host }
func (p directTestProvider) PreferHost() bool { return p.preferHost }
func (p directTestProvider) Host(context.Context) (WiFiDirectNetwork, error) {
	if p.failureOnce != nil && p.failureOnce.Swap(false) {
		return nil, errors.New("stale OS group negotiation")
	}
	if p.network != nil {
		p.network.hosted.Store(true)
	}
	return p.network, p.failure
}
func (p directTestProvider) Join(context.Context, string) (WiFiDirectNetwork, error) {
	if p.failure != nil {
		return nil, p.failure
	}
	return p.network, nil
}

func TestWiFiDirectPinsIdentityAndReleasesGroups(t *testing.T) {
	for _, scenario := range []string{"success", "both hosts", "sender hosts", "sender prefers host", "receiver prefers host", "transient host", "wrong certificate", "host rejected", "activation rejected", "public address"} {
		t.Run(scenario, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
			defer cancel()
			sender, receiver := newIdentity(t), newIdentity(t)
			a, b := net.Pipe()
			type outcome struct {
				session *Session
				err     error
			}
			opened := make(chan outcome, 1)
			go func() {
				s, e := Open(ctx, b, Options{Identity: receiver, PinnedFingerprint: sender.Fingerprint})
				opened <- outcome{s, e}
			}()
			left, err := Open(ctx, a, Options{Identity: sender, Client: true, PinnedFingerprint: receiver.Fingerprint})
			if err != nil {
				t.Fatal(err)
			}
			right := <-opened
			if right.err != nil {
				t.Fatal(right.err)
			}
			defer left.Close()
			defer right.session.Close()
			defer cancel() // Close the pipe before TLS close-notify cleanup.
			n1, n2 := &directTestNetwork{ip: "127.0.0.1"}, &directTestNetwork{ip: "127.0.0.1"}
			n1.other, n2.other = n2, n1
			n2.delay = 30 * time.Millisecond
			n2.activateDelay = 50 * time.Millisecond
			p1, p2 := directTestProvider{network: n1}, directTestProvider{host: true, network: n2}
			if scenario == "both hosts" || scenario == "sender hosts" || scenario == "sender prefers host" || scenario == "receiver prefers host" {
				p1.host = true
			}
			p1.preferHost = scenario == "sender prefers host"
			p2.preferHost = scenario == "receiver prefers host"
			if scenario == "sender hosts" {
				p2.host = false
			}
			if scenario == "transient host" {
				p2.failureOnce = &atomic.Bool{}
				p2.failureOnce.Store(true)
			}
			if scenario == "host rejected" {
				p2.failure = errors.New("user rejected P2P")
			}
			if scenario == "activation rejected" {
				n2.activateErr = errors.New("OS connect rejected")
			}
			if scenario == "public address" {
				n2.ip = "8.8.8.8"
			}
			go func() { s, e := right.session.OpenWiFiDirect(ctx, receiver, p2, false); opened <- outcome{s, e} }()
			identity := sender
			if scenario == "wrong certificate" {
				identity = newIdentity(t)
			}
			data, err := left.OpenWiFiDirect(ctx, identity, p1, true)
			peer := <-opened
			if scenario == "success" || scenario == "both hosts" || scenario == "sender hosts" || scenario == "sender prefers host" || scenario == "receiver prefers host" || scenario == "transient host" {
				if err != nil || peer.err != nil {
					t.Fatalf("direct session: %v / %v", err, peer.err)
				}
				wantSenderHost := scenario == "sender hosts" || scenario == "sender prefers host"
				if n1.hosted.Load() != wantSenderHost || n2.hosted.Load() == wantSenderHost {
					t.Fatal("peers did not agree on the selected group owner")
				}
				if n1.closed.Load() != 0 || n2.closed.Load() != 0 {
					t.Fatal("group closed before payload")
				}
				data.Close()
				peer.session.Close()
				if n1.closed.Load() != 1 || n2.closed.Load() != 1 {
					t.Fatal("group leaked after data close")
				}
			} else {
				expected := ErrWiFiDirectUnavailable
				if scenario == "wrong certificate" {
					expected = ErrAuthentication
				}
				if data != nil || peer.session != nil || !errors.Is(err, expected) || !errors.Is(peer.err, expected) {
					t.Fatalf("unsafe route result: %v / %v", err, peer.err)
				}
				expectedCloses := int32(2)
				if scenario == "wrong certificate" {
					expectedCloses = 1
				}
				if n2.closed.Load() != expectedCloses {
					t.Fatalf("failed owner group leaked: %d closes", n2.closed.Load())
				}
			}
		})
	}
}

func TestWiFiDirectReceiverWaitsForSenderToReadCompletion(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	a, b := net.Pipe()
	sender, receiver := newIdentity(t), newIdentity(t)
	remote := make(chan *Session, 1)
	go func() {
		s, err := Open(ctx, b, Options{Identity: receiver, PinnedFingerprint: sender.Fingerprint})
		if err != nil {
			remote <- nil
			return
		}
		remote <- s
	}()
	left, err := Open(ctx, a, Options{Identity: sender, Client: true, PinnedFingerprint: receiver.Fingerprint})
	if err != nil {
		t.Fatal(err)
	}
	right := <-remote
	if right == nil {
		t.Fatal("server control failed")
	}
	defer left.Close()
	defer right.Close()
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- right.ConfirmWiFiDirectPayload(false) }()
	select {
	case err := <-done:
		t.Fatalf("receiver could tear down before sender read completion: %v", err)
	case <-time.After(30 * time.Millisecond):
	}
	if err := left.ConfirmWiFiDirectPayload(true); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
