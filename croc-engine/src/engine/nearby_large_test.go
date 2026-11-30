package engine

import (
	"crypto/sha256"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/schollz/croc/v11/internal/enginesession"
)

func TestNearbyLargeFileOverFourGiB(t *testing.T) {
	if os.Getenv("CROC_TEST_LARGE") != "1" {
		t.Skip("enable CROC_TEST_LARGE=1 with at least 5 GiB of free temporary storage")
	}
	const size = int64(4<<30) + 17
	source := filepath.Join(t.TempDir(), "large.bin")
	file, err := os.OpenFile(source, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Truncate(size); err != nil {
		file.Close()
		t.Fatal(err)
	}
	for _, offset := range []int64{0, 1<<31 - 8, 1<<32 - 8, size - 8} {
		if _, err := file.WriteAt([]byte("boundary"), offset); err != nil {
			file.Close()
			t.Fatal(err)
		}
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	sender, receiver := New(), New()
	t.Cleanup(sender.Shutdown)
	t.Cleanup(receiver.Shutdown)
	destination := t.TempDir()
	address, err := receiver.ListenNearby(NearbyListenerConfig{
		Address: "127.0.0.1:0", Token: "large-file-test", Name: "Receiver",
		Destination: destination, Relay: RelayOptions{LocalOnly: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sender.SendNearby(NearbySendRequest{
		Address: address, PeerToken: "large-file-test", LocalName: "Sender",
		Paths: []string{source}, Relay: RelayOptions{LocalOnly: true},
	}); err != nil {
		t.Fatal(err)
	}
	var verification [2]ConsentRequest
	var progress [2]int64
	var completed [2]bool
	var peakHeap uint64
	started := time.Now()
	deadline := started.Add(8 * time.Minute)
	for !completed[0] || !completed[1] {
		for index, node := range []*Engine{sender, receiver} {
			for _, event := range node.PollEvents(64) {
				switch event.Type {
				case EventConsentRequested:
					request := event.Payload.(ConsentRequest)
					if request.Kind == "verify" {
						verification[index] = request
					} else if request.Kind != "accept" || request.BytesTotal != size || !node.ReplyConsent(request.ID, true) {
						t.Fatalf("unexpected large-file offer: %+v", request)
					}
				case enginesession.EventTransferProgress:
					data := event.Payload.(enginesession.ProgressPayload)
					if data.BytesTotal != size || data.BytesTransferred < progress[index] || data.BytesTransferred > size {
						t.Fatalf("invalid progress across 32-bit boundaries: %+v", data)
					}
					progress[index] = data.BytesTransferred
				case enginesession.EventTransferCompleted:
					data := event.Payload.(enginesession.CompletedPayload)
					if data.Route != lanRoute || data.BytesTotal != size || data.FilesCount != 1 {
						t.Fatalf("invalid completed result: %+v", data)
					}
					completed[index] = true
				case enginesession.EventTransferFailed, enginesession.EventTransferCancelled:
					t.Fatalf("large-file transfer stopped: %+v", event)
				}
			}
		}
		if verification[0].ID != "" && verification[1].ID != "" {
			if verification[0].SAS != verification[1].SAS ||
				!sender.ReplyConsent(verification[0].ID, true) || !receiver.ReplyConsent(verification[1].ID, true) {
				t.Fatal("could not verify the large-file session")
			}
			verification = [2]ConsentRequest{}
		}
		if time.Now().After(deadline) {
			t.Fatal("large-file transfer timed out")
		}
		var memory runtime.MemStats
		runtime.ReadMemStats(&memory)
		peakHeap = max(peakHeap, memory.HeapAlloc)
		time.Sleep(20 * time.Millisecond)
	}
	for index, bytes := range progress {
		if bytes != size {
			t.Fatalf("node %d did not report complete 64-bit progress: %d", index, bytes)
		}
	}
	hash := func(name string) [sha256.Size]byte {
		t.Helper()
		file, err := os.Open(name)
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		digest := sha256.New()
		if count, err := io.Copy(digest, file); err != nil || count != size {
			t.Fatalf("could not hash all large-file bytes: %d, %v", count, err)
		}
		var result [sha256.Size]byte
		copy(result[:], digest.Sum(nil))
		return result
	}
	sentHash := hash(source)
	if receivedHash := hash(filepath.Join(destination, "large.bin")); sentHash != receivedHash {
		t.Fatalf("large-file SHA-256 differs: sent %x, received %x", sentHash, receivedHash)
	}
	t.Logf("bytes=%d sha256=%x elapsed=%s sampled_peak_go_heap=%d", size, sentHash, time.Since(started), peakHeap)
}
