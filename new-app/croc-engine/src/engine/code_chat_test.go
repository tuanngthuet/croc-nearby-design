package engine

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/schollz/croc/v11/internal/enginesession"
)

func TestCodeTransfersAppendToTheAuthenticatedConversation(t *testing.T) {
	relay := testRelay(t)
	a, b := New(), New()
	defer a.Shutdown()
	defer b.Shutdown()
	if err := a.EnableSavedDevices(t.TempDir(), "A", "A", nil); err != nil {
		t.Fatal(err)
	}
	if err := b.EnableSavedDevices(t.TempDir(), "B", "B", nil); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(t.TempDir(), "chat-file.txt")
	contents := []byte("Croc code transfer and chat history\n")
	if err := os.WriteFile(source, contents, 0600); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		sender, receiver := a, b
		if i == 1 {
			sender, receiver = b, a
		}
		request := SendRequest{Paths: []string{source}, Relay: relay}
		if i == 2 {
			request.Paths = nil
			request.Text = "Tin nhắn bằng mã Croc"
		}
		if _, err := sender.SendByCode(request); err != nil {
			t.Fatal(err)
		}
		code := waitEvent(t, sender, enginesession.EventTransferCodeReady).Payload.(enginesession.CodeReadyPayload).CodePhrase
		destination := t.TempDir()
		if _, err := receiver.ReceiveByCode(ReceiveRequest{Code: code, Directory: destination, Relay: relay}, func(context.Context, Question) (bool, error) { return true, nil }); err != nil {
			t.Fatal(err)
		}
		received := waitEvent(t, receiver, enginesession.EventTransferCompleted).Payload.(enginesession.CompletedPayload)
		sent := waitEvent(t, sender, enginesession.EventTransferCompleted).Payload.(enginesession.CompletedPayload)
		if received.SavedRequestID == "" || sent.SavedRequestID == "" {
			t.Fatal("code transfer has no chat reference")
		}
		for _, e := range []*Engine{a, b} {
			if got := len(e.savedStore().Views()); got != 1 {
				t.Fatalf("got %d conversations, want one", got)
			}
			jobs := e.savedStore().Jobs()
			if len(jobs) != i+1 {
				t.Fatalf("persisted %d messages, want %d", len(jobs), i+1)
			}
		}
		var incoming, outgoing savedJob
		if err := json.Unmarshal(receiver.savedStore().Jobs()[received.SavedRequestID], &incoming); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(sender.savedStore().Jobs()[sent.SavedRequestID], &outgoing); err != nil {
			t.Fatal(err)
		}
		if !incoming.Incoming || incoming.State != "received" || incoming.PeerID != sender.savedStore().Identity().ID || incoming.Directory != destination {
			t.Fatalf("wrong received chat message: %+v", incoming)
		}
		if outgoing.Incoming || outgoing.State != "completed" || outgoing.PeerID != receiver.savedStore().Identity().ID {
			t.Fatalf("wrong sent chat message: %+v", outgoing)
		}
		if i < 2 {
			if len(incoming.Notice.Labels) != 1 || incoming.Notice.Labels[0] != "chat-file.txt" || outgoing.Notice.Bytes != int64(len(contents)) {
				t.Fatal("file metadata not recorded")
			}
			data, err := os.ReadFile(filepath.Join(destination, "chat-file.txt"))
			if err != nil || string(data) != string(contents) {
				t.Fatalf("received data: %q, %v", data, err)
			}
		} else if incoming.Text != request.Text || outgoing.Text != request.Text || incoming.Notice.Kind != "text" {
			t.Fatal("text metadata not recorded")
		}
		if err := receiver.ChatPublished(received.SavedRequestID, destination); err != nil {
			t.Fatal(err)
		}
		var published savedJob
		if err := json.Unmarshal(receiver.savedStore().Jobs()[received.SavedRequestID], &published); err != nil {
			t.Fatal(err)
		}
		if !published.Published || published.State != "completed" || published.PublishedDirectory != destination {
			t.Fatal("received chat message did not publish")
		}
	}
}
