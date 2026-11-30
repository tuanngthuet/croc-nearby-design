package engine

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/schollz/croc/v11/internal/enginesession"
)

func TestNearbySelectsDirectoryOnlyForAcceptedFileOffer(t *testing.T) {
	for _, acceptDirectory := range []bool{false, true} {
		name := "cancel"
		if acceptDirectory {
			name = "choose"
		}
		t.Run(name, func(t *testing.T) {
			sender, receiver := New(), New()
			defer sender.Shutdown()
			defer receiver.Shutdown()
			original, chosen := t.TempDir(), t.TempDir()
			source := filepath.Join(t.TempDir(), "tệp.txt")
			payload := bytes.Repeat([]byte("payload"), 1024)
			if err := os.WriteFile(source, payload, 0600); err != nil {
				t.Fatal(err)
			}
			address, err := receiver.ListenNearby(NearbyListenerConfig{Address: "127.0.0.1:0", Name: "receiver", Token: "target", Destination: original, SelectReceiveDirectory: true})
			if err != nil {
				t.Fatal(err)
			}
			if events := receiver.PollEvents(64); len(events) != 0 {
				t.Fatal("prompted at startup", events)
			}
			if _, failure := sender.SendNearby(NearbySendRequest{Address: address, PeerToken: "target", LocalName: "sender", Paths: []string{source}}); failure != nil {
				t.Fatal(failure)
			}
			a := waitEvent(t, sender, EventConsentRequested).Payload.(ConsentRequest)
			b := waitEvent(t, receiver, EventConsentRequested).Payload.(ConsentRequest)
			if a.Kind != "verify" || b.Kind != "verify" || a.SAS != b.SAS {
				t.Fatal("verification missing")
			}
			if receiver.ReplyReceiveDirectory(b.ID, chosen) {
				t.Fatal("directory reply accepted for SAS")
			}
			sender.ReplyConsent(a.ID, true)
			receiver.ReplyConsent(b.ID, true)
			offer := waitEvent(t, receiver, EventConsentRequested).Payload.(ConsentRequest)
			if offer.Kind != "accept" {
				t.Fatal("directory requested before offer acceptance", offer)
			}
			receiver.ReplyConsent(offer.ID, true)
			directory := waitEvent(t, receiver, EventConsentRequested).Payload.(ConsentRequest)
			if directory.Kind != "receive_directory" || directory.BytesTotal != int64(len(payload)) {
				t.Fatal("incorrect directory request", directory)
			}
			for _, root := range []string{original, chosen} {
				entries, err := os.ReadDir(root)
				if err != nil || len(entries) != 0 {
					t.Fatal("wrote payload before directory selection", entries, err)
				}
			}
			if receiver.ReplyConsent(directory.ID, true) || receiver.ReplyReceiveDirectory("stale", chosen) || receiver.ReplyReceiveDirectory(directory.ID, "") {
				t.Fatal("invalid directory selection accepted")
			}
			if !acceptDirectory {
				if !receiver.ReplyConsent(directory.ID, false) {
					t.Fatal("cannot cancel folder picker")
				}
				for _, e := range []*Engine{sender, receiver} {
					ev := waitEvent(t, e, enginesession.EventTransferFailed)
					if ev.Error == nil || ev.Error.Code != enginesession.ErrRequestRejected {
						t.Fatalf("cancel result: %+v", ev)
					}
				}
				entries, _ := os.ReadDir(chosen)
				if len(entries) != 0 {
					t.Fatal("payload saved after cancel")
				}
				return
			}
			if !receiver.ReplyReceiveDirectory(directory.ID, chosen) {
				t.Fatal("valid directory rejected")
			}
			if receiver.ReplyReceiveDirectory(directory.ID, original) {
				t.Fatal("selection answered twice")
			}
			waitEvent(t, sender, enginesession.EventTransferCompleted)
			result := waitEvent(t, receiver, enginesession.EventTransferCompleted).Payload.(enginesession.CompletedPayload)
			if result.DestinationDir != chosen {
				t.Fatal("used old startup directory", result.DestinationDir)
			}
			got, err := os.ReadFile(filepath.Join(chosen, filepath.Base(source)))
			if err != nil || !bytes.Equal(got, payload) {
				t.Fatal("payload differs", err)
			}
			entries, _ := os.ReadDir(original)
			if len(entries) != 0 {
				t.Fatal("wrote to stale startup destination")
			}
		})
	}
}
