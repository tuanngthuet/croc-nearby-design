//go:build !windows

package nearby

import (
	"os"

	"golang.org/x/sys/unix"
)

func lockCheckpoint(file *os.File) error {
	return unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB)
}

func syncCheckpointDir(directory *os.File) error { return directory.Sync() }
