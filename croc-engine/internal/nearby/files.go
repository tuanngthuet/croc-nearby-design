package nearby

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/schollz/croc/v11/src/receivefs"
)

const (
	MaxTextBytes            = 1 << 20
	ChunkSize               = 256 << 10
	maxEntries              = 4096
	maxReportedSkippedPaths = 32
	offerTimeout            = 90 * time.Second
	fileTimeout             = 30 * time.Second
)

var (
	ErrRejected      = errors.New("nearby offer declined")
	ErrChecksum      = errors.New("nearby checksum mismatch")
	ErrSourceChanged = errors.New("nearby source changed")
)

type Offer struct {
	PreferWiFiDirect bool   `json:"prefer_wifi_direct,omitempty"`
	Media            string `json:"media,omitempty"`
	Files            int    `json:"files_count"`
	Folders          int    `json:"folder_count"`
	Bytes            int64  `json:"bytes_total"`
	Text             bool   `json:"text,omitempty"`
}

type Entry struct {
	Path      string `json:"path"`
	Directory bool   `json:"directory,omitempty"`
	Size      int64  `json:"size"`
	Hash      string `json:"sha256,omitempty"`
}

type Source struct {
	Offer        Offer
	SkippedPaths []string
	SkippedCount int
	items        []sourceEntry
	text         string
}

type Received struct {
	Offer
	Text string
}

func PrepareText(text string) (Source, error) {
	if text == "" || len(text) > MaxTextBytes || !utf8.ValidString(text) {
		return Source{}, errors.New("Nearby text must be valid UTF-8 and at most 1 MiB")
	}
	return Source{Offer: Offer{Bytes: int64(len(text)), Text: true}, text: text}, nil
}

type sourceEntry struct {
	Entry
	local string
	info  fs.FileInfo
}

func Prepare(ctx context.Context, paths []string) (Source, error) {
	var source Source
	for _, input := range paths {
		root, err := filepath.Abs(input)
		if err != nil {
			return Source{}, err
		}
		err = filepath.WalkDir(root, func(name string, item fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			if item.Type()&fs.ModeSymlink != 0 {
				if name == root {
					return fmt.Errorf("cannot send a symbolic link: %w", receivefs.ErrUnsafePath)
				}
				source.SkippedCount++
				if len(source.SkippedPaths) < maxReportedSkippedPaths {
					source.SkippedPaths = append(source.SkippedPaths, name)
				}
				return nil
			}
			if len(source.items) >= maxEntries {
				return errors.New("too many Nearby entries")
			}
			relative, err := filepath.Rel(filepath.Dir(root), name)
			if err != nil {
				return err
			}
			portable, err := receivefs.Normalize(filepath.ToSlash(relative), false)
			if err != nil {
				return err
			}
			info, err := item.Info()
			if err != nil {
				return err
			}
			entry := sourceEntry{Entry: Entry{Path: portable, Directory: item.IsDir()}, local: name, info: info}
			if entry.Directory {
				source.Offer.Folders++
			} else {
				if !info.Mode().IsRegular() {
					return errors.New("Nearby requires regular files")
				}
				if info.Size() > math.MaxInt64-source.Offer.Bytes {
					return errors.New("Nearby transfer is too large")
				}
				entry.Size = info.Size()
				f, err := entry.open()
				if err != nil {
					return err
				}
				entry.Hash, err = hashFile(ctx, f, entry.Size)
				closeErr := f.Close()
				if err := errors.Join(err, closeErr); err != nil {
					return err
				}
				source.Offer.Files++
				source.Offer.Bytes += entry.Size
			}
			source.items = append(source.items, entry)
			return nil
		})
		if err != nil {
			return Source{}, err
		}
	}
	entries := make([]Entry, len(source.items))
	for i, entry := range source.items {
		entries[i] = entry.Entry
	}
	if err := validateManifest(source.Offer, entries); err != nil {
		return Source{}, err
	}
	return source, nil
}

func (s sourceEntry) open() (*os.File, error) {
	current, err := os.Lstat(s.local)
	if err != nil || !current.Mode().IsRegular() || !os.SameFile(s.info, current) {
		return nil, ErrSourceChanged
	}
	f, err := os.Open(s.local)
	if err != nil {
		return nil, err
	}
	actual, err := f.Stat()
	if err != nil || !os.SameFile(s.info, actual) || actual.Size() != s.Size || !actual.ModTime().Equal(s.info.ModTime()) {
		f.Close()
		return nil, ErrSourceChanged
	}
	return f, nil
}

func hashFile(ctx context.Context, file *os.File, size int64) (string, error) {
	hash := sha256.New()
	buffer := make([]byte, ChunkSize)
	for offset := int64(0); offset < size; {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		n := int(min(int64(len(buffer)), size-offset))
		if _, err := io.ReadFull(file, buffer[:n]); err != nil {
			return "", ErrSourceChanged
		}
		hash.Write(buffer[:n])
		offset += int64(n)
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func validateOffer(offer Offer) error {
	if offer.Media != "" {
		if offer.Media != MediaProfile || offer.Text || offer.Files != 0 || offer.Folders != 0 || offer.Bytes != 0 {
			return errors.New("unsupported media offer")
		}
		return nil
	}
	if offer.Text {
		if offer.Files != 0 || offer.Folders != 0 || offer.Bytes <= 0 || offer.Bytes > MaxTextBytes {
			return errors.New("invalid Nearby text offer")
		}
		return nil
	}
	if offer.Files < 0 || offer.Files > maxEntries || offer.Folders < 0 ||
		offer.Folders > maxEntries-offer.Files || offer.Files+offer.Folders == 0 ||
		offer.Bytes < 0 || (offer.Files == 0 && offer.Bytes != 0) {
		return errors.New("invalid Nearby offer")
	}
	return nil
}

func validateManifest(offer Offer, entries []Entry) error {
	if err := validateOffer(offer); err != nil {
		return err
	}
	destinations := make([]receivefs.Entry, 0, len(entries))
	var actual Offer
	for _, e := range entries {
		normalized, err := receivefs.Normalize(e.Path, false)
		if err != nil || normalized != e.Path || len(e.Path) > 1024 ||
			ReservedDestination(e.Path) {
			return receivefs.ErrUnsafePath
		}
		destination := receivefs.Entry{Path: e.Path, Kind: receivefs.KindFile}
		if e.Directory {
			if e.Hash != "" || e.Size != 0 {
				return errors.New("invalid directory entry")
			}
			destination.Kind = receivefs.KindDirectory
			actual.Folders++
		} else {
			digest, err := hex.DecodeString(e.Hash)
			if err != nil || len(digest) != sha256.Size || e.Size < 0 || e.Size > math.MaxInt64-actual.Bytes {
				return errors.New("invalid Nearby file entry")
			}
			actual.Files++
			actual.Bytes += e.Size
		}
		destinations = append(destinations, destination)
	}
	// The route preference is authenticated control metadata, not a
	// property that can be recomputed from the file manifest.
	actual.PreferWiFiDirect = offer.PreferWiFiDirect
	if actual != offer {
		return errors.New("Nearby manifest differs from accepted offer")
	}
	_, err := receivefs.ValidateEntries(destinations)
	return err
}

type Decide func(context.Context, Offer) (bool, error)
type Progress func(bytes, total, resumed int64)

func (s *Session) SendTransfer(ctx context.Context, source Source, progress Progress) error {
	if err := s.OfferTransfer(source.Offer); err != nil {
		return err
	}
	return s.SendPayload(ctx, source, progress)
}

func (s *Session) OfferTransfer(offer Offer) error {
	const request = "files"
	if err := s.deadline(offerTimeout); err != nil {
		return err
	}
	if err := s.Send("transfer_offer", request, offer); err != nil {
		return err
	}
	var accepted bool
	if err := s.Read("transfer_decision", request, &accepted); err != nil {
		return err
	}
	if !accepted {
		return ErrRejected
	}

	return nil
}

func (s *Session) SendPayload(ctx context.Context, source Source, progress Progress) error {
	if s.crocDirect {
		return s.sendCrocPayload(ctx, source, progress)
	}
	const request = "files"
	if source.Offer.Text {
		if err := s.deadline(fileTimeout); err != nil {
			return err
		}
		if err := sendBytes(s.conn, []byte(source.text)); err != nil {
			return err
		}
		return s.readCompletion(request)
	}
	for _, item := range source.items {
		if err := s.deadline(fileTimeout); err != nil {
			return err
		}
		if err := s.Send("manifest_entry", request, item.Entry); err != nil {
			return err
		}
	}
	var ready bool
	if err := s.Read("manifest_ready", request, &ready); err != nil {
		return err
	}
	if !ready {
		return errors.New("Nearby manifest declined")
	}

	var transferred, resumedBytes int64
	buffer := make([]byte, ChunkSize)
	for i, item := range source.items {
		if item.Directory {
			continue
		}
		if err := s.sendFile(ctx, uint32(i), item, buffer, func(delta int64, resumed bool) {
			transferred += delta
			if resumed {
				resumedBytes += delta
			}
			if progress != nil {
				progress(transferred, source.Offer.Bytes, resumedBytes)
			}
		}); err != nil {
			return err
		}
	}
	return s.readCompletion(request)
}

func (s *Session) readCompletion(request string) error {
	var complete bool
	if err := s.Read("transfer_complete", request, &complete); err != nil {
		return err
	}
	if !complete {
		return errors.New("Nearby receiver did not complete")
	}
	return nil
}

func (s *Session) ReceiveTransfer(ctx context.Context, directory string, decide Decide, progress Progress) (Received, error) {
	offer, err := s.AcceptTransfer(ctx, decide)
	if err != nil {
		return Received{}, err
	}
	return s.ReceivePayload(ctx, offer, directory, progress)
}

func (s *Session) AcceptTransfer(ctx context.Context, decide Decide) (Offer, error) {
	const request = "files"
	if err := s.deadline(offerTimeout); err != nil {
		return Offer{}, err
	}
	var offer Offer
	if err := s.Read("transfer_offer", request, &offer); err != nil {
		return Offer{}, err
	}
	if err := validateOffer(offer); err != nil {
		return Offer{}, err
	}
	decision, cancel := context.WithTimeout(ctx, offerTimeout)
	defer cancel()
	accepted, err := decide(decision, offer)
	if err != nil {
		return Offer{}, err
	}
	if err := s.Send("transfer_decision", request, accepted); err != nil {
		return Offer{}, err
	}
	if !accepted {
		return Offer{}, ErrRejected
	}

	return offer, nil
}

func (s *Session) ReceivePayload(ctx context.Context, offer Offer, directory string, progress Progress) (Received, error) {
	if s.crocDirect {
		return s.receiveCrocPayload(ctx, offer, directory, progress)
	}
	const request = "files"
	if offer.Text {
		if err := s.deadline(fileTimeout); err != nil {
			return Received{}, err
		}
		text := make([]byte, int(offer.Bytes))
		if _, err := io.ReadFull(s.conn, text); err != nil {
			return Received{}, err
		}
		if !utf8.Valid(text) {
			return Received{}, errors.New("Nearby text is not valid UTF-8")
		}
		return Received{Offer: offer, Text: string(text)}, s.Send("transfer_complete", request, true)
	}
	entries := make([]Entry, offer.Files+offer.Folders)
	for i := range entries {
		if err := s.deadline(fileTimeout); err != nil {
			return Received{}, err
		}
		if err := s.Read("manifest_entry", request, &entries[i]); err != nil {
			return Received{}, err
		}
	}
	if err := validateManifest(offer, entries); err != nil {
		return Received{}, err
	}
	if err := os.MkdirAll(directory, 0o755); err != nil {
		return Received{}, err
	}
	root, err := receivefs.OpenRoot(directory)
	if err != nil {
		return Received{}, err
	}
	defer root.Close()
	stage, lock, err := openCheckpointSet(root, s.Peer.Fingerprint, entries)
	if err != nil {
		return Received{}, err
	}
	defer lock.Close()
	if err := s.Send("manifest_ready", request, true); err != nil {
		return Received{}, err
	}

	var transferred, resumedBytes int64
	buffer := make([]byte, ChunkSize)
	for i, entry := range entries {
		if entry.Directory {
			if err := root.MkdirAll(entry.Path, 0o755); err != nil {
				return Received{}, err
			}
			continue
		}
		if err := s.receiveFile(ctx, root, stage, uint32(i), entry, buffer, func(delta int64, resumed bool) {
			transferred += delta
			if resumed {
				resumedBytes += delta
			}
			if progress != nil {
				progress(transferred, offer.Bytes, resumedBytes)
			}
		}); err != nil {
			return Received{}, err
		}
	}
	for i, entry := range entries {
		if entry.Directory {
			continue
		}
		if err := ctx.Err(); err != nil {
			return Received{}, err
		}
		staged, _ := partNames(stage, uint32(i))
		if err := publishFile(root, staged, entry.Path); err != nil {
			return Received{}, err
		}
	}
	if err := root.RemoveAll(stage); err != nil {
		return Received{}, err
	}
	if err := s.deadline(fileTimeout); err != nil {
		return Received{}, err
	}
	return Received{Offer: offer}, s.Send("transfer_complete", request, true)
}

const chunkHeaderSize = 16 + sha256.Size

func (s *Session) sendFile(ctx context.Context, id uint32, item sourceEntry, buffer []byte, progress func(int64, bool)) error {
	f, err := item.open()
	if err != nil {
		return err
	}
	defer f.Close()
	request := fmt.Sprint(id)
	if err := s.deadline(prefixTimeout(item.Size)); err != nil {
		return err
	}
	var resume checkpoint
	if err := s.Read("file_resume", request, &resume); err != nil {
		return err
	}
	if !validOffset(resume.Offset, item.Size) {
		return errors.New("invalid Nearby resume offset")
	}
	confirmed := false
	if resume.Offset > 0 {
		digest := sha256.New()
		if err := hashPrefix(ctx, f, resume.Offset, digest, buffer); err != nil {
			return err
		}
		confirmed = strings.EqualFold(hex.EncodeToString(digest.Sum(nil)), resume.SHA256)
		if !confirmed {
			if _, err := f.Seek(0, io.SeekStart); err != nil {
				return err
			}
			resume.Offset = 0
		}
	}
	if err := s.deadline(prefixTimeout(resume.Offset)); err != nil {
		return err
	}
	if err := s.Send("resume_confirm", request, confirmed); err != nil {
		return err
	}
	if resume.Offset > 0 {
		progress(resume.Offset, true)
	}
	for offset := resume.Offset; offset < item.Size; {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := s.deadline(fileTimeout); err != nil {
			return err
		}
		n := int(min(int64(len(buffer)), item.Size-offset))
		data := buffer[:n]
		if _, err := io.ReadFull(f, data); err != nil {
			return ErrSourceChanged
		}
		var header [chunkHeaderSize]byte
		binary.BigEndian.PutUint32(header[:4], id)
		binary.BigEndian.PutUint64(header[4:12], uint64(offset))
		binary.BigEndian.PutUint32(header[12:16], uint32(n))
		digest := sha256.Sum256(data)
		copy(header[16:], digest[:])
		if err := sendBytes(s.conn, header[:]); err != nil {
			return err
		}
		if err := sendBytes(s.conn, data); err != nil {
			return err
		}
		offset += int64(n)
		var ack int64
		if err := s.Read("chunk_ack", "", &ack); err != nil {
			return err
		}
		if ack != offset {
			return errors.New("unexpected Nearby chunk acknowledgement")
		}
		progress(int64(n), false)
	}
	if err := s.deadline(fileTimeout); err != nil {
		return err
	}
	var complete uint32
	if err := s.Read("file_verified", "", &complete); err != nil {
		return err
	}
	if complete != id {
		return errors.New("unexpected Nearby file acknowledgement")
	}
	return nil
}

func (s *Session) receiveFile(ctx context.Context, root *receivefs.Root, stage string, id uint32, item Entry, buffer []byte, progress func(int64, bool)) error {
	dir := path.Dir(item.Path)
	if err := root.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	part, sidecar := partNames(stage, id)
	f, err := root.OpenFile(part, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || (runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0) {
		return errors.New("Nearby partial file must be private")
	}
	resume, err := readCheckpoint(root, sidecar, item.Size)
	if err != nil {
		return err
	}
	hash := sha256.New()
	if resume.Offset > 0 {
		prefixErr := hashPrefix(ctx, f, resume.Offset, hash, buffer)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if prefixErr != nil || !strings.EqualFold(hex.EncodeToString(hash.Sum(nil)), resume.SHA256) {
			resume = checkpoint{}
		}
	}
	request := fmt.Sprint(id)
	if err := s.deadline(prefixTimeout(resume.Offset)); err != nil {
		return err
	}
	if err := s.Send("file_resume", request, resume); err != nil {
		return err
	}
	var confirmed bool
	if err := s.Read("resume_confirm", request, &confirmed); err != nil {
		return err
	}
	if !confirmed || resume.Offset == 0 {
		resume = checkpoint{}
		hash.Reset()
	}
	if err := f.Truncate(resume.Offset); err != nil {
		return err
	}
	if _, err := f.Seek(resume.Offset, io.SeekStart); err != nil {
		return err
	}
	if resume.Offset > 0 {
		progress(resume.Offset, true)
	}
	for offset := resume.Offset; offset < item.Size; {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := s.deadline(fileTimeout); err != nil {
			return err
		}
		var header [chunkHeaderSize]byte
		if _, err := io.ReadFull(s.conn, header[:]); err != nil {
			return err
		}
		n := int(min(int64(len(buffer)), item.Size-offset))
		if binary.BigEndian.Uint32(header[:4]) != id ||
			binary.BigEndian.Uint64(header[4:12]) != uint64(offset) ||
			binary.BigEndian.Uint32(header[12:16]) != uint32(n) {
			return errors.New("unexpected Nearby chunk")
		}
		data := buffer[:n]
		if _, err := io.ReadFull(s.conn, data); err != nil {
			return err
		}
		digest := sha256.Sum256(data)
		if [sha256.Size]byte(header[16:]) != digest {
			return ErrChecksum
		}
		if err := sendBytes(f, data); err != nil {
			return err
		}
		hash.Write(data)
		offset += int64(n)
		if err := writeCheckpoint(root, stage, sidecar, f, offset, hash); err != nil {
			return err
		}
		if err := s.Send("chunk_ack", "", offset); err != nil {
			return err
		}
		progress(int64(n), false)
	}
	if !strings.EqualFold(hex.EncodeToString(hash.Sum(nil)), item.Hash) {
		f.Close()
		_ = root.Remove(part)
		_ = root.Remove(sidecar)
		return ErrChecksum
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := s.deadline(fileTimeout); err != nil {
		return err
	}
	return s.Send("file_verified", "", id)
}

func publishFile(root *receivefs.Root, staged, requested string) error {
	ext := path.Ext(requested)
	base := strings.TrimSuffix(requested, ext)
	name := requested
	for suffix := 1; suffix <= 100; suffix++ {
		err := root.PublishNew(staged, name)
		if !errors.Is(err, fs.ErrExist) {
			return err
		}
		name = fmt.Sprintf("%s (%d)%s", base, suffix, ext)
	}
	return errors.New("too many Nearby destination collisions")
}

func (s *Session) deadline(duration time.Duration) error {
	// Short TCP route deadlines cannot cover a control exchange fragmented
	// into ATT requests. Native dial/setup timeouts remain independent.
	if s.bluetoothControl && duration < 45*time.Second {
		duration = 45 * time.Second
	}
	return s.conn.SetDeadline(time.Now().Add(duration))
}

func prefixTimeout(size int64) time.Duration {
	const bytesPerSecond = int64(32 << 20)
	return fileTimeout + time.Duration(min(size/bytesPerSecond, 9*60))*time.Second
}

func sendBytes(w io.Writer, data []byte) error {
	n, err := w.Write(data)
	if err == nil && n != len(data) {
		return io.ErrShortWrite
	}
	return err
}
