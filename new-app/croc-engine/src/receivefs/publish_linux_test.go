package receivefs

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestRenameNewDoesNotOverwriteAndStaysWithinRoot(t *testing.T) {
	dir := t.TempDir()
	root, err := OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	root.MkdirAll("nested", 0700)
	os.WriteFile(filepath.Join(dir, "stage"), []byte("new"), 0600)
	os.WriteFile(filepath.Join(dir, "nested", "existing"), []byte("keep"), 0600)
	if err := root.renameNew("stage", "nested/existing"); !errors.Is(err, os.ErrExist) {
		t.Fatalf("collision: %v", err)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "nested", "existing")); string(data) != "keep" {
		t.Fatal("overwritten")
	}
	if err := root.renameNew("stage", "nested/new"); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "nested", "new")); string(data) != "new" {
		t.Fatal("wrong payload")
	}
	outside := t.TempDir()
	os.Symlink(outside, filepath.Join(dir, "escape"))
	os.WriteFile(filepath.Join(dir, "stage"), []byte("new"), 0600)
	if root.renameNew("stage", "escape/new") == nil {
		t.Fatal("escaped receive root")
	}
}
