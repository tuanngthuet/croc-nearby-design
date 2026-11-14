package engine

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"os"
	"path"
	"sync/atomic"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/schollz/croc/v11/internal/enginesession"
	"github.com/schollz/croc/v11/internal/nearby"
	"github.com/schollz/croc/v11/src/croc"
)

const nearbyRelayRoute = "croc_relay"
const relaySetupTimeout = 15 * time.Second

var errRelaySetup = errors.New("Nearby relay connection could not be established")
var errRelayOffer = errors.New("croc relay offer did not match the accepted Nearby offer")

func nearbyRelayOptions(settings RelayOptions, code string) (croc.Options, error) {
	if settings.LocalOnly {
		return croc.Options{}, nearby.ErrLANUnavailable
	}
	settings.RelayOnly = true
	options, failure := relayOptions(settings)
	if failure != nil {
		return croc.Options{}, errRelaySetup
	}
	options.SharedSecret = code
	return options, setCodeRelay(&options)
}

func sendViaNearbyRelay(h *enginesession.TransferHandle, control *nearby.Session, source nearby.Source, text string, settings RelayOptions) error {
	var invitation [32]byte
	rand.Read(invitation[:])
	code := base64.RawURLEncoding.EncodeToString(invitation[:])
	options, err := nearbyRelayOptions(settings, code)
	if err != nil {
		return err
	}
	files, dirs, err := source.CrocFiles()
	if err != nil {
		return err
	}
	if source.Offer.Text {
		temp, err := os.CreateTemp("", "croc-stdin-*.txt")
		if err != nil {
			return err
		}
		defer os.Remove(temp.Name())
		_, writeErr := temp.WriteString(text)
		if err := errors.Join(writeErr, temp.Close()); err != nil {
			return err
		}
		files, dirs, _, err = croc.GetFilesInfoContext(h.Ctx, []string{temp.Name()}, false, false, nil)
		if err != nil {
			return err
		}
		options.SendingText = true
	}
	options.IsSender = true
	options.Transport = croc.TransportRelay
	progress := &fileProgress{transfer: h, route: nearbyRelayRoute}
	progress.setFiles(files)
	options.OnFileProgress = progress.observe
	if err := control.SendRelayInvitation(code); err != nil {
		return err
	}
	emitNearbyRoute(h, enginesession.StateConnecting, nearbyRelayRoute)
	return runNearbyRelay(h, options, func(client *croc.Client) error {
		return client.Send(files, dirs, source.Offer.Folders)
	})
}

func receiveViaNearbyRelay(h *enginesession.TransferHandle, control *nearby.Session, offer nearby.Offer, directory string, settings RelayOptions) (nearby.Received, error) {
	emitNearbyRoute(h, enginesession.StateConnecting, nearbyRelayRoute)
	code, err := control.ReadRelayInvitation()
	if err != nil {
		return nearby.Received{}, err
	}
	// Only accept a generated one-time invitation. The authenticated
	// peer never supplies relay hosts or credentials.
	secret, err := base64.RawURLEncoding.Strict().DecodeString(code)
	if err != nil || len(secret) != 32 || base64.RawURLEncoding.EncodeToString(secret) != code {
		return nearby.Received{}, errRelayOffer
	}
	options, err := nearbyRelayOptions(settings, code)
	if err != nil {
		return nearby.Received{}, err
	}
	if err := os.MkdirAll(directory, 0o755); err != nil {
		return nearby.Received{}, err
	}
	var text bytes.Buffer
	options.ReceiveDirectory, options.TextOutput, options.Rename = directory, &text, true
	progress := &fileProgress{transfer: h, route: nearbyRelayRoute}
	options.OnFileProgress = progress.observe
	rejected := false
	options.Prompt = func(_ context.Context, q croc.Question) (bool, error) {
		if q.Kind != croc.QuestionAccept || !matchesRelayOffer(q, offer) {
			rejected = true
			return false, nil
		}
		progress.setFiles(q.Files)
		return true, nil
	}
	err = runNearbyRelay(h, options, (*croc.Client).Receive)
	if rejected {
		err = errRelayOffer
	}
	if err == nil && offer.Text && !utf8.Valid(text.Bytes()) {
		err = errRelayOffer
	}
	return nearby.Received{Offer: offer, Text: text.String()}, err
}

func matchesRelayOffer(q croc.Question, offer nearby.Offer) bool {
	expectedFiles := offer.Files
	if offer.Text {
		expectedFiles = 1
	}
	if len(q.Files) != expectedFiles || q.SendingText != offer.Text ||
		q.EmptyFolders != offer.Folders {
		return false
	}
	var bytes int64
	for _, file := range q.Files {
		if !file.Mode.IsRegular() || file.Symlink != "" || file.TempFile ||
			nearby.ReservedDestination(path.Join(file.FolderRemote, file.Name)) ||
			file.Size < 0 || file.Size > offer.Bytes-bytes {
			return false
		}
		bytes += file.Size
	}
	for _, directory := range q.Directories {
		if nearby.ReservedDestination(directory.FolderRemote) {
			return false
		}
	}
	return bytes == offer.Bytes
}

func runNearbyRelay(h *enginesession.TransferHandle, options croc.Options, run func(*croc.Client) error) error {
	ctx, cancel := context.WithCancelCause(h.Ctx)
	defer cancel(nil)
	timer := time.AfterFunc(relaySetupTimeout, func() { cancel(errRelaySetup) })
	defer timer.Stop()
	var ready atomic.Bool
	options.OnTransportReady = func() {
		ready.Store(true)
		timer.Stop()
		emitNearbyRoute(h, enginesession.StateTransferring, nearbyRelayRoute)
	}
	client, err := croc.NewCtx(ctx, options)
	if err == nil {
		err = run(client)
	}
	if !ready.Load() && errors.Is(context.Cause(ctx), errRelaySetup) {
		return errRelaySetup
	}
	if err != nil {
		var network net.Error
		if !ready.Load() && (errors.Is(err, croc.ErrRelayConnection) ||
			errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ECONNRESET) ||
			errors.Is(err, io.EOF) || errors.As(err, &network)) {
			return errRelaySetup
		}
		// Relay failures can contain connection details. Never include the
		// invitation or relay password in Nearby events.
		return errors.New("croc relay transfer failed")
	}
	return nil
}

func emitNearbyRoute(h *enginesession.TransferHandle, state enginesession.TaskState, route string) {
	h.Emit(Event{Type: enginesession.EventTransferState, Payload: enginesession.StatePayload{State: state, Route: route}})
}
