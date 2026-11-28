package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/schollz/croc/v11/internal/enginesession"
	"github.com/schollz/croc/v11/src/models"
	"github.com/schollz/croc/v11/src/savedpeer"
	"github.com/schollz/croc/v11/src/tcp"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestSavedDeviceFCMTransfer(t *testing.T)                       { testSavedDeviceTransfer(t, false) }
func TestSavedDeviceUDPInvitationStillUsesPublicRelay(t *testing.T) { testSavedDeviceTransfer(t, true) }
func testSavedDeviceTransfer(t *testing.T, lan bool) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	control, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	data, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, port, _ := net.SplitHostPort(data.Addr().String())
	var wg sync.WaitGroup
	wg.Go(func() {
		tcp.RunWithListener(control, models.DEFAULT_PASSPHRASE, tcp.WithCtx(ctx), tcp.WithBanner(port))
	})
	wg.Go(func() { tcp.RunWithListener(data, models.DEFAULT_PASSPHRASE, tcp.WithCtx(ctx)) })
	t.Cleanup(func() { cancel(); control.Close(); data.Close(); wg.Wait() })
	a, b := New(), New()
	defer a.Shutdown()
	defer b.Shutdown()
	if err = a.EnableSavedDevices(t.TempDir(), "A", "OS A", nil); err != nil {
		t.Fatal(err)
	}
	if err = b.EnableSavedDevices(t.TempDir(), "B", "OS B", nil); err != nil {
		t.Fatal(err)
	}
	a.saved.relays = []string{control.Addr().String()}
	b.saved.relays = append([]string(nil), a.saved.relays...)
	if err = a.SavedConfigure("token-a", "desktop"); err != nil {
		t.Fatal(err)
	}
	if err = b.SavedConfigure("token-b", "desktop"); err != nil {
		t.Fatal(err)
	}
	transport := testPushRoute{"token-a": a, "token-b": b}
	a.saved.mu.Lock()
	if lan {
		a.saved.sender = silentPush{}
	} else {
		a.saved.sender = transport
	}
	a.saved.mu.Unlock()
	b.saved.mu.Lock()
	if lan {
		b.saved.sender = silentPush{}
	} else {
		b.saved.sender = transport
	}
	b.saved.mu.Unlock()
	source := filepath.Join(t.TempDir(), "saved.bin")
	payload := bytes.Repeat([]byte("same key, fresh nonce\n"), 4000)
	os.WriteFile(source, payload, 0600)
	relay := RelayOptions{Address: control.Addr().String(), RelayOnly: true}
	if _, failure := a.SendByCode(SendRequest{pairOnly: true, Relay: relay}); failure != nil {
		t.Fatal(failure)
	}
	code := waitEvent(t, a, enginesession.EventTransferCodeReady).Payload.(enginesession.CodeReadyPayload).CodePhrase
	if _, failure := b.ReceiveByCode(ReceiveRequest{pairOnly: true, Code: code, Directory: t.TempDir(), Relay: relay}, func(context.Context, Question) (bool, error) { return true, nil }); failure != nil {
		t.Fatal(failure)
	}
	waitEvent(t, a, enginesession.EventTransferCompleted)
	waitEvent(t, b, enginesession.EventTransferCompleted)
	aid, bid := a.savedStore().Identity().ID, b.savedStore().Identity().ID
	if lan {
		announce := func(e *Engine) []byte {
			localID := e.savedStore().Identity().ID
			deadline := time.Now().Add(3 * time.Second)
			for time.Now().Before(deadline) {
				e.saved.mu.Lock()
				l := e.saved.lan
				if l != nil {
					raw, _ := json.Marshal(savedPresence{1, "croc-chat", localID, l.udp.LocalAddr().(*net.UDPAddr).Port})
					e.saved.mu.Unlock()
					return raw
				}
				e.saved.mu.Unlock()
				time.Sleep(10 * time.Millisecond)
			}
			t.Fatal("LAN listener not ready")
			return nil
		}
		ra, rb := announce(a), announce(b)
		// A discovered TCP hint must never replace the public relay.
		poison := func(raw []byte) []byte {
			var m map[string]any
			_ = json.Unmarshal(raw, &m)
			m["relay_port"] = 1
			raw, _ = json.Marshal(m)
			return raw
		}
		ra, rb = poison(ra), poison(rb)
		a.observeSavedLAN(net.IPv4(127, 0, 0, 1), rb)
		b.observeSavedLAN(net.IPv4(127, 0, 0, 1), ra)
	}

	_ = aid
	target := t.TempDir()
	if err = b.SavedReceiveDirectory(target); err != nil {
		t.Fatal(err)
	}
	request, err := a.SavedSend(ctx, bid, []string{source}, "")
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		b.saved.mu.Lock()
		j := b.saved.jobs[request]
		b.saved.mu.Unlock()
		if j != nil {
			break
		}
		b.wakeSaved()
		time.Sleep(50 * time.Millisecond)
	}
	a.wakeSaved()
	b.wakeSaved()
	waitEventWithin(t, a, enginesession.EventTransferCompleted, 20*time.Second)
	waitEventWithin(t, b, enginesession.EventTransferCompleted, 20*time.Second)
	target = filepath.Join(target, "chat-"+request)
	got, err := os.ReadFile(filepath.Join(target, "saved.bin"))
	if err != nil || !bytes.Equal(got, payload) {
		t.Fatal("FCM->saved-key TCP payload mismatch", err)
	}
	a.saved.mu.Lock()
	state := a.saved.jobs[request].State
	if lan {
		h := a.saved.handshakes[a.saved.jobs[request].Notice.PairID]
		if h == nil || h.signaledBy != "lan" || h.relay != control.Addr().String() {
			t.Error("UDP invitation must still open the configured public relay")
		}
	}
	a.saved.mu.Unlock()
	if state != "completed" {
		t.Fatal("sender did not use Croc terminal status", state)
	}
	if err = b.ChatPublicationFailed(request, "destination unavailable"); err != nil {
		t.Fatal(err)
	}
	if err = b.ChatPublished(request, target); err != nil {
		t.Fatal(err)
	}
	for _, push := range b.savedStore().Pending() {
		if envelopeState(push.Data) == "delivered" || envelopeState(push.Data) == "receipt_ack" {
			t.Fatal("retired delivery receipt was queued")
		}
	}
	if err = b.SavedRename("B renamed 😄"); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		peer, err := a.savedStore().Peer(bid)
		if err == nil && peer.Name == "B renamed 😄" {
			break
		}
		a.wakeSaved()
		b.wakeSaved()
		time.Sleep(30 * time.Millisecond)
	}
	peer, err := a.savedStore().Peer(bid)
	if err != nil || peer.Name != "B renamed 😄" {
		t.Fatal("profile rename not broadcast", err)
	}
	if err = a.SavedForget(bid); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if _, err = b.savedStore().Peer(aid); err != nil {
			break
		}
		a.wakeSaved()
		b.wakeSaved()
		time.Sleep(100 * time.Millisecond)
	}
	if _, err = b.savedStore().Peer(aid); err == nil {
		t.Fatal("offline revocation did not propagate")
	}

	deadline = time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		pending := false
		for _, push := range a.savedStore().Pending() {
			if push.ProofHash != "" {
				pending = true
			}
		}
		if !pending {
			return
		}
		a.wakeSaved()
		b.wakeSaved()
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("revocation ACK did not retire durable outbox")
}

func TestSavedStartupIsNotReplayedAfterRestart(t *testing.T) {
	dir := t.TempDir()
	a := New()
	if err := a.EnableSavedDevices(dir, "A", "same OS", nil); err != nil {
		t.Fatal(err)
	}
	request := "00000000-0000-4000-8000-000000000009"
	job := savedJob{RequestID: request, State: "starting", Notice: savedpeer.Notice{Expires: time.Now().Add(time.Hour).Unix()}}
	if err := a.savedStore().SaveJob(request, &job); err != nil {
		t.Fatal(err)
	}
	a.Shutdown()
	b := New()
	defer b.Shutdown()
	if err := b.EnableSavedDevices(dir, "A", "same OS", nil); err != nil {
		t.Fatal(err)
	}
	b.saved.mu.Lock()
	state := b.saved.jobs[request].State
	b.saved.mu.Unlock()
	if state != "interrupted" {
		t.Fatal("crashed startup could reuse its nonce epoch:", state)
	}
}

type testPushRoute map[string]*Engine

func (r testPushRoute) Send(ctx context.Context, token, platform string, data map[string]string) error {
	if len(data) != 2 || len(data["uuid"]) != 36 || (data["step"] != "HELLO" && data["step"] != "READY" && data["step"] != "ACK") {
		return fmt.Errorf("FCM leaked control metadata")
	}
	peer := r[token]
	if peer == nil {
		return fmt.Errorf("unknown FCM token")
	}
	return peer.SavedReceivePush(data)
}

// A valid FCM send with no response must not block UDP rendezvous at the public relay.
type silentPush struct{}

func (silentPush) Send(_ context.Context, _, _ string, data map[string]string) error {
	if len(data) != 2 || len(data["uuid"]) != 36 {
		return fmt.Errorf("unexpected FCM payload")
	}
	return nil
}
