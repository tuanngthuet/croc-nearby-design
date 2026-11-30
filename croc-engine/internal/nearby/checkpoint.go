package nearby

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"os"
	"path"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/schollz/croc/v11/src/receivefs"
)

const checkpointHome = ".croc-nearby-parts"
const checkpointLifetime = 7 * 24 * time.Hour
const maxCheckpointSets = 32

// ReservedDestination reports whether a normalized remote path names the
// receiver's private Nearby checkpoint store.
func ReservedDestination(name string) bool {
	first, _, _ := strings.Cut(name, "/")
	return receivefs.CollisionKey(first) == receivefs.CollisionKey(checkpointHome)
}

type checkpoint struct {
	Offset int64  `json:"offset"`
	SHA256 string `json:"sha256,omitempty"`
}

func validOffset(offset, size int64) bool {
	return offset >= 0 && offset <= size && (offset == size || offset%ChunkSize == 0)
}

func openCheckpointSet(root *receivefs.Root, peer string, entries []Entry) (string, *os.File, error) {
	if err := privateDirectory(root, checkpointHome); err != nil {
		return "", nil, err
	}
	lock, err := root.OpenFile(path.Join(checkpointHome, ".lock"), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return "", nil, err
	}
	keep := false
	defer func() {
		if !keep {
			lock.Close()
		}
	}()
	if err := lockCheckpoint(lock); err != nil {
		return "", nil, fmt.Errorf("Nearby checkpoint directory is in use: %w", err)
	}
	manifest, err := json.Marshal(entries)
	if err != nil {
		return "", nil, err
	}
	hash := sha256.New()
	hash.Write([]byte("croc-nearby-checkpoint-v1\x00"))
	hash.Write([]byte(peer))
	hash.Write([]byte{0})
	hash.Write(manifest)
	key := hex.EncodeToString(hash.Sum(nil))
	if err := expireCheckpoints(root, key); err != nil {
		return "", nil, err
	}
	stage := path.Join(checkpointHome, key)
	if err := privateDirectory(root, stage); err != nil {
		return "", nil, err
	}
	keep = true
	return stage, lock, nil
}

func privateDirectory(root *receivefs.Root, name string) error {
	if err := root.MkdirAll(name, 0o700); err != nil {
		return err
	}
	info, err := root.Lstat(name)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || (runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0) {
		return errors.New("Nearby checkpoint directory must be private")
	}
	return nil
}

func expireCheckpoints(root *receivefs.Root, key string) error {
	folder, err := root.Open(checkpointHome)
	if err != nil {
		return err
	}
	children, err := folder.ReadDir(-1)
	folder.Close()
	if err != nil {
		return err
	}
	active := 0
	cutoff := time.Now().Add(-checkpointLifetime)
	for _, child := range children {
		name := child.Name()
		if !child.IsDir() || !checkpointSetName(name) {
			continue
		}
		info, err := child.Info()
		if err != nil {
			return err
		}
		if info.ModTime().Before(cutoff) {
			if err := root.RemoveAll(path.Join(checkpointHome, name)); err != nil {
				return err
			}
			continue
		}
		if name != key {
			active++
		}
	}
	if active >= maxCheckpointSets {
		return errors.New("Nearby checkpoint limit reached in this receive folder")
	}
	return nil
}

func partNames(stage string, id uint32) (string, string) {
	base := path.Join(stage, strconv.FormatUint(uint64(id), 10))
	return base + ".part", base + ".json"
}

func readCheckpoint(root *receivefs.Root, name string, size int64) (checkpoint, error) {
	f, err := root.Open(name)
	if errors.Is(err, fs.ErrNotExist) {
		return checkpoint{}, nil
	}
	if err != nil {
		return checkpoint{}, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, 1025))
	if err != nil {
		return checkpoint{}, err
	}
	var saved checkpoint
	if len(raw) > 1024 || json.Unmarshal(raw, &saved) != nil ||
		!validOffset(saved.Offset, size) || saved.Offset == 0 {
		return checkpoint{}, nil
	}
	digest, err := hex.DecodeString(saved.SHA256)
	if err != nil || len(digest) != sha256.Size {
		return checkpoint{}, nil
	}
	return saved, nil
}

func writeCheckpoint(root *receivefs.Root, stage, name string, file *os.File, offset int64, digest hash.Hash) error {
	if err := file.Sync(); err != nil {
		return err
	}
	raw, err := json.Marshal(checkpoint{Offset: offset, SHA256: hex.EncodeToString(digest.Sum(nil))})
	if err != nil {
		return err
	}
	if err := root.WriteFileAtomic(name, raw, 0o600); err != nil {
		return err
	}
	dir, err := root.Open(stage)
	if err != nil {
		return err
	}
	defer dir.Close()
	return syncCheckpointDir(dir)
}

func hashPrefix(ctx context.Context, file *os.File, offset int64, digest hash.Hash, buffer []byte) error {
	for offset > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		chunk := buffer[:min(int64(len(buffer)), offset)]
		if _, err := io.ReadFull(file, chunk); err != nil {
			return err
		}
		digest.Write(chunk)
		offset -= int64(len(chunk))
	}
	return nil
}
