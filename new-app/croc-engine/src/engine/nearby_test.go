package engine

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/schollz/croc/v11/internal/enginesession"
	"github.com/schollz/croc/v11/internal/nearby"
)

func TestNearbyControlListenerCanRecoverAfterRadioRestart(t *testing.T) {
	e := New()
	t.Cleanup(e.Shutdown)
	if _, err := e.ListenNearby(NearbyListenerConfig{Address: "127.0.0.1:0", Name: "Receiver", Token: "restart-token", Destination: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		listener, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		if err := e.AttachNearbyControl(listener); err != nil {
			listener.Close()
			t.Fatal(err)
		}
		e.DetachNearbyControl()
		if conn, err := net.DialTimeout("tcp4", listener.Addr().String(), time.Second); err == nil {
			conn.Close()
			t.Fatal("retired listener still accepts new control sessions")
		}
	}
}

func TestNearbyLANOfferAndTransfer(t *testing.T) {
	source := filepath.Join(t.TempDir(), "tệp.bin")
	payload := bytes.Repeat([]byte("Nearby transfer"), nearby.ChunkSize/6)
	if err := os.WriteFile(source, payload, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, choice := range []struct{ accept, prefer, unique bool }{{false, false, false}, {true, false, false}, {true, true, false}, {true, false, true}} {
		accept := choice.accept
		label := "reject"
		if accept {
			label = "accept"
		}
		t.Run(fmt.Sprintf("%s prefer_direct=%v unique=%v", label, choice.prefer, choice.unique), func(t *testing.T) {
			destination := t.TempDir()
			existing := filepath.Join(destination, filepath.Base(source))
			if err := os.WriteFile(existing, []byte("existing"), 0o600); err != nil {
				t.Fatal(err)
			}

			sender, receiver := New(), New()
			t.Cleanup(sender.Shutdown)
			t.Cleanup(receiver.Shutdown)
			t.Cleanup(func() {
				if t.Failed() {
					for _, ev := range receiver.PollEvents(64) {
						if ev.Error != nil {
							t.Logf("receiver failure: %s %+v", ev.Type, ev.Error)
						}
					}
				}
			})

			address, err := receiver.ListenNearby(NearbyListenerConfig{
				Address: "127.0.0.1:0", Name: "Receiver", Token: "nearby-token", Destination: destination, UniqueReceiveDirectory: choice.unique,
			})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := sender.SendNearby(NearbySendRequest{
				Address: address, PeerToken: "nearby-token", LocalName: "Sender", Paths: []string{source}, PreferWiFiDirect: choice.prefer,
			}); err != nil {
				t.Fatal(err)
			}

			local := waitEvent(t, sender, EventConsentRequested).Payload.(ConsentRequest)
			remote := waitEvent(t, receiver, EventConsentRequested).Payload.(ConsentRequest)
			if local.SAS == "" || local.SAS != remote.SAS ||
				!sender.ReplyConsent(local.ID, true) || !receiver.ReplyConsent(remote.ID, true) {
				t.Fatal("could not confirm matching SAS")
			}
			offer := waitEvent(t, receiver, EventConsentRequested).Payload.(ConsentRequest)
			if offer.Kind != "accept" || offer.FilesCount != 1 || offer.BytesTotal != int64(len(payload)) {
				t.Fatalf("unexpected offer: %+v", offer)
			}
			if !receiver.ReplyConsent(offer.ID, accept) {
				t.Fatal("offer could not be answered")
			}
			collision := filepath.Join(destination, "tệp (1).bin")
			if accept {
				for _, e := range []*Engine{sender, receiver} {
					result := waitEvent(t, e, enginesession.EventTransferCompleted).Payload.(enginesession.CompletedPayload)
					if e == receiver && choice.unique {
						if result.DestinationDir == destination || filepath.Dir(result.DestinationDir) != destination {
							t.Fatalf("not isolated: %s", result.DestinationDir)
						}
						collision = filepath.Join(result.DestinationDir, filepath.Base(source))
					}
					if result.Route != lanRoute || result.BytesTotal != int64(len(payload)) {
						t.Fatalf("unexpected result: %+v", result)
					}
				}
				data, err := os.ReadFile(collision)
				if err != nil || !bytes.Equal(data, payload) {
					t.Fatalf("received data differs: %v", err)
				}
			} else {
				for _, e := range []*Engine{sender, receiver} {
					failure := waitEvent(t, e, enginesession.EventTransferFailed).Error
					if failure == nil || failure.Code != enginesession.ErrRequestRejected {
						t.Fatalf("unexpected rejection: %+v", failure)
					}
				}
				if _, err := os.Stat(collision); !os.IsNotExist(err) {
					t.Fatalf("rejected transfer left a new file: %v", err)
				}
			}
			if data, err := os.ReadFile(existing); err != nil || string(data) != "existing" {
				t.Fatalf("existing file changed: %v", err)
			}
		})
	}
}

func TestNearbyTrustSurvivesRestartAndStillRequiresConsent(t *testing.T) {
	senderProfile, receiverProfile := t.TempDir(), t.TempDir()
	destination := t.TempDir()
	source := filepath.Join(t.TempDir(), "trust-test.txt")
	if err := os.WriteFile(source, []byte("consent is separate"), 0o600); err != nil {
		t.Fatal(err)
	}

	open := func(profile string) *Engine {
		t.Helper()
		e, err := OpenWithNearbyStore(filepath.Join(profile, "nearby"), nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(e.Shutdown)
		return e
	}
	connect := func(sender, receiver *Engine) {
		t.Helper()
		address, err := receiver.ListenNearby(NearbyListenerConfig{
			Address: "127.0.0.1:0", Name: "Receiver", Token: "token", Destination: destination,
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := sender.SendNearby(NearbySendRequest{
			Address: address, PeerToken: "token", LocalName: "Sender", Paths: []string{source},
		}); err != nil {
			t.Fatal(err)
		}
	}
	sender, receiver := open(senderProfile), open(receiverProfile)
	connect(sender, receiver)
	first := waitEvent(t, sender, EventConsentRequested).Payload.(ConsentRequest)
	second := waitEvent(t, receiver, EventConsentRequested).Payload.(ConsentRequest)
	if first.SAS != second.SAS || !first.CanTrust || !second.CanTrust ||
		!sender.ReplyAndTrust(first.ID) || !receiver.ReplyAndTrust(second.ID) {
		t.Fatal("could not trust the peers after comparing SAS")
	}
	offer := waitEvent(t, receiver, EventConsentRequested).Payload.(ConsentRequest)
	if !receiver.ReplyConsent(offer.ID, false) {
		t.Fatal("could not decline offer")
	}
	waitEvent(t, sender, enginesession.EventTransferFailed)
	waitEvent(t, receiver, enginesession.EventTransferFailed)
	sender.Shutdown()
	receiver.Shutdown()

	sender, receiver = open(senderProfile), open(receiverProfile)
	if len(sender.TrustedNearbyPeers()) != 1 || len(receiver.TrustedNearbyPeers()) != 1 {
		t.Fatal("trusted peer records did not survive restart")
	}
	connect(sender, receiver)
	offer = waitEvent(t, receiver, EventConsentRequested).Payload.(ConsentRequest)
	if offer.Kind != "accept" || offer.SAS != "" {
		t.Fatalf("trusted peer did not go directly to consent: %+v", offer)
	}
	if !receiver.ReplyConsent(offer.ID, false) {
		t.Fatal("could not decline a trusted peer")
	}
	waitEvent(t, sender, enginesession.EventTransferFailed, func(event Event) {
		if event.Type == EventConsentRequested {
			t.Fatal("mutually trusted sender should not be prompted for SAS")
		}
	})
	waitEvent(t, receiver, enginesession.EventTransferFailed)
	if _, err := os.Stat(filepath.Join(destination, filepath.Base(source))); !os.IsNotExist(err) {
		t.Fatalf("declined offer created an output file: %v", err)
	}
	sender.Shutdown()
	receiver.Shutdown()

	sender, receiver = open(senderProfile), open(t.TempDir())
	connect(sender, receiver)
	prompt := waitEvent(t, sender, EventConsentRequested).Payload.(ConsentRequest)
	if prompt.Kind != "verify" || !prompt.KeyChanged || prompt.SAS == "" {
		t.Fatalf("new key with a remembered name was not flagged: %+v", prompt)
	}
	if !sender.ReplyConsent(prompt.ID, false) {
		t.Fatal("could not decline the changed key")
	}
	prompt = waitEvent(t, receiver, EventConsentRequested).Payload.(ConsentRequest)
	if !receiver.ReplyConsent(prompt.ID, false) {
		t.Fatal("could not decline verification")
	}
	waitEvent(t, sender, enginesession.EventTransferFailed)
	waitEvent(t, receiver, enginesession.EventTransferFailed)

	key := sender.TrustedNearbyPeers()[0].Fingerprint
	if err := sender.ForgetNearbyPeer(key); err != nil {
		t.Fatal(err)
	}
	sender.Shutdown()
	if len(open(senderProfile).TrustedNearbyPeers()) != 0 {
		t.Fatal("forgotten key survived restart")
	}
}

func TestNearbyTextGoesToAppAfterConsentWithoutWritingAFile(t *testing.T) {
	for _, test := range []struct {
		name string
		text string
	}{
		{name: "short text", text: "Chia sẻ văn bản Nearby"},
		{name: "maximum UTF-8 text", text: strings.Repeat("🙂", nearby.MaxTextBytes/4)},
	} {
		t.Run(test.name, func(t *testing.T) {
			text := test.text
			destination := filepath.Join(t.TempDir(), "not-created")
			sender, receiver := New(), New()
			t.Cleanup(sender.Shutdown)
			t.Cleanup(receiver.Shutdown)
			address, err := receiver.ListenNearby(NearbyListenerConfig{
				Address: "127.0.0.1:0", Name: "Receiver", Token: "token", Destination: destination, SelectReceiveDirectory: true,
			})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := sender.SendNearby(NearbySendRequest{
				Address: address, PeerToken: "token", LocalName: "Sender", Text: text,
			}); err != nil {
				t.Fatal(err)
			}
			for _, e := range []*Engine{sender, receiver} {
				verification := waitEvent(t, e, EventConsentRequested).Payload.(ConsentRequest)
				if verification.Kind != "verify" || !e.ReplyConsent(verification.ID, true) {
					t.Fatal("could not confirm SAS")
				}
			}
			offer := waitEvent(t, receiver, EventConsentRequested).Payload.(ConsentRequest)
			if !offer.Text || offer.BytesTotal != int64(len(text)) || !receiver.ReplyConsent(offer.ID, true) {
				t.Fatalf("bad text offer: %+v", offer)
			}
			result := waitEvent(t, receiver, enginesession.EventTransferCompleted).Payload.(enginesession.CompletedPayload)
			if result.TextContent != text || result.DestinationDir != "" {
				t.Fatalf("unexpected text result: received %d bytes, destination %q", len(result.TextContent), result.DestinationDir)
			}
			waitEvent(t, sender, enginesession.EventTransferCompleted)
			if _, err := os.Stat(destination); !os.IsNotExist(err) {
				t.Fatalf("text transfer created a destination directory: %v", err)
			}
		})
	}
}

func TestNearbyRelayFallbackAndOfflinePolicy(t *testing.T) {
	const text = "Nearby relay văn bản"
	source := filepath.Join(t.TempDir(), "thư mục")
	if err := os.MkdirAll(filepath.Join(source, "empty"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "payload.txt"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name            string
		text            bool
		senderOffline   bool
		receiverOffline bool
	}{
		{name: "directory"},
		{name: "text", text: true},
		{name: "sender offline", senderOffline: true},
		{name: "receiver offline", receiverOffline: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			destination := t.TempDir()
			sender, receiver := New(), New()
			t.Cleanup(sender.Shutdown)
			t.Cleanup(receiver.Shutdown)
			var relay RelayOptions
			var trap *net.TCPListener
			if test.senderOffline || test.receiverOffline {
				var err error
				trap, err = net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { trap.Close() })
				relay = RelayOptions{Address: trap.Addr().String()}
			} else {
				relay = testRelay(t)
			}
			relay.RelayOnly = false
			receiverRelay := relay
			receiverRelay.LocalOnly = test.receiverOffline
			address, err := receiver.ListenNearby(NearbyListenerConfig{
				Address: "127.0.0.1:0", Name: "Receiver", Token: "token", Destination: destination,
				Relay: receiverRelay,
				listenData: func(_ context.Context, ip net.IP) (*net.TCPListener, error) {
					listener, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: ip})
					if err == nil {
						listener.Close() // The separate LAN data port refuses connections.
					}
					return listener, err
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			relay.LocalOnly = test.senderOffline
			req := NearbySendRequest{Address: address, PeerToken: "token", LocalName: "Sender", Relay: relay}
			if test.text {
				req.Text = text
			} else {
				req.Paths = []string{source}
			}
			if _, err := sender.SendNearby(req); err != nil {
				t.Fatal(err)
			}
			left := waitEvent(t, sender, EventConsentRequested).Payload.(ConsentRequest)
			right := waitEvent(t, receiver, EventConsentRequested).Payload.(ConsentRequest)
			if left.SAS == "" || left.SAS != right.SAS ||
				!sender.ReplyConsent(left.ID, true) || !receiver.ReplyConsent(right.ID, true) {
				t.Fatal("could not confirm matching SAS")
			}
			offer := waitEvent(t, receiver, EventConsentRequested).Payload.(ConsentRequest)
			if !receiver.ReplyConsent(offer.ID, true) {
				t.Fatal("could not accept Nearby offer")
			}
			if trap != nil {
				for _, endpoint := range []*Engine{sender, receiver} {
					failure := waitEvent(t, endpoint, enginesession.EventTransferFailed).Error
					if failure == nil || failure.Code != "lan_unavailable" {
						t.Fatalf("expected LAN unavailable: %+v", failure)
					}
				}
				trap.SetDeadline(time.Now().Add(40 * time.Millisecond))
				conn, err := trap.AcceptTCP()
				if err == nil {
					conn.Close()
					t.Fatal("relay was contacted in offline-only mode")
				}
				return
			}
			observe := func(event Event) {
				if event.Type == enginesession.EventTransferCodeReady || event.Type == EventConsentRequested {
					t.Fatalf("relay unexpectedly exposed a code or asked for additional consent: %s", event.Type)
				}
			}
			sent := waitEvent(t, sender, enginesession.EventTransferCompleted, observe).Payload.(enginesession.CompletedPayload)
			received := waitEvent(t, receiver, enginesession.EventTransferCompleted, observe).Payload.(enginesession.CompletedPayload)
			if sent.Route != nearbyRelayRoute || received.Route != nearbyRelayRoute {
				t.Fatalf("expected croc relay: %q / %q", sent.Route, received.Route)
			}
			if test.text {
				if received.TextContent != text {
					t.Fatalf("received unexpected text %q", received.TextContent)
				}
				return
			}
			content, err := os.ReadFile(filepath.Join(destination, filepath.Base(source), "payload.txt"))
			if err != nil || string(content) != text {
				t.Fatalf("received unexpected file: %v", err)
			}
			if info, err := os.Stat(filepath.Join(destination, filepath.Base(source), "empty")); err != nil || !info.IsDir() {
				t.Fatalf("empty folder was not transferred: %v", err)
			}
		})
	}
}

type loopbackDirect struct{ host bool }

func (p loopbackDirect) CanHost() bool { return p.host }
func (loopbackDirect) Host(context.Context) (nearby.WiFiDirectNetwork, error) {
	return loopbackDirectNetwork{}, nil
}
func (loopbackDirect) Join(context.Context, string) (nearby.WiFiDirectNetwork, error) {
	return loopbackDirectNetwork{}, nil
}

type loopbackDirectNetwork struct{}

func (loopbackDirectNetwork) DeviceAddress() string { return "02:00:00:00:00:01" }
func (loopbackDirectNetwork) LocalIP() net.IP       { return net.ParseIP("127.0.0.1") }
func (loopbackDirectNetwork) Close() error          { return nil }

type pipeControlListener struct {
	connections chan net.Conn
	done        <-chan struct{}
	close       context.CancelFunc
}

func (listener *pipeControlListener) Dial(ctx context.Context) (net.Conn, error) {
	client, server := net.Pipe()
	select {
	case listener.connections <- server:
		return client, nil
	case <-ctx.Done():
	case <-listener.done:
	}
	client.Close()
	server.Close()
	return nil, net.ErrClosed
}

func (listener *pipeControlListener) Accept() (net.Conn, error) {
	select {
	case conn := <-listener.connections:
		return conn, nil
	case <-listener.done:
		return nil, net.ErrClosed
	}
}

func (listener *pipeControlListener) Close() error {
	listener.close()
	return nil
}

func (listener *pipeControlListener) Addr() net.Addr {
	return &net.UnixAddr{Name: "nearby-test-control", Net: "unix"}
}

func TestNearbyWiFiDirectAfterLANFail(t *testing.T) {
	const contents = "Verified payload across the Wi-Fi Direct provider"
	source := filepath.Join(t.TempDir(), "wifi-direct.txt")
	if err := os.WriteFile(source, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name                                      string
		offline, alternateControl, unreachableLAN bool
		reverseControl                            bool
		reject                                    bool
		waitOnListener                            bool
		senderHosts                               bool
		prefer                                    bool
	}{
		{name: "LAN unavailable then Wi-Fi Direct"},
		{name: "P2P preferred over reachable LAN", prefer: true},
		{name: "P2P preferred with sender owning group", prefer: true, senderHosts: true},
		{name: "offline LAN refused then Wi-Fi Direct", offline: true},
		{name: "non-TCP control then Wi-Fi Direct", offline: true, alternateControl: true},
		{name: "unreachable TCP falls back to alternate control", offline: true, alternateControl: true, unreachableLAN: true},
		{name: "receiver opens control then Wi-Fi Direct", offline: true, reverseControl: true},
		{name: "receiver opens control and rejects offer", offline: true, reverseControl: true, reject: true},
		{name: "active listener waits for receiver", offline: true, reverseControl: true, waitOnListener: true},
		{name: "sender hosts P2P group", offline: true, alternateControl: true, senderHosts: true},
		{name: "reverse control and sender hosts", offline: true, reverseControl: true, senderHosts: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			listener, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			relay := RelayOptions{Address: listener.Addr().String(), LocalOnly: test.offline}
			listener.Close()

			sender, receiver := New(), New()
			t.Cleanup(sender.Shutdown)
			t.Cleanup(receiver.Shutdown)
			sender.SetWiFiDirectProvider(loopbackDirect{host: test.senderHosts})
			receiver.SetWiFiDirectProvider(loopbackDirect{host: !test.senderHosts})
			t.Cleanup(func() {
				if t.Failed() {
					for _, ev := range receiver.PollEvents(64) {
						if ev.Error != nil {
							t.Logf("receiver failure: %s %+v", ev.Type, ev.Error)
						}
					}
				}
			})

			destination := t.TempDir()
			config := NearbyListenerConfig{
				Address: "127.0.0.1:0", Name: "Receiver", Token: "token", Destination: destination, Relay: relay,
				listenData: func(context.Context, net.IP) (*net.TCPListener, error) {
					if test.prefer {
						t.Error("LAN attempted despite an available preferred P2P route")
					}
					return nil, nearby.ErrLANUnavailable
				},
			}
			address, err := receiver.ListenNearby(config)
			if err != nil {
				t.Fatal(err)
			}
			request := NearbySendRequest{
				Address: address, PeerToken: "token", LocalName: "Sender", Paths: []string{source}, Relay: relay, PreferWiFiDirect: test.prefer,
			}
			if test.alternateControl {
				ctx, cancel := context.WithCancel(t.Context())
				t.Cleanup(cancel)
				control := &pipeControlListener{connections: make(chan net.Conn), done: ctx.Done(), close: cancel}
				if err := receiver.AttachNearbyControl(control); err != nil {
					t.Fatal(err)
				}
				request.Address = ""
				if test.unreachableLAN {
					request.Address = relay.Address
				}
				request.DialControl = control.Dial
			}
			var receiveRequest NearbyReceiveRequest
			if test.reverseControl {
				ctx, cancel := context.WithCancel(t.Context())
				t.Cleanup(cancel)
				control := &pipeControlListener{connections: make(chan net.Conn), done: ctx.Done(), close: cancel}
				request.Address = ""
				request.LocalToken = "sender-token"
				request.AcceptControl = func(ctx context.Context) (net.Conn, error) {
					select {
					case conn := <-control.connections:
						return conn, nil
					case <-ctx.Done():
						return nil, ctx.Err()
					}
				}
				receiveRequest = NearbyReceiveRequest{
					NearbyListenerConfig: config,
					PeerToken:            "sender-token",
					DialControl:          control.Dial,
				}
				if test.waitOnListener {
					senderConfig := config
					senderConfig.Name = "Sender"
					senderConfig.Token = "sender-token"
					if _, err := sender.ListenNearby(senderConfig); err != nil {
						t.Fatal(err)
					}
					if err := sender.AttachNearbyControl(control); err != nil {
						t.Fatal(err)
					}
					request.AcceptControl = nil
					request.PeerToken = ""
					request.WaitForPeer = true
				}
			}
			if _, err := sender.SendNearby(request); err != nil {
				t.Fatal(err)
			}
			if test.reverseControl {
				if test.waitOnListener {
					deadline := time.Now().Add(3 * time.Second)
					for {
						sender.nearby.mu.Lock()
						waiting := sender.nearby.waiter != nil
						sender.nearby.mu.Unlock()
						if waiting {
							break
						}
						if time.Now().After(deadline) {
							t.Fatal("sender did not begin waiting on the active listener")
						}
						time.Sleep(time.Millisecond)
					}
				}
				if _, err := receiver.ReceiveNearby(receiveRequest); err != nil {
					t.Fatal(err)
				}
			}
			left := waitEvent(t, sender, EventConsentRequested).Payload.(ConsentRequest)
			right := waitEvent(t, receiver, EventConsentRequested).Payload.(ConsentRequest)
			if left.SAS == "" || left.SAS != right.SAS ||
				!sender.ReplyConsent(left.ID, true) || !receiver.ReplyConsent(right.ID, true) {
				t.Fatal("could not confirm SAS")
			}
			offer := waitEvent(t, receiver, EventConsentRequested).Payload.(ConsentRequest)
			if !receiver.ReplyConsent(offer.ID, !test.reject) {
				t.Fatal("could not accept transfer")
			}
			if test.reject {
				for _, endpoint := range []*Engine{sender, receiver} {
					failure := waitEvent(t, endpoint, enginesession.EventTransferFailed).Error
					if failure == nil || failure.Code != enginesession.ErrRequestRejected {
						t.Fatalf("unexpected rejection result: %+v", failure)
					}
				}
				if _, err := os.Stat(filepath.Join(destination, filepath.Base(source))); !os.IsNotExist(err) {
					t.Fatalf("rejected reverse offer created a file: %v", err)
				}
				return
			}
			for _, endpoint := range []*Engine{sender, receiver} {
				probedRelay := false
				result := waitEvent(t, endpoint, enginesession.EventTransferCompleted, func(event Event) {
					if state, ok := event.Payload.(enginesession.StatePayload); ok && state.Route == nearbyRelayRoute {
						probedRelay = true
					}
				}).Payload.(enginesession.CompletedPayload)
				if result.Route != wifiDirectRoute || probedRelay {
					t.Fatalf("route %q, relay probed %v, offline %v", result.Route, probedRelay, test.offline)
				}
			}
			saved, err := os.ReadFile(filepath.Join(destination, filepath.Base(source)))
			if err != nil || string(saved) != contents {
				t.Fatalf("bad received payload: %q, %v", saved, err)
			}
		})
	}
}

func TestNearbyWaitingSenderCanBeCanceled(t *testing.T) {
	for _, stopDiscovery := range []bool{false, true} {
		t.Run(fmt.Sprint("stop discovery ", stopDiscovery), func(t *testing.T) {
			sender := New()
			t.Cleanup(sender.Shutdown)
			if _, err := sender.ListenNearby(NearbyListenerConfig{
				Address: "127.0.0.1:0", Token: "sender", Name: "Sender",
				Destination: t.TempDir(),
			}); err != nil {
				t.Fatal(err)
			}
			started, err := sender.SendNearby(NearbySendRequest{WaitForPeer: true, Text: "pending"})
			if err != nil {
				t.Fatal(err)
			}
			deadline := time.Now().Add(3 * time.Second)
			for {
				sender.nearby.mu.Lock()
				waiting := sender.nearby.waiter != nil
				sender.nearby.mu.Unlock()
				if waiting {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("sender did not begin waiting")
				}
				time.Sleep(time.Millisecond)
			}
			if stopDiscovery {
				sender.StopNearby()
			} else if !sender.Cancel(started.TransferID) {
				t.Fatal("waiting sender could not be canceled")
			}
			waitEvent(t, sender, enginesession.EventTransferCancelled)
			sender.nearby.mu.Lock()
			waiting := sender.nearby.waiter != nil
			sender.nearby.mu.Unlock()
			if waiting {
				t.Fatal("canceled sender retained the control waiter")
			}
		})
	}
}
