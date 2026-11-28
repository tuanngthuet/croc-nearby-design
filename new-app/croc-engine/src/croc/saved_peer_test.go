package croc

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func savedTestIdentity(id, name string) *SavedIdentity {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	return &SavedIdentity{ID: id, Name: name, PublicKey: pub, PrivateKey: priv}
}
func TestSavedPeerInteropAndResume(t *testing.T) {
	a := savedTestIdentity("00000000-0000-4000-8000-000000000001", "Linux A")
	b := savedTestIdentity("00000000-0000-4000-8000-000000000002", "Android B")
	relay := startTestRelay(t, 2)
	run := func(left, right *SavedIdentity, resumeA, resumeB *SavedResume) (*Client, *Client, []SavedPairResult) {
		t.Helper()
		source := filepath.Join(t.TempDir(), "ảnh.bin")
		payload := bytes.Repeat([]byte("unchanged payload 😄"), 5000)
		os.WriteFile(source, payload, 0600)
		files, folders, count, err := GetFilesInfo([]string{source}, false, false, nil)
		if err != nil {
			t.Fatal(err)
		}
		out := t.TempDir()
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		defer cancel()
		records := make(chan SavedPairResult, 4)
		opts := Options{SharedSecret: "alpha-bravo-charlie", RelayAddress: relay.address, RelayPassword: "pass123", DisableLocal: true, NoPrompt: true, NoMultiplexing: false, Transport: TransportRelay, Curve: "p256", DisableClipboard: true, NoUpdateCheck: true, Quiet: false, Debug: false, Prompt: func(context.Context, Question) (bool, error) { return true, nil }}
		sa := opts
		sa.IsSender = true
		sa.SavedIdentity = left
		sa.SavedResume = resumeA
		sa.OnSavedPair = func(stage string, r SavedPairResult) error {
			if stage == "confirmed" {
				records <- r
			}
			return nil
		}
		rb := opts
		rb.Transport = TransportAuto
		rb.ReceiveDirectory = out
		rb.Prompt = func(context.Context, Question) (bool, error) { return true, nil }
		rb.SavedIdentity = right
		rb.SavedResume = resumeB
		rb.OnSavedPair = sa.OnSavedPair
		sender, err := NewCtx(ctx, sa)
		if err != nil {
			t.Fatal(err)
		}
		receiver, err := NewCtx(ctx, rb)
		if err != nil {
			t.Fatal(err)
		}
		ch := make(chan error, 2)
		go func() { ch <- sender.Send(files, folders, count) }()
		go func() { ch <- receiver.Receive() }()
		for range 2 {
			if err := <-ch; err != nil {
				t.Fatal(err)
			}
		}
		got, err := os.ReadFile(filepath.Join(out, "ảnh.bin"))
		if err != nil || !bytes.Equal(got, payload) {
			t.Fatal("payload changed", err)
		}
		close(records)
		var all []SavedPairResult
		for r := range records {
			all = append(all, r)
		}
		return sender, receiver, all
	}
	for _, identities := range [][2]*SavedIdentity{{a, nil}, {nil, b}, {nil, nil}} {
		s, r, records := run(identities[0], identities[1], nil, nil)
		if len(records) != 0 || s.SavedPairStatus() != "croc_original" || r.SavedPairStatus() != "croc_original" {
			t.Fatal("legacy peer received app extension")
		}
	}
	s, r, records := run(a, b, nil, nil)
	if len(records) != 2 || s.SavedPairStatus() != "app_paired" || r.SavedPairStatus() != "app_paired" || !bytes.Equal(records[0].Key, records[1].Key) {
		t.Fatalf("pairing not confirmed: %s %s (%d)", s.SavedPairStatus(), r.SavedPairStatus(), len(records))
	}
	key := records[0].Key
	hash := sha256.Sum256([]byte("unique resumed room"))
	ar := &SavedResume{Key: key, PairID: savedID(key, "pair"), OwnerID: a.ID, PeerID: b.ID, PeerPublicKey: b.PublicKey, Room: hex.EncodeToString(hash[:]), RequestID: "00000000-0000-4000-8000-000000000003"}
	br := *ar
	br.PeerID = a.ID
	br.PeerPublicKey = a.PublicKey
	// Reverse the original file direction. No peer PAKE object is constructed.
	s, r, _ = run(b, a, &br, ar)
	if s.Pake != nil || r.Pake != nil || !bytes.Equal(s.Key, key) || !bytes.Equal(r.Key, key) {
		t.Fatal("saved transfer reran PAKE or changed the file key")
	}
	oldA, oldB := a.ID, b.ID
	a.ID = "00000000-0000-5000-8000-000000000011"
	a.Aliases = []string{oldA}
	b.ID = "00000000-0000-5000-8000-000000000012"
	b.Aliases = []string{oldB}
	migratedRoom := sha256.Sum256([]byte("migrated identity session"))
	ar.PeerID = b.ID
	ar.PeerAliases = b.Aliases
	ar.Room = hex.EncodeToString(migratedRoom[:])
	ar.RequestID = "00000000-0000-4000-8000-000000000004"
	br.PeerID = a.ID
	br.PeerAliases = a.Aliases
	br.Room = ar.Room
	br.RequestID = ar.RequestID
	s, r, _ = run(b, a, &br, ar)
	if s.Pake != nil || r.Pake != nil || !bytes.Equal(s.Key, key) || !bytes.Equal(r.Key, key) {
		t.Fatal("OS UUID migration changed established key or nonce direction")
	}

}

// Local credential failures must not discard or deadlock a verified file.
func TestSavedMetadataFailureKeepsFile(t *testing.T) {
	for _, failSender := range []bool{false, true} {
		name := "receiver-store-failure"
		if failSender {
			name = "sender-store-failure"
		}
		t.Run(name, func(t *testing.T) {
			relay := startTestRelay(t, 1)
			source := filepath.Join(t.TempDir(), "keep.bin")
			payload := []byte("verified file remains intact")
			if err := os.WriteFile(source, payload, 0600); err != nil {
				t.Fatal(err)
			}
			files, folders, n, err := GetFilesInfo([]string{source}, false, false, nil)
			if err != nil {
				t.Fatal(err)
			}
			out := t.TempDir()
			ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
			defer cancel()
			opts := Options{SharedSecret: "alpha-bravo-charlie", RelayAddress: relay.address, RelayPassword: "pass123", DisableLocal: true, NoPrompt: true, Curve: "p256", DisableClipboard: true, NoUpdateCheck: true, Prompt: func(context.Context, Question) (bool, error) { return true, nil }}
			sa := opts
			sa.IsSender = true
			sa.Transport = TransportRelay
			sa.SavedIdentity = savedTestIdentity("00000000-0000-4000-8000-000000000001", "A")
			rb := opts
			rb.ReceiveDirectory = out
			rb.SavedIdentity = savedTestIdentity("00000000-0000-4000-8000-000000000002", "B")
			fail := func(string, SavedPairResult) error { return os.ErrPermission }
			if failSender {
				sa.OnSavedPair = fail
			} else {
				rb.OnSavedPair = fail
			}
			sender, err := NewCtx(ctx, sa)
			if err != nil {
				t.Fatal(err)
			}
			receiver, err := NewCtx(ctx, rb)
			if err != nil {
				t.Fatal(err)
			}
			results := make(chan error, 2)
			go func() { results <- sender.Send(files, folders, n) }()
			go func() { results <- receiver.Receive() }()
			for range 2 {
				if err := <-results; err != nil {
					t.Fatal(err)
				}
			}
			got, err := os.ReadFile(filepath.Join(out, "keep.bin"))
			if err != nil || !bytes.Equal(got, payload) {
				t.Fatal("metadata failure damaged file", err)
			}
			if sender.SavedPairStatus() != "pairing_incomplete" || receiver.SavedPairStatus() != "pairing_incomplete" {
				t.Fatal("failed pairing was marked confirmed")
			}
		})
	}
}

func TestSavedPairOnlyExchangesNoFiles(t *testing.T) {
	relay := startTestRelay(t, 1)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	a := savedTestIdentity("00000000-0000-4000-8000-000000000011", "A")
	b := savedTestIdentity("00000000-0000-4000-8000-000000000012", "B")
	opts := Options{SharedSecret: "alpha-bravo-charlie", RelayAddress: relay.address, RelayPassword: "pass123", DisableLocal: true, NoPrompt: true, Curve: "p256", DisableClipboard: true, NoUpdateCheck: true, SavedPairOnly: true, Prompt: func(context.Context, Question) (bool, error) { return true, nil }}
	sa := opts
	sa.IsSender = true
	sa.Transport = TransportRelay
	sa.SavedIdentity = a
	rb := opts
	rb.ReceiveDirectory = t.TempDir()
	rb.SavedIdentity = b
	sender, err := NewCtx(ctx, sa)
	if err != nil {
		t.Fatal(err)
	}
	receiver, err := NewCtx(ctx, rb)
	if err != nil {
		t.Fatal(err)
	}
	results := make(chan error, 2)
	go func() { results <- sender.Send(nil, nil, 0) }()
	go func() { results <- receiver.Receive() }()
	for range 2 {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	if sender.SavedPairStatus() != "app_paired" || receiver.SavedPairStatus() != "app_paired" {
		t.Fatal("metadata pairing not confirmed")
	}
	entries, err := os.ReadDir(rb.ReceiveDirectory)
	if err != nil || len(entries) != 0 {
		t.Fatal("pair-only created an attachment", err)
	}
	if !bytes.Equal(sender.Key, receiver.Key) {
		t.Fatal("PAKE keys differ")
	}
}
