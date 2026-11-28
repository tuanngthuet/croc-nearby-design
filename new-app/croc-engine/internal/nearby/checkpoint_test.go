package nearby

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNearbyResumeValidatesCheckpointAndItsOwner(t *testing.T) {
	sender := newIdentity(t)
	receiver := newIdentity(t)
	sourcePath := filepath.Join(t.TempDir(), "payload.bin")
	payload := bytes.Repeat([]byte("resume Nearby test\n"), ChunkSize/3)
	if err := os.WriteFile(sourcePath, payload, 0o600); err != nil {
		t.Fatal(err)
	}
	source, err := Prepare(t.Context(), []string{sourcePath})
	if err != nil {
		t.Fatal(err)
	}

	for _, name := range []string{"resume", "corrupt partial", "locally consistent wrong prefix", "different device"} {
		t.Run(name, func(t *testing.T) {
			dest := t.TempDir()
			cutoff := int64(2 * ChunkSize)
			ctx, cancel := context.WithCancel(t.Context())
			sendErr, recvErr := transfer(t, ctx, sender, receiver, source, dest, nil, func(done, _, _ int64) {
				if done == cutoff {
					cancel()
				}
			})
			cancel()
			if sendErr == nil || recvErr == nil {
				t.Fatalf("interrupted transfer unexpectedly succeeded: %v, %v", sendErr, recvErr)
			}
			if _, err := os.Stat(filepath.Join(dest, filepath.Base(sourcePath))); !os.IsNotExist(err) {
				t.Fatalf("incomplete transfer was published: %v", err)
			}
			parts, err := filepath.Glob(filepath.Join(dest, checkpointHome, "*", "*.part"))
			if err != nil || len(parts) != 1 {
				t.Fatalf("expected one partial file: %v, %v", parts, err)
			}
			part, err := os.Stat(parts[0])
			if err != nil || part.Size() != cutoff {
				t.Fatalf("wrong partial file size: %v, %v", part, err)
			}
			retrySender := sender
			wantFirstProgress := cutoff
			switch name {
			case "corrupt partial", "locally consistent wrong prefix":
				handle, err := os.OpenFile(parts[0], os.O_WRONLY, 0)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := handle.WriteAt([]byte{0}, 0); err != nil {
					handle.Close()
					t.Fatal(err)
				}
				handle.Close()
				if name == "locally consistent wrong prefix" {
					raw, err := os.ReadFile(parts[0])
					if err != nil {
						t.Fatal(err)
					}
					digest := sha256.Sum256(raw)
					sidecar, err := json.Marshal(checkpoint{Offset: cutoff, SHA256: hex.EncodeToString(digest[:])})
					if err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(strings.TrimSuffix(parts[0], ".part")+".json", sidecar, 0o600); err != nil {
						t.Fatal(err)
					}
				}
				wantFirstProgress = ChunkSize
			case "different device":
				retrySender = newIdentity(t)
				wantFirstProgress = ChunkSize
			}

			var sendFirst, recvFirst, sendResumed, recvResumed int64
			sendErr, recvErr = transfer(t, t.Context(), retrySender, receiver, source, dest,
				func(done, _, resumed int64) {
					if sendFirst == 0 {
						sendFirst, sendResumed = done, resumed
					}
				}, func(done, _, resumed int64) {
					if recvFirst == 0 {
						recvFirst, recvResumed = done, resumed
					}
				})
			if sendErr != nil || recvErr != nil {
				t.Fatalf("retry failed: %v, %v", sendErr, recvErr)
			}
			if sendFirst != wantFirstProgress || recvFirst != wantFirstProgress {
				t.Fatalf("first progress sender=%d receiver=%d want=%d", sendFirst, recvFirst, wantFirstProgress)
			}
			var wantResumed int64
			if name == "resume" {
				wantResumed = cutoff
			}
			if sendResumed != wantResumed || recvResumed != wantResumed {
				t.Fatalf("resumed bytes sender=%d receiver=%d want=%d", sendResumed, recvResumed, wantResumed)
			}
			received, err := os.ReadFile(filepath.Join(dest, filepath.Base(sourcePath)))
			if err != nil || sha256.Sum256(received) != sha256.Sum256(payload) {
				t.Fatalf("received content differs: %v", err)
			}
			if name != "different device" {
				if _, err := os.Stat(parts[0]); !os.IsNotExist(err) {
					t.Fatalf("completed set was not removed: %v", err)
				}
			}
		})
	}
}

func newIdentity(t *testing.T) Identity {
	t.Helper()
	id, err := GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func transfer(t *testing.T, ctx context.Context, sender, receiver Identity, source Source, destination string, sendProgress, receiveProgress Progress) (error, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	from, err := (&net.Dialer{}).DialContext(ctx, "tcp4", listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	to, err := listener.Accept()
	if err != nil {
		from.Close()
		t.Fatal(err)
	}
	sendDone := make(chan error, 1)
	go func() {
		defer from.Close()
		session, err := Open(ctx, from, Options{Identity: sender, Client: true, PinnedFingerprint: receiver.Fingerprint})
		if err == nil {
			err = session.SendTransfer(ctx, source, sendProgress)
		}
		sendDone <- err
	}()
	session, err := Open(ctx, to, Options{Identity: receiver, PinnedFingerprint: sender.Fingerprint})
	if err == nil {
		_, err = session.ReceiveTransfer(ctx, destination, func(context.Context, Offer) (bool, error) {
			return true, nil
		}, receiveProgress)
	}
	to.Close()
	return <-sendDone, err
}
