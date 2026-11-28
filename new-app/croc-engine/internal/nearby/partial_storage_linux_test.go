package nearby

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPartialCleanupStaysInsideRecognizedCheckpointDirectories(t *testing.T) {
	destination := t.TempDir()
	outside := t.TempDir()
	keep := filepath.Join(outside, "keep.txt")
	if err := os.WriteFile(keep, []byte("outside"), 0o600); err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(destination, checkpointHome)
	stage := filepath.Join(home, strings.Repeat("a", 64))
	if err := os.MkdirAll(stage, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stage, "0.part"), []byte("partial"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "notes.txt"), []byte("unknown entry"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, target := range map[string]string{
		filepath.Join(stage, "outside-link"):         outside,
		filepath.Join(home, strings.Repeat("b", 64)): outside,
	} {
		if err := os.Symlink(target, name); err != nil {
			t.Fatal(err)
		}
	}
	usage, err := ManagePartials(t.Context(), destination, true)
	if err != nil || usage.Sets != 1 || usage.Files != 1 || usage.Bytes != 7 {
		t.Fatalf("cleanup counted data outside its checkpoint set: %+v, %v", usage, err)
	}
	for _, name := range []string{keep, filepath.Join(home, "notes.txt")} {
		if _, err := os.Stat(name); err != nil {
			t.Fatalf("cleanup removed an unrelated file: %v", err)
		}
	}
	alias := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(alias, checkpointHome)); err != nil {
		t.Fatal(err)
	}
	if _, err := ManagePartials(t.Context(), alias, true); err == nil {
		t.Fatal("cleanup accepted a symlink as the checkpoint directory")
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatal(err)
	}
}
