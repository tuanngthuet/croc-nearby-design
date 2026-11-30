package nearby

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func crocTestSessions(t *testing.T, clientPlain bool) (*Session, *Session) {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	t.Cleanup(cancel)
	type outcome struct {
		s   *Session
		err error
	}
	result := make(chan outcome, 1)
	serverID, clientID := newIdentity(t), newIdentity(t)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			result <- outcome{err: err}
			return
		}
		s, err := Open(ctx, conn, Options{Identity: serverID, CrocDirect: true, Name: "Receiver", LocalToken: "receiver", Verify: func(_ context.Context, p Verification) (bool, error) { return p.SAS != "", nil }})
		result <- outcome{s, err}
	}()
	raw, err := net.Dial("tcp4", listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	left, err := Open(ctx, raw, Options{Identity: clientID, CrocDirect: clientPlain, Client: true, Name: "Sender", ExpectedToken: "receiver", Verify: func(_ context.Context, p Verification) (bool, error) {
		if clientPlain {
			t.Error("plain file setup asked for SAS")
		}
		return p.SAS != "", nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	right := <-result
	if right.err != nil {
		t.Fatal(right.err)
	}
	t.Cleanup(func() { left.Close(); right.s.Close() })
	return left, right.s
}

func TestCrocDirectFolderTextAndDecline(t *testing.T) {
	for _, kind := range []string{"folder", "text", "decline"} {
		t.Run(kind, func(t *testing.T) {
			left, right := crocTestSessions(t, true)
			if !left.crocDirect || !right.crocDirect || left.Peer.SAS != "" || right.Peer.SAS != "" {
				t.Fatal("file setup still uses TLS/SAS")
			}
			root := filepath.Join(t.TempDir(), "thư mục")
			if err := os.MkdirAll(filepath.Join(root, "rỗng"), 0700); err != nil {
				t.Fatal(err)
			}
			payload := bytes.Repeat([]byte("Croc encrypted payload / dữ liệu\n"), 4096)
			if err := os.WriteFile(filepath.Join(root, "tệp.bin"), payload, 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, "zero.bin"), nil, 0600); err != nil {
				t.Fatal(err)
			}
			source, err := Prepare(t.Context(), []string{root})
			if kind == "text" {
				source, err = PrepareText("Nội dung Croc nguyên bản 🐊")
			}
			if err != nil {
				t.Fatal(err)
			}
			sent := make(chan error, 1)
			go func() { sent <- left.SendTransfer(t.Context(), source, nil) }()
			dest := t.TempDir()
			received, err := right.ReceiveTransfer(t.Context(), dest, func(context.Context, Offer) (bool, error) { return kind != "decline", nil }, nil)
			senderErr := <-sent
			if kind == "decline" {
				if !errors.Is(err, ErrRejected) || !errors.Is(senderErr, ErrRejected) {
					t.Fatalf("decline: %v / %v", err, senderErr)
				}
				entries, _ := os.ReadDir(dest)
				if len(entries) != 0 {
					t.Fatal("declined transfer wrote files")
				}
				return
			}
			if err != nil || senderErr != nil {
				t.Fatalf("receive=%v send=%v", err, senderErr)
			}
			if kind == "text" {
				if received.Text != "Nội dung Croc nguyên bản 🐊" {
					t.Fatal("text changed")
				}
				return
			}
			data, err := os.ReadFile(filepath.Join(dest, "thư mục", "tệp.bin"))
			if err != nil || sha256.Sum256(data) != sha256.Sum256(payload) {
				t.Fatalf("file integrity: %v", err)
			}
			empty, err := os.Stat(filepath.Join(dest, "thư mục", "rỗng"))
			if err != nil || !empty.IsDir() {
				t.Fatal("empty folder missing")
			}
			zero, err := os.Stat(filepath.Join(dest, "thư mục", "zero.bin"))
			if err != nil || zero.Size() != 0 {
				t.Fatal("empty file missing")
			}
		})
	}
}

func TestCrocListenerKeepsTLSForStreaming(t *testing.T) {
	left, right := crocTestSessions(t, false)
	if left.crocDirect || right.crocDirect || left.Peer.SAS == "" || left.Peer.SAS != right.Peer.SAS {
		t.Fatal("TLS/SAS media compatibility lost")
	}
}
