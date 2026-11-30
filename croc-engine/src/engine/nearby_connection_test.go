package engine

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/schollz/croc/v11/internal/nearby"
)

type connectionTestNetwork struct{ closed atomic.Int32 }

type observedBootstrapConn struct {
	net.Conn
	closed func()
}

func (c observedBootstrapConn) Close() error { c.closed(); return c.Conn.Close() }

func (*connectionTestNetwork) DeviceAddress() string { return "02:00:00:00:00:01" }
func (*connectionTestNetwork) LocalIP() net.IP       { return net.ParseIP("127.0.0.1") }
func (n *connectionTestNetwork) Close() error        { n.closed.Add(1); return nil }

type connectionTestProvider struct {
	host    bool
	network *connectionTestNetwork
}

func (p connectionTestProvider) CanHost() bool { return p.host }
func (p connectionTestProvider) Host(context.Context) (nearby.WiFiDirectNetwork, error) {
	return p.network, nil
}
func (p connectionTestProvider) Join(context.Context, string) (nearby.WiFiDirectNetwork, error) {
	return p.network, nil
}

func TestDeviceConnectionBeforeContentAndBothDirections(t *testing.T) {
	testDeviceConnectionBeforeContent(t, false)
}
func TestCrocNativeDeviceConnectionAndFilesBothDirections(t *testing.T) {
	testDeviceConnectionBeforeContent(t, true)
}
func testDeviceConnectionBeforeContent(t *testing.T, crocDirect bool) {
	for _, direct := range []bool{false, true} {
		t.Run(fmt.Sprintf("p2p_%v", direct), func(t *testing.T) {
			a, b := New(), New()
			defer a.Shutdown()
			defer b.Shutdown()
			leftDir, rightDir := t.TempDir(), t.TempDir()
			_, err := a.ListenNearby(NearbyListenerConfig{PairingRequired: crocDirect, CrocDirect: crocDirect, Address: "127.0.0.1:0", Name: "ThinkBook", Token: "left-token", Destination: leftDir, SelectReceiveDirectory: true})
			if err != nil {
				t.Fatal(err)
			}
			address, err := b.ListenNearby(NearbyListenerConfig{PairingRequired: crocDirect, CrocDirect: crocDirect, Address: "127.0.0.1:0", Name: "Điện thoại Tuấn", Token: "right-token", Destination: rightDir, SelectReceiveDirectory: true})
			if err != nil {
				t.Fatal(err)
			}
			n1, n2 := &connectionTestNetwork{}, &connectionTestNetwork{}
			if direct {
				a.SetWiFiDirectProvider(connectionTestProvider{network: n1})
				b.SetWiFiDirectProvider(connectionTestProvider{host: true, network: n2})
			}
			var bootstrapRetiredTooEarly atomic.Bool
			bootstrapCleanup := make(chan struct{})
			defer close(bootstrapCleanup)
			request := NearbyConnectRequest{PeerToken: "right-token", Address: address, PreferWiFiDirect: direct}
			if direct {
				request.Address = ""
				request.DialControl = func(ctx context.Context) (net.Conn, error) {
					raw, err := (&net.Dialer{}).DialContext(ctx, "tcp4", address)
					if err != nil {
						return nil, err
					}
					return observedBootstrapConn{Conn: raw, closed: func() {
						if a.NearbyConnection() == nil {
							bootstrapRetiredTooEarly.Store(true)
						}
						// Simulate slow BlueZ teardown. Sending on the already
						// confirmed TCP session must not wait for this cleanup.
						<-bootstrapCleanup
					}}, nil
				}
			}
			if _, failure := a.ConnectNearby(request); failure != nil {
				t.Fatal(failure)
			}
			engines := []*Engine{a, b}
			pairingCode := ""
			inputID := ""
			codes := map[*Engine]string{}
			verify := map[*Engine]string{}
			deadline := time.Now().Add(6 * time.Second)
			connected := map[*Engine]bool{}
			for len(connected) != 2 && time.Now().Before(deadline) {
				for _, e := range engines {
					for _, event := range e.PollEvents(64) {
						switch event.Type {
						case EventConsentRequested:
							q := event.Payload.(ConsentRequest)
							if q.Kind == "pairing_display" {
								pairingCode = q.CodePhrase
								if e.ReplyConsent(q.ID, true) {
									t.Fatal("code creator must not require confirmation")
								}
							} else if q.Kind == "pairing_input" {
								inputID = q.ID
								if e.ReplyConsent(q.ID, true) {
									t.Fatal("pairing input bypassed by boolean consent")
								}
							} else if q.Kind == "verify" {
								if crocDirect {
									t.Fatal("native Croc connection requested SAS")
								}
								codes[e] = q.SAS
								verify[e] = q.ID
							} else if q.Kind == "connect" {
								e.ReplyConsent(q.ID, true)
							} else {
								t.Fatalf("file prompt before selecting content: %+v", q)
							}
						case "connection.connected":
							connected[e] = true
						case "transfer.failed":
							t.Fatalf("connection failed: %+v", event.Error)
						}
					}
				}
				if inputID != "" && pairingCode != "" {
					if !b.ReplyPairingCode(inputID, pairingCode) {
						t.Fatal("code rejected")
					}
					inputID = ""
				}
				if len(codes) == 2 && len(verify) > 0 {
					if codes[a] != codes[b] || codes[a] == "" {
						t.Fatal("SAS differs")
					}
					for e, id := range verify {
						e.ReplyConsent(id, true)
						delete(verify, e)
					}
				}
				time.Sleep(time.Millisecond)
			}
			if len(connected) != 2 {
				t.Fatal("both devices did not confirm connection")
			}
			if bootstrapRetiredTooEarly.Load() {
				t.Fatal("retired bootstrap before confirming the P2P device connection")
			}
			if a.NearbyConnection().Name != "Điện thoại Tuấn" || b.NearbyConnection().Name != "ThinkBook" {
				t.Fatal("device names lost")
			}
			leaseID := a.NearbyConnection().ID
			for round := 0; round < 3; round++ {
				sender, receiver, token, dest := a, b, "right-token", rightDir
				if round%2 == 1 {
					sender, receiver, token, dest = b, a, "left-token", leftDir
				}
				for (a.TransferActive() || b.TransferActive()) && time.Now().Before(deadline) {
					time.Sleep(time.Millisecond)
				}
				path := filepath.Join(t.TempDir(), fmt.Sprintf("tệp-%d.txt", round))
				payload := []byte(fmt.Sprintf("Croc paired payload %d", round))
				if crocDirect {
					payload = bytes.Repeat([]byte{byte(round + 31)}, []int{65553, 0, 1048593}[round])
				}
				if err := os.WriteFile(path, payload, 0600); err != nil {
					t.Fatal(err)
				}
				info := sender.NearbyConnection()
				if _, failure := sender.SendNearby(NearbySendRequest{PeerToken: token, PinnedFingerprint: info.Fingerprint, LocalName: "paired", Paths: []string{path}, Relay: RelayOptions{LocalOnly: true},
					DialControl: func(ctx context.Context) (net.Conn, error) { return sender.DialNearbyConnection(ctx, token) }}); failure != nil {
					t.Fatal(failure)
				}
				done := map[*Engine]bool{}
				until := time.Now().Add(4 * time.Second)
				for len(done) != 2 && time.Now().Before(until) {
					for _, e := range []*Engine{sender, receiver} {
						for _, event := range e.PollEvents(64) {
							switch event.Type {
							case EventConsentRequested:
								q := event.Payload.(ConsentRequest)
								if q.Kind != "receive_directory" || e != receiver || !e.ReplyReceiveDirectory(q.ID, dest) {
									t.Fatal("unexpected prompt inside an accepted device connection")
								}
							case "transfer.completed":
								done[e] = true
							case "transfer.failed":
								t.Fatalf("paired transfer failed: %+v", event.Error)
							}
						}
					}
					time.Sleep(time.Millisecond)
				}
				if len(done) != 2 {
					t.Fatal("both devices did not complete")
				}
				data, err := os.ReadFile(filepath.Join(dest, filepath.Base(path)))
				if err != nil || string(data) != string(payload) {
					t.Fatalf("received payload: %q %v", data, err)
				}
				if a.NearbyConnection() == nil || a.NearbyConnection().ID != leaseID || b.NearbyConnection() == nil {
					t.Fatal("connection ended with the file transfer")
				}
				if n1.closed.Load() != 0 || n2.closed.Load() != 0 {
					t.Fatal("P2P group removed before disconnect")
				}
			}
			time.Sleep(2100 * time.Millisecond) // Exercise the independent connection heartbeat after the transfer handle has finished.
			if a.NearbyConnection() == nil || b.NearbyConnection() == nil {
				t.Fatal("transfer cancellation closed the device connection")
			}
			a.DisconnectNearbyConnection()
			until := time.Now().Add(3 * time.Second)
			for b.NearbyConnection() != nil && time.Now().Before(until) {
				time.Sleep(time.Millisecond)
			}
			if a.NearbyConnection() != nil || b.NearbyConnection() != nil {
				t.Fatal("disconnect did not reach both devices")
			}
			if direct && (n1.closed.Load() != 1 || n2.closed.Load() != 1) {
				t.Fatal("owned P2P groups were not released exactly once")
			}
		})
	}
}
