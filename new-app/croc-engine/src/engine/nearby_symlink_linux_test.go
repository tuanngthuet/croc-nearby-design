package engine

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/schollz/croc/v11/internal/enginesession"
)

func TestNearbyReportsSkippedLinksAndTransfersRegularFiles(t *testing.T) {
	source := filepath.Join(t.TempDir(), "fixture")
	if err := os.Mkdir(source, 0o700); err != nil {
		t.Fatal(err)
	}
	const contents = "regular selected file"
	if err := os.WriteFile(filepath.Join(source, "regular.txt"), []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "outside.txt"), []byte("outside fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, target := range map[string]string{
		"file-link":      filepath.Join(outside, "outside.txt"),
		"directory-link": outside,
	} {
		if err := os.Symlink(target, filepath.Join(source, name)); err != nil {
			t.Fatal(err)
		}
	}
	sender, receiver := New(), New()
	t.Cleanup(sender.Shutdown)
	t.Cleanup(receiver.Shutdown)
	destination := t.TempDir()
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
	var skipped SourcesSkippedPayload
	left := waitEvent(t, sender, EventConsentRequested, func(event Event) {
		if event.Type == EventSourcesSkipped {
			skipped = event.Payload.(SourcesSkippedPayload)
		}
	}).Payload.(ConsentRequest)
	if skipped.Count != 2 || len(skipped.Paths) != 2 {
		t.Fatalf("sender did not report skipped links: %+v", skipped)
	}
	right := waitEvent(t, receiver, EventConsentRequested).Payload.(ConsentRequest)
	if left.SAS != right.SAS || !sender.ReplyConsent(left.ID, true) || !receiver.ReplyConsent(right.ID, true) {
		t.Fatal("could not confirm SAS")
	}
	offer := waitEvent(t, receiver, EventConsentRequested).Payload.(ConsentRequest)
	if offer.FilesCount != 1 || offer.BytesTotal != int64(len(contents)) || !receiver.ReplyConsent(offer.ID, true) {
		t.Fatalf("offer included unexpected source content: %+v", offer)
	}
	for _, node := range []*Engine{sender, receiver} {
		waitEvent(t, node, enginesession.EventTransferCompleted)
	}
	data, err := os.ReadFile(filepath.Join(destination, "fixture", "regular.txt"))
	if err != nil || string(data) != contents {
		t.Fatalf("regular file changed: %v", err)
	}
	entries, err := os.ReadDir(filepath.Join(destination, "fixture"))
	if err != nil || len(entries) != 1 {
		t.Fatalf("receiver wrote skipped content: entries=%d, error=%v", len(entries), err)
	}
}
