package engine

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/schollz/croc/v11/internal/enginesession"
	"github.com/schollz/croc/v11/src/tcp"
)

func TestCodeTransferIntoSelectedDirectory(t *testing.T) {
	workingDirectory := t.TempDir()
	t.Chdir(workingDirectory)
	source := t.TempDir()
	if err := os.Mkdir(filepath.Join(source, "empty"), 0o700); err != nil {
		t.Fatal(err)
	}
	const contents = "Nội dung kiểm thử\n"
	if err := os.WriteFile(filepath.Join(source, "tệp.txt"), []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name    string
		request SendRequest
	}{
		{name: "directory", request: SendRequest{Paths: []string{source}}},
		{name: "text", request: SendRequest{Text: contents}},
	} {
		t.Run(test.name, func(t *testing.T) {
			relay := testRelay(t)
			sender, receiver := New(), New()
			t.Cleanup(sender.Shutdown)
			t.Cleanup(receiver.Shutdown)

			test.request.Relay = relay
			if _, err := sender.SendByCode(test.request); err != nil {
				t.Fatal(err)
			}
			code := waitEvent(t, sender, enginesession.EventTransferCodeReady).Payload.(enginesession.CodeReadyPayload).CodePhrase
			destination := filepath.Join(t.TempDir(), "received")
			if _, err := receiver.ReceiveByCode(ReceiveRequest{Code: code, Directory: destination, Relay: relay}, nil); err != nil {
				t.Fatal(err)
			}
			consent := waitEvent(t, receiver, EventConsentRequested).Payload.(ConsentRequest)
			if !receiver.ReplyConsent(consent.ID, true) || receiver.ReplyConsent(consent.ID, true) {
				t.Fatal("the consent request must accept exactly one reply")
			}
			var latest int64
			result := waitEvent(t, receiver, enginesession.EventTransferCompleted, func(event Event) {
				if event.Type != enginesession.EventTransferProgress {
					return
				}
				progress := event.Payload.(enginesession.ProgressPayload)
				if progress.BytesTransferred < latest || progress.BytesTransferred > progress.BytesTotal {
					t.Fatalf("invalid progress: %+v", progress)
				}
				latest = progress.BytesTransferred
			}).Payload.(enginesession.CompletedPayload)
			waitEvent(t, sender, enginesession.EventTransferCompleted)
			if latest != int64(len(contents)) {
				t.Fatalf("received progress = %d, want %d", latest, len(contents))
			}

			if test.request.Text != "" {
				if result.TextContent != contents {
					t.Fatalf("unexpected text: %q", result.TextContent)
				}
				entries, err := os.ReadDir(destination)
				if err != nil || len(entries) != 0 {
					t.Fatalf("text left files in the destination: %v, %v", entries, err)
				}
				entries, err = os.ReadDir(workingDirectory)
				if err != nil || len(entries) != 0 {
					t.Fatalf("text left files in the working directory: %v, %v", entries, err)
				}
				return
			}
			received := filepath.Join(destination, filepath.Base(source))
			data, err := os.ReadFile(filepath.Join(received, "tệp.txt"))
			if err != nil || string(data) != contents {
				t.Fatalf("unexpected received file: %q, %v", data, err)
			}
			if info, err := os.Stat(filepath.Join(received, "empty")); err != nil || !info.IsDir() {
				t.Fatalf("empty folder was not transferred: %v", err)
			}
		})
	}
}

func testRelay(t *testing.T) RelayOptions {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	var workers sync.WaitGroup
	t.Cleanup(func() { cancel(); workers.Wait() })
	listen := func() net.Listener {
		t.Helper()
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = listener.Close() })
		return listener
	}
	control, data := listen(), listen()
	_, dataPort, _ := net.SplitHostPort(data.Addr().String())
	workers.Go(func() { _ = tcp.RunWithListener(control, "phase1-test", tcp.WithBanner(dataPort), tcp.WithCtx(ctx)) })
	workers.Go(func() { _ = tcp.RunWithListener(data, "phase1-test", tcp.WithCtx(ctx)) })
	return RelayOptions{Address: control.Addr().String(), Password: "phase1-test", RelayOnly: true}
}

func waitEvent(t *testing.T, engine *Engine, wanted enginesession.EventType, observe ...func(Event)) Event {
	t.Helper()
	return waitEventWithin(t, engine, wanted, 15*time.Second, observe...)
}

func waitEventWithin(t *testing.T, engine *Engine, wanted enginesession.EventType, timeout time.Duration, observe ...func(Event)) Event {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		for _, event := range engine.PollEvents(64) {
			for _, report := range observe {
				report(event)
			}
			if event.Type == wanted {
				return event
			}
			if event.Type == enginesession.EventTransferFailed {
				t.Fatalf("transfer failed waiting for %s: %+v", wanted, event.Error)
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", wanted)
	return Event{}
}
