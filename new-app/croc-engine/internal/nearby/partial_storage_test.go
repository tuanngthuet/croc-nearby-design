package nearby

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/schollz/croc/v11/src/receivefs"
)

func TestManagePartialsRespectsReceiverLockAndPreservesReceivedFiles(t *testing.T) {
	sourcePath := filepath.Join(t.TempDir(), "payload.bin")
	if err := os.WriteFile(sourcePath, bytes.Repeat([]byte{3}, 3*ChunkSize), 0o600); err != nil {
		t.Fatal(err)
	}
	source, err := Prepare(t.Context(), []string{sourcePath})
	if err != nil {
		t.Fatal(err)
	}
	destination := t.TempDir()
	public := filepath.Join(destination, "already-received.txt")
	if err := os.WriteFile(public, []byte("keep this file"), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	left, right := transfer(t, ctx, newIdentity(t), newIdentity(t), source, destination, nil, func(done, _, _ int64) {
		if done == 2*ChunkSize {
			cancel()
		}
	})
	if left == nil || right == nil {
		t.Fatal("fixture transfer did not stop at a checkpoint")
	}
	usage, err := ManagePartials(t.Context(), destination, false)
	if err != nil || usage.Sets != 1 || usage.Files != 1 || usage.Bytes <= 2*ChunkSize {
		t.Fatalf("unexpected partial storage: %+v, %v", usage, err)
	}
	root, err := receivefs.OpenRoot(destination)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	lock, err := root.OpenFile(checkpointHome+"/.lock", os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := lockCheckpoint(lock); err != nil {
		t.Fatal(err)
	}
	for _, clear := range []bool{false, true} {
		if _, err := ManagePartials(t.Context(), destination, clear); err == nil {
			t.Fatal("partial storage operation bypassed the receiver lock")
		}
	}
	lock.Close()
	removed, err := ManagePartials(t.Context(), destination, true)
	if err != nil || removed != usage {
		t.Fatalf("unexpected cleared storage: %+v, %v", removed, err)
	}
	for _, clear := range []bool{false, true} {
		remaining, err := ManagePartials(t.Context(), destination, clear)
		if err != nil || remaining != (PartialUsage{}) {
			t.Fatalf("cleanup was not idempotent: %+v, %v", remaining, err)
		}
	}
	data, err := os.ReadFile(public)
	if err != nil || string(data) != "keep this file" {
		t.Fatalf("cleanup changed a received file: %v", err)
	}
	if _, err := os.Stat(filepath.Join(destination, checkpointHome, ".lock")); err != nil {
		t.Fatalf("cleanup removed the destination lock: %v", err)
	}
}
