package receivefs

import (
	"errors"
	"golang.org/x/sys/unix"
	"os"
	"path/filepath"
)

// Android app storage can forbid hard links through SELinux or FUSE. Use
// renameat2 with pinned parent descriptors to retain atomic no-replace and
// root containment; never fall back to check-then-rename.
func (r *Root) publishNew(oldName, newName string) error {
	err := r.root.Link(oldName, newName)
	if err == nil {
		return r.root.Remove(oldName)
	}
	if !errors.Is(err, unix.EPERM) && !errors.Is(err, unix.EACCES) && !errors.Is(err, unix.EOPNOTSUPP) {
		return err
	}
	return r.renameNew(oldName, newName)
}

func (r *Root) renameNew(oldName, newName string) error {
	from, err := r.root.Open(filepath.Dir(oldName))
	if err != nil {
		return err
	}
	defer from.Close()
	to, err := r.root.Open(filepath.Dir(newName))
	if err != nil {
		return err
	}
	defer to.Close()
	if err := unix.Renameat2(int(from.Fd()), filepath.Base(oldName), int(to.Fd()), filepath.Base(newName), unix.RENAME_NOREPLACE); err != nil {
		return &os.LinkError{Op: "rename_noreplace", Old: oldName, New: newName, Err: err}
	}
	return nil
}
