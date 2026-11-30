package nearby

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestPrepareReportsSkippedLinksWithBoundedDetails(t *testing.T) {
	source := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside.txt")
	if err := os.WriteFile(outside, []byte("outside fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	for index := range 40 {
		if err := os.Symlink(outside, filepath.Join(source, fmt.Sprintf("link-%02d", index))); err != nil {
			t.Fatal(err)
		}
	}
	prepared, err := Prepare(t.Context(), []string{source})
	if err != nil {
		t.Fatal(err)
	}
	if prepared.SkippedCount != 40 || len(prepared.SkippedPaths) != 32 {
		t.Fatalf("unexpected bounded skipped-link report: count=%d, details=%d", prepared.SkippedCount, len(prepared.SkippedPaths))
	}
	if prepared.Offer.Files != 0 || prepared.Offer.Bytes != 0 || prepared.Offer.Folders != 1 {
		t.Fatalf("symlink target entered the transfer manifest: %+v", prepared.Offer)
	}
	for _, name := range prepared.SkippedPaths {
		info, err := os.Lstat(name)
		if err != nil || info.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("reported source was not a skipped link: %v", err)
		}
	}
	if _, err := Prepare(t.Context(), []string{prepared.SkippedPaths[0]}); err == nil {
		t.Fatal("directly selected symlink was accepted")
	}
}
