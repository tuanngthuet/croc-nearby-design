package nearby

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

const (
	DefaultChunkSize = 256 * 1024 // 256 KiB logical chunk per Section 8.2
	FrameManifest    = 1
	FrameChunk       = 2
	FrameChunkAck    = 3
	FrameDone        = 4
)

// FileManifestItem describes one file in a Nearby transfer manifest.
type FileManifestItem struct {
	FileID       int    `json:"file_id"`
	RelativePath string `json:"relative_path"`
	Size         int64  `json:"size"`
	SHA256       string `json:"sha256"`
	ModTimeUnix  int64  `json:"mod_time_unix"`
}

// TransferManifest contains all files offered in a Nearby session.
type TransferManifest struct {
	TransferID string             `json:"transfer_id"`
	TotalBytes int64              `json:"total_bytes"`
	Files      []FileManifestItem `json:"files"`
}

// ChunkHeader precedes raw chunk bytes on the data stream.
type ChunkHeader struct {
	FileID      int    `json:"file_id"`
	Offset      int64  `json:"offset"`
	Length      int    `json:"length"`
	ChunkSHA256 string `json:"chunk_sha256"`
}

// ChunkAck confirms data has been flushed to disk up to VerifiedOffset.
type ChunkAck struct {
	FileID         int   `json:"file_id"`
	VerifiedOffset int64 `json:"verified_offset"`
}

// CheckpointSidecar persists resume state alongside a .part file.
type CheckpointSidecar struct {
	TransferID     string `json:"transfer_id"`
	FileID         int    `json:"file_id"`
	ExpectedSize   int64  `json:"expected_size"`
	ExpectedSHA256 string `json:"expected_sha256"`
	VerifiedOffset int64  `json:"verified_offset"`
}

// SanitizeRelativePath validates and normalizes a relative path per Section 8.3:
// rejects absolute paths, "..", NUL bytes, and sanitizes Windows-invalid characters.
func SanitizeRelativePath(rel string) (string, error) {
	if rel == "" || strings.ContainsRune(rel, 0) {
		return "", errors.New("invalid empty or NUL path")
	}
	norm := strings.ReplaceAll(rel, "\\", "/")
	if strings.HasPrefix(norm, "/") || (len(norm) >= 2 && norm[1] == ':') {
		return "", errors.New("absolute paths are not allowed")
	}
	parts := strings.Split(norm, "/")
	cleanParts := make([]string, 0, len(parts))
	for _, seg := range parts {
		if seg == "" || seg == "." {
			continue
		}
		if seg == ".." {
			return "", errors.New("path traversal '..' is not allowed")
		}
		cleanParts = append(cleanParts, sanitizeSegmentWindows(seg))
	}
	if len(cleanParts) == 0 {
		return "", errors.New("path resolves to empty")
	}
	cleaned := path.Join(cleanParts...)
	if cleaned == "." || cleaned == "/" || strings.HasPrefix(cleaned, "../") {
		return "", errors.New("unsafe relative path")
	}
	return cleaned, nil
}

func sanitizeSegmentWindows(seg string) string {
	const invalidChars = `<>:"|?*`
	var b strings.Builder
	b.Grow(len(seg))
	for _, r := range seg {
		if r < 32 || strings.ContainsRune(invalidChars, r) {
			b.WriteByte('_')
		} else {
			b.WriteRune(r)
		}
	}
	res := strings.TrimRight(b.String(), ". ")
	if res == "" {
		return "_"
	}
	return res
}

// BuildManifest scans source paths (skipping symlinks per Section 8.3) and computes streaming SHA-256 hashes.
func BuildManifest(transferID string, paths []string) (*TransferManifest, map[int]string, []string, error) {
	manifest := &TransferManifest{TransferID: transferID}
	localMap := make(map[int]string)
	var skippedSymlinks []string
	nextID := 1

	for _, rootPath := range paths {
		info, err := os.Lstat(rootPath)
		if err != nil {
			return nil, nil, nil, err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			skippedSymlinks = append(skippedSymlinks, rootPath)
			continue
		}
		if !info.IsDir() {
			hashHex, err := hashFileStream(rootPath)
			if err != nil {
				return nil, nil, nil, err
			}
			rel, err := SanitizeRelativePath(filepath.Base(rootPath))
			if err != nil {
				return nil, nil, nil, err
			}
			item := FileManifestItem{
				FileID:       nextID,
				RelativePath: rel,
				Size:         info.Size(),
				SHA256:       hashHex,
				ModTimeUnix:  info.ModTime().UnixNano(),
			}
			manifest.Files = append(manifest.Files, item)
			manifest.TotalBytes += info.Size()
			localMap[nextID] = rootPath
			nextID++
			continue
		}

		parentDir := filepath.Dir(rootPath)
		err = filepath.Walk(rootPath, func(cur string, fi os.FileInfo, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if fi.Mode()&os.ModeSymlink != 0 {
				skippedSymlinks = append(skippedSymlinks, cur)
				if fi.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if fi.IsDir() {
				return nil
			}
			relRaw, err := filepath.Rel(parentDir, cur)
			if err != nil {
				return err
			}
			rel, err := SanitizeRelativePath(relRaw)
			if err != nil {
				return err
			}
			hashHex, err := hashFileStream(cur)
			if err != nil {
				return err
			}
			item := FileManifestItem{
				FileID:       nextID,
				RelativePath: rel,
				Size:         fi.Size(),
				SHA256:       hashHex,
				ModTimeUnix:  fi.ModTime().UnixNano(),
			}
			manifest.Files = append(manifest.Files, item)
			manifest.TotalBytes += fi.Size()
			localMap[nextID] = cur
			nextID++
			return nil
		})
		if err != nil {
			return nil, nil, nil, err
		}
	}

	if len(manifest.Files) == 0 {
		return nil, nil, skippedSymlinks, errors.New("no regular files to send")
	}
	return manifest, localMap, skippedSymlinks, nil
}

// SendStream transmits the manifest and all file chunks over rw, verifying ACKs and source stability.
func SendStream(
	rw io.ReadWriter,
	manifest *TransferManifest,
	localPaths map[int]string,
	onProgress func(fileIdx int, fileName string, verifiedBytes int64, totalBytes int64),
) error {
	if err := writePacket(rw, FrameManifest, manifest, nil); err != nil {
		return err
	}

	var totalVerified int64
	buf := make([]byte, DefaultChunkSize)

	for idx, item := range manifest.Files {
		srcPath := localPaths[item.FileID]
		fi, err := os.Stat(srcPath)
		if err != nil {
			return err
		}
		if fi.Size() != item.Size || fi.ModTime().UnixNano() != item.ModTimeUnix {
			return fmt.Errorf("source_changed: %s modified during transfer", item.RelativePath)
		}

		f, err := os.Open(srcPath)
		if err != nil {
			return err
		}

		var offset int64
		for offset < item.Size {
			n, readErr := f.Read(buf)
			if n > 0 {
				chunk := buf[:n]
				sum := sha256.Sum256(chunk)
				hdr := ChunkHeader{
					FileID:      item.FileID,
					Offset:      offset,
					Length:      n,
					ChunkSHA256: hex.EncodeToString(sum[:]),
				}
				if err := writePacket(rw, FrameChunk, hdr, chunk); err != nil {
					f.Close()
					return err
				}
				frameType, metaBytes, _, err := readPacket(rw)
				if err != nil {
					f.Close()
					return err
				}
				if frameType != FrameChunkAck {
					f.Close()
					return fmt.Errorf("unexpected frame type %d waiting for chunk ACK", frameType)
				}
				var ack ChunkAck
				if err := json.Unmarshal(metaBytes, &ack); err != nil {
					f.Close()
					return err
				}
				offset = ack.VerifiedOffset
				totalVerified += int64(n)
				if onProgress != nil {
					onProgress(idx+1, item.RelativePath, totalVerified, manifest.TotalBytes)
				}
			}
			if readErr == io.EOF {
				break
			}
			if readErr != nil {
				f.Close()
				return readErr
			}
		}
		f.Close()

		// Re-check source file metadata after reading all chunks per Section 8.2.
		fiAfter, err := os.Stat(srcPath)
		if err != nil || fiAfter.Size() != item.Size || fiAfter.ModTime().UnixNano() != item.ModTimeUnix {
			return fmt.Errorf("source_changed: %s modified while sending", item.RelativePath)
		}
	}

	return writePacket(rw, FrameDone, map[string]bool{"ok": true}, nil)
}

// ReceiveStream receives a Nearby transfer into destRoot using .part + sidecar checkpoint and atomic rename.
func ReceiveStream(
	rw io.ReadWriter,
	destRoot string,
	overwrite bool,
	onProgress func(fileIdx int, fileName string, verifiedBytes int64, totalBytes int64),
) ([]string, int64, error) {
	frameType, metaBytes, _, err := readPacket(rw)
	if err != nil {
		return nil, 0, err
	}
	if frameType != FrameManifest {
		return nil, 0, fmt.Errorf("expected manifest frame, got %d", frameType)
	}

	var manifest TransferManifest
	if err := json.Unmarshal(metaBytes, &manifest); err != nil {
		return nil, 0, err
	}

	fileByID := make(map[int]FileManifestItem, len(manifest.Files))
	fileIndexByID := make(map[int]int, len(manifest.Files))
	for i, item := range manifest.Files {
		cleanRel, err := SanitizeRelativePath(item.RelativePath)
		if err != nil {
			return nil, 0, fmt.Errorf("path_invalid: %w", err)
		}
		item.RelativePath = cleanRel
		fileByID[item.FileID] = item
		fileIndexByID[item.FileID] = i + 1
	}

	var totalVerified int64
	for {
		fType, hdrBytes, payload, err := readPacket(rw)
		if err != nil {
			return nil, totalVerified, err
		}
		if fType == FrameDone {
			break
		}
		if fType != FrameChunk {
			return nil, totalVerified, fmt.Errorf("unexpected frame %d", fType)
		}

		var hdr ChunkHeader
		if err := json.Unmarshal(hdrBytes, &hdr); err != nil {
			return nil, totalVerified, err
		}
		item, ok := fileByID[hdr.FileID]
		if !ok {
			return nil, totalVerified, fmt.Errorf("unknown file_id %d", hdr.FileID)
		}

		sum := sha256.Sum256(payload)
		if hex.EncodeToString(sum[:]) != hdr.ChunkSHA256 {
			return nil, totalVerified, errors.New("checksum_mismatch: chunk sha256 mismatch")
		}

		partPath, err := safeJoinDestination(destRoot, item.RelativePath+".part")
		if err != nil {
			return nil, totalVerified, err
		}
		if err := os.MkdirAll(filepath.Dir(partPath), 0o755); err != nil {
			return nil, totalVerified, err
		}

		f, err := os.OpenFile(partPath, os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			return nil, totalVerified, err
		}
		if _, err := f.Seek(hdr.Offset, io.SeekStart); err != nil {
			f.Close()
			return nil, totalVerified, err
		}
		if _, err := f.Write(payload); err != nil {
			f.Close()
			return nil, totalVerified, err
		}
		_ = f.Sync()
		f.Close()

		newOffset := hdr.Offset + int64(len(payload))
		_ = writeCheckpoint(partPath+".ckpt.json", CheckpointSidecar{
			TransferID:     manifest.TransferID,
			FileID:         item.FileID,
			ExpectedSize:   item.Size,
			ExpectedSHA256: item.SHA256,
			VerifiedOffset: newOffset,
		})

		ack := ChunkAck{FileID: item.FileID, VerifiedOffset: newOffset}
		if err := writePacket(rw, FrameChunkAck, ack, nil); err != nil {
			return nil, totalVerified, err
		}

		totalVerified += int64(len(payload))
		if onProgress != nil {
			onProgress(fileIndexByID[item.FileID], item.RelativePath, totalVerified, manifest.TotalBytes)
		}
	}

	// Verify final SHA-256 of every .part file before atomic rename.
	var finalizedFiles []string
	for _, item := range manifest.Files {
		cleanRel, _ := SanitizeRelativePath(item.RelativePath)
		partPath, err := safeJoinDestination(destRoot, cleanRel+".part")
		if err != nil {
			return nil, totalVerified, err
		}
		gotHash, err := hashFileStream(partPath)
		if err != nil {
			return nil, totalVerified, err
		}
		if gotHash != item.SHA256 {
			return nil, totalVerified, fmt.Errorf("checksum_mismatch: file %s sha256 mismatch", cleanRel)
		}

		finalPath, err := safeJoinDestination(destRoot, cleanRel)
		if err != nil {
			return nil, totalVerified, err
		}
		if !overwrite {
			finalPath = resolveNonCollidingPath(finalPath)
		}
		if err := os.Rename(partPath, finalPath); err != nil {
			return nil, totalVerified, err
		}
		_ = os.Remove(partPath + ".ckpt.json")
		finalizedFiles = append(finalizedFiles, finalPath)
	}

	return finalizedFiles, totalVerified, nil
}

func safeJoinDestination(destRoot, cleanRel string) (string, error) {
	absRoot, err := filepath.Abs(destRoot)
	if err != nil {
		return "", err
	}
	target := filepath.Join(absRoot, filepath.FromSlash(cleanRel))
	absTarget, err := filepath.Abs(target)
	if err != nil {
		return "", err
	}
	relCheck, err := filepath.Rel(absRoot, absTarget)
	if err != nil || strings.HasPrefix(relCheck, "..") {
		return "", errors.New("path_invalid: target escapes destination root")
	}
	return absTarget, nil
}

func resolveNonCollidingPath(target string) string {
	if _, err := os.Stat(target); os.IsNotExist(err) {
		return target
	}
	ext := filepath.Ext(target)
	base := strings.TrimSuffix(target, ext)
	for i := 1; i < 10000; i++ {
		candidate := fmt.Sprintf("%s (%d)%s", base, i, ext)
		if _, err := os.Stat(candidate); os.IsNotExist(err) {
			return candidate
		}
	}
	return target
}

func hashFileStream(filePath string) (string, error) {
	f, err := os.Open(filePath)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func writeCheckpoint(ckptPath string, ckpt CheckpointSidecar) error {
	b, err := json.Marshal(ckpt)
	if err != nil {
		return err
	}
	return os.WriteFile(ckptPath, b, 0o644)
}

func writePacket(w io.Writer, frameType byte, meta any, body []byte) error {
	metaBytes, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	var hdr [9]byte
	hdr[0] = frameType
	binary.BigEndian.PutUint32(hdr[1:5], uint32(len(metaBytes)))
	binary.BigEndian.PutUint32(hdr[5:9], uint32(len(body)))
	if _, err := w.Write(hdr[:]); err != nil {
		return err
	}
	if len(metaBytes) > 0 {
		if _, err := w.Write(metaBytes); err != nil {
			return err
		}
	}
	if len(body) > 0 {
		if _, err := w.Write(body); err != nil {
			return err
		}
	}
	return nil
}

func readPacket(r io.Reader) (byte, []byte, []byte, error) {
	var hdr [9]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return 0, nil, nil, err
	}
	frameType := hdr[0]
	metaLen := binary.BigEndian.Uint32(hdr[1:5])
	bodyLen := binary.BigEndian.Uint32(hdr[5:9])
	if metaLen > 1024*1024 || bodyLen > 4*1024*1024 {
		return 0, nil, nil, errors.New("frame exceeds maximum size")
	}
	var metaBytes []byte
	if metaLen > 0 {
		metaBytes = make([]byte, metaLen)
		if _, err := io.ReadFull(r, metaBytes); err != nil {
			return 0, nil, nil, err
		}
	}
	var bodyBytes []byte
	if bodyLen > 0 {
		bodyBytes = make([]byte, bodyLen)
		if _, err := io.ReadFull(r, bodyBytes); err != nil {
			return 0, nil, nil, err
		}
	}
	return frameType, metaBytes, bodyBytes, nil
}
