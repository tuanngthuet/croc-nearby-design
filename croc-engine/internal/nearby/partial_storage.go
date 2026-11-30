package nearby

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path"
	"runtime"
	"strings"

	"github.com/schollz/croc/v11/src/receivefs"
)

type PartialUsage struct {
	Sets  int   `json:"sets"`
	Files int   `json:"files"`
	Bytes int64 `json:"bytes"`
}

func checkpointSetName(name string) bool {
	if len(name) != 2*sha256.Size {
		return false
	}
	_, err := hex.DecodeString(name)
	return err == nil
}

// ManagePartials holds the same destination lock as ReceivePayload. Clear
// removes recognized checkpoint sets and preserves the lock and public files.
func ManagePartials(ctx context.Context, directory string, clear bool) (PartialUsage, error) {
	var usage PartialUsage
	if err := ctx.Err(); err != nil {
		return usage, err
	}
	root, err := receivefs.OpenRoot(directory)
	if errors.Is(err, fs.ErrNotExist) {
		return usage, nil
	}
	if err != nil {
		return usage, err
	}
	defer root.Close()
	info, err := root.Lstat(checkpointHome)
	if errors.Is(err, fs.ErrNotExist) {
		return usage, nil
	}
	if err != nil {
		return usage, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || (runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0) {
		return usage, errors.New("Nearby checkpoint directory must be private")
	}
	lock, err := root.OpenFile(path.Join(checkpointHome, ".lock"), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return usage, err
	}
	defer lock.Close()
	if err := lockCheckpoint(lock); err != nil {
		return usage, fmt.Errorf("Nearby checkpoint directory is in use: %w", err)
	}
	folder, err := root.Open(checkpointHome)
	if err != nil {
		return usage, err
	}
	children, err := folder.ReadDir(-1)
	folder.Close()
	if err != nil {
		return usage, err
	}
	var stages []string
	for _, child := range children {
		if err := ctx.Err(); err != nil {
			return usage, err
		}
		if !child.IsDir() || !checkpointSetName(child.Name()) {
			continue
		}
		stage := path.Join(checkpointHome, child.Name())
		opened, err := root.Open(stage)
		if err != nil {
			return usage, err
		}
		files, err := opened.ReadDir(-1)
		opened.Close()
		if err != nil {
			return usage, err
		}
		for _, file := range files {
			if err := ctx.Err(); err != nil {
				return usage, err
			}
			info, err := root.Lstat(path.Join(stage, file.Name()))
			if err != nil {
				return usage, err
			}
			if !info.Mode().IsRegular() {
				continue
			}
			if info.Size() > math.MaxInt64-usage.Bytes {
				return usage, errors.New("Nearby partial storage size overflow")
			}
			usage.Bytes += info.Size()
			if strings.HasSuffix(file.Name(), ".part") {
				usage.Files++
			}
		}
		usage.Sets++
		stages = append(stages, stage)
	}
	if clear {
		for _, stage := range stages {
			if err := ctx.Err(); err != nil {
				return usage, err
			}
			if err := root.RemoveAll(stage); err != nil {
				return usage, err
			}
		}
		folder, err := root.Open(checkpointHome)
		if err != nil {
			return usage, err
		}
		defer folder.Close()
		if err := syncCheckpointDir(folder); err != nil {
			return usage, err
		}
	}
	return usage, nil
}
