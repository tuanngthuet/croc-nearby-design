//go:build linux && !android

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/schollz/croc/v11/src/engine"
	"github.com/schollz/croc/v11/src/discovery"
	"github.com/tuanngthuet/croc-nearby-design/new-app/native/bluez"
)

type testControlTrace struct {
	net.Conn
	t             *testing.T
	read, written atomic.Int64
}

type testDirectProvider struct {
	linuxWiFiDirect
	t *testing.T
}

func (p testDirectProvider) Join(ctx context.Context, address string) (engine.WiFiDirectNetwork, error) {
	p.t.Logf("Joining OS Wi-Fi Direct group: %s", address)
	network, err := p.linuxWiFiDirect.Join(ctx, address)
	if err != nil {
		p.t.Logf("Wi-Fi Direct native join failed: %v", err)
	} else {
		p.t.Logf("Wi-Fi Direct peer discovery ready: %s", address)
	}
	return network, err
}

func (c *testControlTrace) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	c.read.Add(int64(n))
	c.t.Logf("GATT read chunk=%d total=%d", n, c.read.Load())
	if err != nil {
		c.t.Logf("GATT read ended: bytes=%d written=%d error=%v", c.read.Load(), c.written.Load(), err)
	}
	return n, err
}
func (c *testControlTrace) Write(p []byte) (int, error) {
	n, err := c.Conn.Write(p)
	c.written.Add(int64(n))
	c.t.Logf("GATT write chunk=%d total=%d", n, c.written.Load())
	if err != nil {
		c.t.Logf("GATT write ended: read=%d bytes=%d error=%v", c.read.Load(), c.written.Load(), err)
	}
	return n, err
}

// Run the compiled test on the Linux host, alongside wifi_direct_test.dart on
// Android. GATT is deliberately the control stream, so LocalOnly forces the
// real Wi-Fi Direct route without changing network/firewall configuration.
func TestAndroidWiFiDirectHardware(t *testing.T) {
	if os.Getenv("CROC_TEST_ANDROID") != "1" {
		t.Skip("requires an attached Android test app and two WiFiDirect radios")
	}
	rounds := 1
	if value := os.Getenv("CROC_TEST_P2P_ROUNDS"); value != "" {
		var err error
		rounds, err = strconv.Atoi(value)
		if err != nil || rounds < 1 || rounds > 5 {
			t.Fatal("CROC_TEST_P2P_ROUNDS must be between 1 and 5")
		}
	}
	for round := 1; round <= rounds; round++ {
		if !t.Run(fmt.Sprintf("round_%d", round), testAndroidWiFiDirectRound) {
			break
		}
	}
}

func testAndroidWiFiDirectRound(t *testing.T) {
	secret := os.Getenv("CROC_TEST_SECRET")
	if secret == "" {
		t.Fatal("set CROC_TEST_SECRET")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Minute)
	defer cancel()
	local := engine.New()
	defer local.Shutdown()
	provider := bluez.Provider{}
	local.SetWiFiDirectProvider(testDirectProvider{t: t})
	service := discovery.NewService("Croc Direct Linux", 0, discovery.CapFileSend|discovery.CapFileReceive|discovery.CapWiFiDirect)
	destination := t.TempDir()
	config := engine.NearbyListenerConfig{Address: "0.0.0.0:0", Name: "Croc Direct Linux", Token: service.DiscoveryToken(), Destination: destination, Relay: engine.RelayOptions{LocalOnly: true}}
	address, err := local.ListenNearby(config)
	if err != nil {
		t.Fatal(err)
	}
	port, err := engine.NearbyPort(address)
	if err != nil {
		t.Fatal(err)
	}
	if os.Getenv("CROC_TEST_BIDIRECTIONAL_CONTROL") == "1" {
		server, err := provider.StartGATT(ctx, bluez.Metadata{Token: service.DiscoveryToken(), Name: config.Name, WiFiDirect: true})
		if err != nil {
			t.Fatal(err)
		}
		defer server.Close()
		if err := local.AttachNearbyControl(server); err != nil {
			t.Fatal(err)
		}
	}
	service.SetControlPort(port)
	// BLE hardware runs must not advertise a LAN candidate. Android may
	// automatically rejoin its saved AP after a P2P group closes; the legacy
	// standalone send API otherwise prefers that TCP control address.
	if os.Getenv("CROC_TEST_CONTROL") == "tcp" {
		if err := service.Start(); err != nil {
			t.Fatal(err)
		}
		defer service.Stop()
	}
	var mu sync.Mutex
	var sas, phoneSAS string
	commands := make(chan string, 2)
	phoneDone := make(chan struct{}, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+secret {
			http.Error(w, "forbidden", 403)
			return
		}
		var req struct {
			SAS    string `json:"sas"`
			Action string `json:"action"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
			http.Error(w, "invalid", 400)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/done" || r.URL.Path == "/stop" {
			json.NewEncoder(w).Encode(map[string]bool{"acknowledged": true})
			if flush, ok := w.(http.Flusher); ok {
				flush.Flush()
			}
			if r.URL.Path == "/stop" {
				cancel()
			} else {
				select {
				case phoneDone <- struct{}{}:
				default:
				}
			}
			return
		}
		if r.URL.Path == "/sas" {
			mu.Lock()
			phoneSAS = req.SAS
			match := sas != "" && sas == phoneSAS
			mu.Unlock()
			json.NewEncoder(w).Encode(map[string]bool{"match": match})
			return
		}
		if r.URL.Path == "/command" {
			if req.Action == "receive" {
				// Completed payload events precede deferred OS bearer cleanup.
				// A new Android GATT client must not reuse the old physical
				// link while Linux is still disconnecting its outgoing client.
				for local.TransferActive() {
					select {
					case <-ctx.Done():
						http.Error(w, "cleanup timeout", 503)
						return
					case <-time.After(20 * time.Millisecond):
					}
				}
			}
			select {
			case commands <- req.Action:
				json.NewEncoder(w).Encode(map[string]bool{"queued": true})
			default:
				http.Error(w, "busy", 409)
			}
			return
		}
		http.NotFound(w, r)
	})
	listener, err := net.Listen("tcp4", ":43191")
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go server.Serve(listener)
	defer server.Close()
	t.Logf("READY Android Wi-Fi Direct fixture API :43191 bootstrap=%s", os.Getenv("CROC_TEST_CONTROL"))
	payload := make([]byte, 65553)
	for i := range payload {
		payload[i] = byte(i*31 + 7)
	}
	source := filepath.Join(t.TempDir(), "direct-fixture")
	os.MkdirAll(filepath.Join(source, "empty"), 0700)
	os.WriteFile(filepath.Join(source, "tệp.bin"), payload, 0600)
	os.WriteFile(filepath.Join(source, "zero.bin"), nil, 0600)
	roles := []string{"send", "receive"}
	if os.Getenv("CROC_TEST_ANDROID_INITIATES") == "1" {
		roles = []string{"receive"}
	}
	for _, role := range roles {
		select {
		case command := <-commands:
			if command != role {
				t.Fatalf("expected %s, got %s", role, command)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		mu.Lock()
		sas, phoneSAS = "", ""
		mu.Unlock()
		var peer bluez.Observation
		var tcpAddress string
		incomingControl := role == "receive" && os.Getenv("CROC_TEST_BIDIRECTIONAL_CONTROL") == "1"
		if incomingControl {
			t.Log("Waiting for Android to initiate authenticated GATT control")
		} else if os.Getenv("CROC_TEST_CONTROL") == "tcp" {
			for tcpAddress == "" && ctx.Err() == nil {
				for _, candidate := range service.Peers() {
					if candidate.DisplayName == "Croc Direct Android" && candidate.LANAddr != "" {
						tcpAddress = candidate.LANAddr
						peer.Metadata.Token = candidate.DiscoveryToken
						break
					}
				}
				if tcpAddress == "" {
					time.Sleep(100 * time.Millisecond)
				}
			}
		} else {
			peer = findBluetoothTestPeer(t, ctx, provider, "Croc Direct Android")
		}
		if !incomingControl {
			t.Log("Peer found; opening authenticated control")
		}
		dial := func(ctx context.Context) (net.Conn, error) {
			if tcpAddress != "" {
				return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "tcp4", tcpAddress)
			}
			conn, err := provider.DialGATT(ctx, peer.Endpoint)
			if err != nil {
				return nil, err
			}
			return &testControlTrace{Conn: conn, t: t}, nil
		}
		var startErr *engine.TransferError
		if role == "send" {
			_, startErr = local.SendNearby(engine.NearbySendRequest{PeerToken: peer.Metadata.Token, LocalName: config.Name, Paths: []string{source}, DialControl: dial, Relay: config.Relay, PreferWiFiDirect: true})
		} else if !incomingControl {
			_, startErr = local.ReceiveNearby(engine.NearbyReceiveRequest{NearbyListenerConfig: config, PeerToken: peer.Metadata.Token, DialControl: dial})
		}
		if startErr != nil {
			t.Fatal(startErr)
		}
		ticker := time.NewTicker(20 * time.Millisecond)
		var pending *engine.ConsentRequest
		complete := false
		for !complete {
			for _, event := range local.PollEvents(64) {
				t.Logf("engine event: %s", event.Type)
				switch event.Type {
				case engine.EventConsentRequested:
					req := event.Payload.(engine.ConsentRequest)
					if req.Kind == "verify" {
						mu.Lock()
						sas = req.SAS
						mu.Unlock()
						pending = &req
					} else {
						if req.BytesTotal != int64(len(payload)) {
							t.Fatalf("unexpected offer %+v", req)
						}
						local.ReplyConsent(req.ID, true)
					}
				case "transfer.failed", "transfer.cancelled":
					t.Fatalf("%s: %+v", event.Type, event.Error)
				case "transfer.completed":
					var result struct {
						Route      string `json:"route"`
						BytesTotal int64  `json:"bytes_total"`
						FilesCount int    `json:"files_count"`
					}
					raw, _ := json.Marshal(event.Payload)
					if err := json.Unmarshal(raw, &result); err != nil {
						t.Fatal(err)
					}
					if result.Route != "wifi_direct" || result.BytesTotal != int64(len(payload)) || result.FilesCount != 2 {
						t.Fatalf("unexpected result %+v", result)
					}
					complete = true
				}
			}
			mu.Lock()
			match := sas != "" && sas == phoneSAS
			mu.Unlock()
			if pending != nil && match {
				local.ReplyConsent(pending.ID, true)
				pending = nil
			}
			select {
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case <-ticker.C:
			}
		}
		ticker.Stop()
		if role == "receive" {
			data, err := os.ReadFile(filepath.Join(destination, "direct-fixture", "tệp.bin"))
			if err != nil || !bytes.Equal(data, payload) {
				t.Fatalf("received file differs: %v", err)
			}
		}
		t.Log(fmt.Sprintf("PASS Linux %s Android: Wi-Fi Direct bytes=%d SHA256=%x", role, len(payload), sha256.Sum256(payload)))
	}
	// Keep the GATT server alive until Android has consumed its final result.
	// A local completion event alone is not permission to destroy the peer's
	// still-draining control bearer in this hardware fixture.
	select {
	case <-phoneDone:
		t.Log("Android acknowledged both completed transfers")
	case <-ctx.Done():
		t.Fatal("Android did not acknowledge completion before cleanup")
	}
}
