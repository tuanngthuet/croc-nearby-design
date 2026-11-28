package engine

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/schollz/croc/v11/internal/enginesession"
	"github.com/schollz/croc/v11/internal/nearby"
)

func TestNearbyMaximumEntryCount(t *testing.T) {
	if os.Getenv("CROC_TEST_MANY_FILES") != "1" {
		t.Skip("enable CROC_TEST_MANY_FILES=1 for a 4096-entry LAN transfer")
	}
	const count = 4095 // The enclosing folder is the remaining manifest entry.
	source := filepath.Join(t.TempDir(), "fixture")
	if err := os.Mkdir(source, 0o700); err != nil {
		t.Fatal(err)
	}
	name := func(index int) string { return fmt.Sprintf("tệp-%04d.txt", index) }
	contents := func(index int) []byte {
		if index%127 == 0 {
			return nil
		}
		return []byte(fmt.Sprintf("small file %04d\n", index))
	}
	var total int64
	for index := range count {
		data := contents(index)
		if err := os.WriteFile(filepath.Join(source, name(index)), data, 0o600); err != nil {
			t.Fatal(err)
		}
		total += int64(len(data))
	}
	sender, receiver := New(), New()
	t.Cleanup(sender.Shutdown)
	t.Cleanup(receiver.Shutdown)
	destination := t.TempDir()
	address, err := receiver.ListenNearby(NearbyListenerConfig{
		Address: "127.0.0.1:0", Token: "many-files", Name: "Receiver",
		Destination: destination, Relay: RelayOptions{LocalOnly: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	if _, err := sender.SendNearby(NearbySendRequest{
		Address: address, PeerToken: "many-files", LocalName: "Sender",
		Paths: []string{source}, Relay: RelayOptions{LocalOnly: true},
	}); err != nil {
		t.Fatal(err)
	}
	left := waitEvent(t, sender, EventConsentRequested).Payload.(ConsentRequest)
	right := waitEvent(t, receiver, EventConsentRequested).Payload.(ConsentRequest)
	if left.SAS == "" || left.SAS != right.SAS ||
		!sender.ReplyConsent(left.ID, true) || !receiver.ReplyConsent(right.ID, true) {
		t.Fatal("could not compare SAS")
	}
	offer := waitEvent(t, receiver, EventConsentRequested).Payload.(ConsentRequest)
	if offer.FilesCount != count || offer.FolderCount != 1 || offer.BytesTotal != total ||
		!receiver.ReplyConsent(offer.ID, true) {
		t.Fatalf("unexpected maximum-entry offer: %+v", offer)
	}
	for _, node := range []*Engine{sender, receiver} {
		result := waitEventWithin(t, node, enginesession.EventTransferCompleted, 4*time.Minute).Payload.(enginesession.CompletedPayload)
		if result.Route != lanRoute || result.FilesCount != count || result.BytesTotal != total {
			t.Fatalf("unexpected maximum-entry result: %+v", result)
		}
	}
	target := filepath.Join(destination, "fixture")
	entries, err := os.ReadDir(target)
	if err != nil || len(entries) != count {
		t.Fatalf("unexpected received directory: files=%d, error=%v", len(entries), err)
	}
	for index := range count {
		data, err := os.ReadFile(filepath.Join(target, name(index)))
		if err != nil || !bytes.Equal(data, contents(index)) {
			t.Fatalf("file %d differs: %v", index, err)
		}
	}
	if err := os.WriteFile(filepath.Join(source, "one-too-many.txt"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := nearby.Prepare(t.Context(), []string{source}); err == nil {
		t.Fatal("source preparation accepted more than 4096 manifest entries")
	}
	t.Logf("entries=%d files=%d bytes=%d elapsed=%s", count+1, count, total, time.Since(started))
}
