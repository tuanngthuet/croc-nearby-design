package nearby

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"os"
	"path"
	"strconv"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/schollz/croc/v11/src/croc"
	"github.com/schollz/croc/v11/src/models"
	"github.com/schollz/croc/v11/src/redact"
	"github.com/schollz/croc/v11/src/tcp"
)

// The embedded Croc endpoint is bound to the selected LAN/P2P address and
// lives for this offer only. No public relay, second discovery or TLS layer.
type crocInvitation struct {
	Port int    `json:"port"`
	Code string `json:"code"`
}

func crocDirectOptions(address, code string, offer Offer, progress Progress) croc.Options {
	var mu sync.Mutex
	counts := make(map[int]int64)
	return croc.Options{
		RelayAddress: address, SharedSecret: code, RelayPassword: models.DEFAULT_PASSPHRASE,
		DisableLocal: true, NoMultiplexing: true, Transport: croc.TransportRelay, LocalNetwork: true,
		Curve: "p256", HashAlgorithm: "xxhash", NoPrompt: true, Rename: true,
		DisableClipboard: true, HideSendInstructions: true, NoUpdateCheck: true, Quiet: false,
		OnFileProgress: func(index int, n int64) {
			if progress == nil {
				return
			}
			mu.Lock()
			defer mu.Unlock()
			counts[index] = n
			var done int64
			for _, value := range counts {
				done += value
			}
			if done > offer.Bytes {
				done = offer.Bytes
			}
			progress(done, offer.Bytes, 0)
		},
	}
}

func (s *Session) sendCrocPayload(ctx context.Context, source Source, progress Progress) error {
	local, remote := s.SocketIPs()
	if local == nil || remote == nil {
		return errors.New("Croc file transport requires a Wi-Fi socket")
	}
	files, dirs, err := source.CrocFiles()
	if err != nil {
		return err
	}
	if source.Offer.Text {
		file, err := os.CreateTemp("", "croc-stdin-*.txt")
		if err != nil {
			return err
		}
		defer os.Remove(file.Name())
		_, writeErr := file.WriteString(source.text)
		if err := errors.Join(writeErr, file.Close()); err != nil {
			return err
		}
		files, dirs, _, err = croc.GetFilesInfoContext(ctx, []string{file.Name()}, false, false, nil)
		if err != nil {
			return err
		}
	}
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp4", net.JoinHostPort(local.String(), "0"))
	if err != nil {
		return err
	}
	serveCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer listener.Close()
	port := listener.Addr().(*net.TCPAddr).Port
	go func() {
		_ = tcp.RunWithListener(listener, models.DEFAULT_PASSPHRASE, tcp.WithCtx(serveCtx), tcp.WithLogLevel("error"), tcp.WithBanner(strconv.Itoa(port)))
	}()
	var secret [32]byte
	if _, err := rand.Read(secret[:]); err != nil {
		return err
	}
	invitation := crocInvitation{Port: port, Code: base64.RawURLEncoding.EncodeToString(secret[:])}
	if err := s.deadline(15 * time.Second); err != nil {
		return err
	}
	if err := s.Send("croc_direct", "files", invitation); err != nil {
		return err
	}
	options := crocDirectOptions(net.JoinHostPort(local.String(), strconv.Itoa(port)), invitation.Code, source.Offer, progress)
	options.IsSender = true
	options.SendingText = source.Offer.Text
	client, err := croc.NewCtx(ctx, options)
	if err == nil {
		err = client.Send(files, dirs, source.Offer.Folders)
	}
	if err != nil {
		return fmt.Errorf("Croc direct file transfer failed: %w", redact.Error(err, invitation.Code, models.DEFAULT_PASSPHRASE))
	}
	if progress != nil {
		progress(source.Offer.Bytes, source.Offer.Bytes, 0)
	}
	if err := s.deadline(fileTimeout); err != nil {
		return err
	}
	return s.readCompletion("files")
}

func (s *Session) receiveCrocPayload(ctx context.Context, offer Offer, directory string, progress Progress) (Received, error) {
	result := Received{Offer: offer}
	_, remote := s.SocketIPs()
	if remote == nil {
		return result, errors.New("Croc file transport requires a Wi-Fi socket")
	}
	if err := s.deadline(15 * time.Second); err != nil {
		return result, err
	}
	var invitation crocInvitation
	if err := s.Read("croc_direct", "files", &invitation); err != nil {
		return result, err
	}
	secret, err := base64.RawURLEncoding.Strict().DecodeString(invitation.Code)
	if err != nil || len(secret) != 32 || invitation.Port < 1 || invitation.Port > 65535 {
		return result, errors.New("invalid Croc file invitation")
	}
	// Derive the remote address from the socket, never an advertised IP/host.
	options := crocDirectOptions(net.JoinHostPort(remote.String(), strconv.Itoa(invitation.Port)), invitation.Code, offer, progress)
	if err := os.MkdirAll(directory, 0700); err != nil {
		return result, err
	}
	options.Transport = croc.TransportAuto
	options.ReceiveDirectory = directory
	var text bytes.Buffer
	options.TextOutput = &text
	options.Prompt = func(_ context.Context, q croc.Question) (bool, error) {
		count := offer.Files
		if offer.Text {
			count = 1
		}
		if q.Kind != croc.QuestionAccept || len(q.Files) != count || q.EmptyFolders != offer.Folders || q.SendingText != offer.Text {
			return false, nil
		}
		var total int64
		for _, f := range q.Files {
			if !f.Mode.IsRegular() || f.Symlink != "" || f.TempFile || ReservedDestination(path.Join(f.FolderRemote, f.Name)) || f.Size < 0 || f.Size > offer.Bytes-total {
				return false, nil
			}
			total += f.Size
		}
		for _, d := range q.Directories {
			if ReservedDestination(d.FolderRemote) {
				return false, nil
			}
		}
		return total == offer.Bytes, nil
	}
	client, err := croc.NewCtx(ctx, options)
	if err == nil {
		err = client.Receive()
	}
	if err == nil && offer.Text && !utf8.Valid(text.Bytes()) {
		err = errors.New("Croc text is not UTF-8")
	}
	if err != nil {
		return result, fmt.Errorf("Croc direct file receive failed: %w", redact.Error(err, invitation.Code, models.DEFAULT_PASSPHRASE))
	}
	result.Text = text.String()
	if progress != nil {
		progress(offer.Bytes, offer.Bytes, 0)
	}
	if err := s.deadline(fileTimeout); err != nil {
		return result, err
	}
	return result, s.Send("transfer_complete", "files", true)
}
