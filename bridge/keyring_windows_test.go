//go:build windows

package main

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"testing"

	"github.com/denisbrodbeck/machineid"
	"github.com/schollz/croc/v11/src/engine"
	"github.com/schollz/croc/v11/src/savedpeer"
)

func TestWindowsDPAPIKeyringRoundTrip(t *testing.T) {
	dir := t.TempDir()
	k := platformKeyring(dir)
	if k == nil {
		t.Fatal("expected Windows DPAPI keyring")
	}
	ctx := context.Background()
	if _, err := k.Load(ctx); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("expected fs.ErrNotExist before save, got %v", err)
	}
	secret := []byte("0123456789abcdef0123456789abcdef")
	if err := k.Save(ctx, secret); err != nil {
		t.Fatalf("Save failed: %v", err)
	}
	got, err := k.Load(ctx)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if !bytes.Equal(got, secret) {
		t.Fatalf("Load mismatch: got %x want %x", got, secret)
	}

	// A different directory uses different entropy and must not decrypt the first blob.
	other := platformKeyring(t.TempDir()).(windowsDPAPIKeyring)
	other.path = filepath.Join(dir, "keyring.dpapi")
	if _, err := other.Load(ctx); err == nil {
		t.Fatal("expected entropy mismatch to fail decryption")
	}
}

func TestWindowsNearbyAndSavedStoresWithDPAPI(t *testing.T) {
	nearbyDir := filepath.Join(t.TempDir(), "nearby")
	e, err := engine.OpenWithNearbyStore(nearbyDir, platformKeyring(nearbyDir))
	if err != nil {
		t.Fatalf("OpenWithNearbyStore failed on Windows: %v", err)
	}
	e.Shutdown()

	id, err := machineid.ID()
	if err != nil || id == "" {
		t.Fatalf("machineid.ID failed on Windows: id=%q err=%v", id, err)
	}
	savedDir := filepath.Join(t.TempDir(), "saved-devices")
	binding := savedpeer.Binding(id + "/test-user")
	s1, err := savedpeer.Open(savedDir, "WinTest", binding, platformKeyring(savedDir))
	if err != nil {
		t.Fatalf("savedpeer.Open first open failed: %v", err)
	}
	uuid1 := s1.Identity().ID

	s2, err := savedpeer.Open(savedDir, "WinTest", binding, platformKeyring(savedDir))
	if err != nil {
		t.Fatalf("savedpeer.Open reopen failed: %v", err)
	}
	if s2.Identity().ID != uuid1 {
		t.Fatalf("expected stable UUID across reopen: got %s want %s", s2.Identity().ID, uuid1)
	}
}
