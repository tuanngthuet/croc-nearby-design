//go:build windows

package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/denisbrodbeck/machineid"
	"github.com/schollz/croc/v11/src/engine"
	"github.com/schollz/croc/v11/src/fcmpush"
	"github.com/schollz/croc/v11/src/savedpeer"
)

func TestWindowsLiveFCMAndRadioProbes(t *testing.T) {
	if os.Getenv("CROC_LIVE_WINDOWS_SMOKE") != "1" {
		t.Skip("set CROC_LIVE_WINDOWS_SMOKE=1 to run live Windows hardware/FCM smoke test")
	}

	// 1. Live Windows Wi-Fi Direct station radio probe.
	wifiStatus := wifiDirectStatus()
	t.Logf("Live Windows Wi-Fi station status: %s", wifiStatus)

	// 2. Live Windows WinRT BLE radio probe.
	bleStatus := bluetoothRadioStatus()
	t.Logf("Live Windows WinRT BLE status: %s", bleStatus)

	// 3. Live Windows desktop FCM MCS registration + real HTTP v1 self-push roundtrip.
	raw, err := firebaseFiles.ReadFile("firebase-config.json")
	if err != nil {
		t.Fatalf("read embedded firebase-config.json: %v", err)
	}
	var cfg fcmpush.Config
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatalf("unmarshal firebase-config.json: %v", err)
	}
	if cfg.ProjectID == "" || cfg.DesktopAppID == "" || (cfg.PrivateKey == "" && cfg.PushEndpoint == "") {
		t.Fatalf("embedded Firebase config incomplete: project=%q desktop_app=%q push_endpoint=%q", cfg.ProjectID, cfg.DesktopAppID, cfg.PushEndpoint)
	}

	dir := filepath.Join(t.TempDir(), "saved-devices")
	id, err := machineid.ID()
	if err != nil || id == "" {
		t.Fatalf("machineid.ID: %v", err)
	}
	e := engine.New()
	defer e.Shutdown()
	if err := e.EnableSavedDevices(dir, "WindowsLiveSmoke", savedpeer.Binding(id+"/smoke"), platformKeyring(dir)); err != nil {
		t.Fatalf("EnableSavedDevices: %v", err)
	}

	tokenCh := make(chan string, 2)
	received := make(chan map[string]string, 4)
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer cancel()
	go func() {
		_ = fcmpush.Receive(ctx, cfg, e.SavedStoreForHost(),
			func(tok string) error {
				_ = e.SavedConfigure(tok, "desktop")
				select {
				case tokenCh <- tok:
				default:
				}
				return nil
			},
			func(data map[string]string) error {
				select {
				case received <- data:
				default:
				}
				return nil
			})
	}()

	var token string
	select {
	case token = <-tokenCh:
	case <-time.After(20 * time.Second):
		t.Fatal("Windows desktop FCM receiver did not register a token within 20s")
	}
	if token == "" {
		t.Fatal("empty Windows desktop FCM token")
	}
	t.Logf("Windows desktop FCM token registered via MCS (len=%d)", len(token))

	sender, err := fcmpush.NewSender(cfg)
	if err != nil {
		t.Fatalf("NewSender: %v", err)
	}
	myUUID := e.SavedStoreForHost().Identity().ID
	if err := sender.Send(ctx, token, "desktop", map[string]string{"uuid": myUUID, "step": "HELLO"}); err != nil {
		t.Fatalf("FCM HTTP v1 Send failed: %v", err)
	}

	select {
	case msg := <-received:
		if msg["uuid"] != myUUID || msg["step"] != "HELLO" {
			t.Fatalf("unexpected FCM payload received: %+v", msg)
		}
		t.Logf("Windows desktop FCM MCS roundtrip PASS: uuid=%s step=%s", msg["uuid"], msg["step"])
	case <-time.After(15 * time.Second):
		t.Fatal("timed out waiting for Windows MCS receiver to receive real FCM push")
	}
}
