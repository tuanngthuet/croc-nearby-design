package nearby

import (
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/croc-nearby/core/policy"
	"github.com/croc-nearby/core/session"
)

func TestSanitizeRelativePath(t *testing.T) {
	valid := []struct {
		in   string
		want string
	}{
		{"hello.txt", "hello.txt"},
		{"docs\\report:2026?.pdf", "docs/report_2026_.pdf"},
	}
	for _, tc := range valid {
		got, err := SanitizeRelativePath(tc.in)
		if err != nil || got != tc.want {
			t.Fatalf("SanitizeRelativePath(%q) = (%q, %v), want (%q, nil)", tc.in, got, err, tc.want)
		}
	}

	invalid := []string{
		"",
		"../secret.txt",
		"a/../../secret.txt",
		"/etc/passwd",
		"C:\\Windows\\System32",
		"bad\x00name.txt",
	}
	for _, in := range invalid {
		if _, err := SanitizeRelativePath(in); err == nil {
			t.Fatalf("expected error for unsafe path %q", in)
		}
	}
}

func TestTLS13HandshakeSASAndNearbyFileTransfer(t *testing.T) {
	aliceID, err := session.NewDeviceIdentity()
	if err != nil {
		t.Fatalf("NewDeviceIdentity alice: %v", err)
	}
	bobID, err := session.NewDeviceIdentity()
	if err != nil {
		t.Fatalf("NewDeviceIdentity bob: %v", err)
	}

	srcDir := t.TempDir()
	dstDir := t.TempDir()
	srcFile := filepath.Join(srcDir, "sample.txt")
	content := []byte("Nearby LAN/Classic stream payload verified with SHA-256")
	if err := os.WriteFile(srcFile, content, 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	manifest, localMap, _, err := BuildManifest("tr_nearby_1", []string{srcFile})
	if err != nil {
		t.Fatalf("BuildManifest: %v", err)
	}

	c1, c2 := net.Pipe()
	defer c1.Close()
	defer c2.Close()

	errCh := make(chan error, 1)
	var bobSAS string
	go func() {
		tlsServer, peerID, sas, hErr := bobID.HandshakeTLS(c2, false, 5*time.Second)
		if hErr != nil {
			errCh <- hErr
			return
		}
		defer tlsServer.Close()
		if peerID != aliceID.PeerID {
			errCh <- os.ErrPermission
			return
		}
		bobSAS = sas
		_, _, rErr := ReceiveStream(tlsServer, dstDir, false, nil)
		errCh <- rErr
	}()

	tlsClient, peerID, aliceSAS, err := aliceID.HandshakeTLS(c1, true, 5*time.Second)
	if err != nil {
		t.Fatalf("client HandshakeTLS: %v", err)
	}
	defer tlsClient.Close()

	if peerID != bobID.PeerID {
		t.Fatalf("expected bob PeerID %s, got %s", bobID.PeerID, peerID)
	}

	if err := SendStream(tlsClient, manifest, localMap, nil); err != nil {
		t.Fatalf("SendStream: %v", err)
	}
	if rErr := <-errCh; rErr != nil {
		t.Fatalf("ReceiveStream: %v", rErr)
	}

	if aliceSAS == "" || len(aliceSAS) != 6 || aliceSAS != bobSAS {
		t.Fatalf("SAS mismatch: alice=%q bob=%q", aliceSAS, bobSAS)
	}

	gotBytes, err := os.ReadFile(filepath.Join(dstDir, "sample.txt"))
	if err != nil || string(gotBytes) != string(content) {
		t.Fatalf("received file content mismatch: %q (%v)", string(gotBytes), err)
	}
}

func TestPolicyRoutesAndNonFallbackErrors(t *testing.T) {
	online := policy.PlannedRoutes(policy.RouteCandidate{OfflineOnly: false})
	if len(online) != 3 || online[0] != policy.RouteLANDirect ||
		online[1] != policy.RouteCrocRelay || online[2] != policy.RouteBluetoothClassic {
		t.Fatalf("unexpected online route order: %v", online)
	}

	offline := policy.PlannedRoutes(policy.RouteCandidate{OfflineOnly: true})
	if len(offline) != 2 || offline[0] != policy.RouteLANDirect ||
		offline[1] != policy.RouteBluetoothClassic {
		t.Fatalf("unexpected offline route order: %v", offline)
	}

	if policy.ShouldFallback(session.ErrRequestRejected) ||
		policy.ShouldFallback(session.ErrAuthFailed) ||
		policy.ShouldFallback(session.ErrChecksumMismatch) {
		t.Fatalf("non-recoverable errors must not trigger fallback")
	}
	if !policy.ShouldFallback(session.ErrRouteTimeout) ||
		!policy.ShouldFallback(session.ErrRelayUnavailable) {
		t.Fatalf("connectivity errors must allow fallback")
	}
}
