// Package engine exposes croc transfer operations for embedding applications.
package engine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/schollz/croc/v11/internal/enginesession"
	"github.com/schollz/croc/v11/src/codephrase"
	"github.com/schollz/croc/v11/src/croc"
	"github.com/schollz/croc/v11/src/models"
	"github.com/schollz/croc/v11/src/publicrelay"
	"github.com/schollz/croc/v11/src/redact"
)

const APIVersion = enginesession.APIVersion
const maxTextBytes = 1 << 20
const codeRoute = "croc_code"

type Event = enginesession.EventEnvelope
type TransferError = enginesession.StructuredError

// Engine manages one active transfer per instance.
type Engine struct {
	transfers *enginesession.Manager
	prompts   prompts
	nearby    nearbyState
	media     mediaState
	saved     savedDeviceState
}

func New() *Engine { return &Engine{transfers: enginesession.NewManager()} }

func (e *Engine) PollEvents(limit int) []Event  { return e.transfers.Bus().PollBatch(limit) }
func (e *Engine) Cancel(transferID string) bool { return e.transfers.Cancel(transferID) }
func (e *Engine) Shutdown() {
	e.saved.mu.Lock()
	if e.saved.cancel != nil {
		e.saved.cancel()
	}
	e.saved.mu.Unlock()
	e.StopMedia()
	e.transfers.Shutdown()
	e.saved.wg.Wait()
	e.stopNearby(true)
}

type RelayOptions struct {
	Address   string   `json:"address,omitempty"`
	Address6  string   `json:"address6,omitempty"`
	Password  string   `json:"password,omitempty"`
	Ports     []string `json:"ports,omitempty"`
	LocalOnly bool     `json:"local_only,omitempty"`
	RelayOnly bool     `json:"relay_only,omitempty"`
}

type SendRequest struct {
	pairOnly bool
	resume   *croc.SavedResume
	Paths    []string     `json:"paths,omitempty"`
	Text     string       `json:"text,omitempty"`
	Relay    RelayOptions `json:"relay"`
}

type ReceiveRequest struct {
	pairOnly  bool
	resume    *croc.SavedResume
	Code      string       `json:"code"`
	Directory string       `json:"directory"`
	Relay     RelayOptions `json:"relay"`
}

type Question = croc.Question
type Prompt func(context.Context, Question) (bool, error)

type StartedTransfer struct {
	TransferID string `json:"transfer_id"`
	AttemptID  string `json:"attempt_id"`
}

func (e *Engine) SendByCode(req SendRequest) (StartedTransfer, *TransferError) {
	if !req.pairOnly && (len(req.Paths) == 0) == (req.Text == "") {
		return StartedTransfer{}, invalidArgument("Select files or enter text.")
	}
	if len(req.Text) > maxTextBytes || !utf8.ValidString(req.Text) {
		return StartedTransfer{}, invalidArgument("Text must be valid UTF-8 and at most 1 MiB.")
	}
	opts, err := relayOptions(req.Relay)
	if err != nil {
		return StartedTransfer{}, err
	}
	paths := slices.Clone(req.Paths)
	for i, name := range paths {
		if name == "" {
			return StartedTransfer{}, invalidArgument("A source path is empty.")
		}
		absolute, pathErr := filepath.Abs(name)
		if pathErr != nil {
			return StartedTransfer{}, invalidArgument("Could not resolve a source path.")
		}
		paths[i] = absolute
	}
	return e.start(func(h *enginesession.TransferHandle) {
		pairedPeer := e.configureSavedTransfer(&opts, h.TransferID)
		opts.SavedPairOnly = req.pairOnly
		opts.SavedResume = req.resume
		requestID := ""
		if req.resume != nil {
			requestID = req.resume.RequestID
			opts.OnSavedPeerReady = func() { e.savedPeerReady(requestID) }
		}
		success := false
		defer func() { e.finishSavedJob(requestID, success) }()
		emitState(h, enginesession.StatePreparing)
		if req.Text != "" {
			f, openErr := os.CreateTemp("", "croc-stdin-*.txt")
			if openErr != nil {
				emitFailure(h, openErr, "", opts.RelayPassword)
				return
			}
			defer os.Remove(f.Name())
			_, writeErr := f.WriteString(req.Text)
			if err := errors.Join(writeErr, f.Close()); err != nil {
				emitFailure(h, err, "", opts.RelayPassword)
				return
			}
			paths = []string{f.Name()}
			opts.SendingText = true
		}
		files, folders, folderCount, err := croc.GetFilesInfoContext(h.Ctx, paths, false, false, nil)
		if err != nil {
			emitFailure(h, err, "", opts.RelayPassword)
			return
		}
		if !req.pairOnly && len(files) == 0 && len(folders) == 0 {
			emitFailure(h, fs.ErrNotExist, "", opts.RelayPassword)
			return
		}
		code, err := codephrase.Generate()
		if req.resume != nil {
			code = "saved-device-session"
			err = nil
		}
		if err != nil {
			emitFailure(h, err, "", opts.RelayPassword)
			return
		}
		opts.IsSender, opts.SharedSecret = true, code
		progress := &fileProgress{transfer: h}
		progress.setFiles(files)
		opts.OnFileProgress = progress.observe
		if err := setCodeRelay(&opts); err != nil {
			emitFailure(h, err, code, opts.RelayPassword)
			return
		}
		if req.Relay.RelayOnly {
			opts.Transport = croc.TransportRelay
		}
		client, err := croc.NewCtx(h.Ctx, opts)
		if err != nil {
			emitFailure(h, err, code, opts.RelayPassword)
			return
		}
		h.Emit(Event{Type: enginesession.EventTransferCodeReady, Payload: enginesession.CodeReadyPayload{CodePhrase: code}})
		emitState(h, enginesession.StateAwaitingPeer)
		if err := client.Send(files, folders, folderCount); err != nil {
			emitFailure(h, err, code, opts.RelayPassword)
			return
		}
		if req.pairOnly && client.SavedPairStatus() != "app_paired" {
			emitFailure(h, errors.New("device information exchange was not confirmed"), code, opts.RelayPassword)
			return
		}
		result := enginesession.CompletedPayload{Route: codeRoute, FilesCount: len(files), PeerKind: client.SavedPairStatus()}
		success = true
		for _, file := range files {
			result.BytesTotal += file.Size
		}
		e.savedCompleted(requestID, result)
		if !req.pairOnly && req.resume == nil {
			e.recordCodeChat(h, pairedPeer(), req.Paths, req.Text, false, &result)
		}
		h.EmitTerminal(Event{Type: enginesession.EventTransferCompleted, Payload: result})
	})
}

func (e *Engine) ReceiveByCode(req ReceiveRequest, prompt Prompt) (StartedTransfer, *TransferError) {
	code := strings.TrimSpace(req.Code)
	if _, err := codephrase.Parse(code); err != nil {
		return StartedTransfer{}, invalidArgument("Enter a valid croc code.")
	}
	if req.Directory == "" {
		return StartedTransfer{}, invalidArgument("Select a destination directory.")
	}
	directory, pathErr := filepath.Abs(req.Directory)
	if pathErr != nil {
		return StartedTransfer{}, invalidArgument("Could not resolve the destination.")
	}
	opts, err := relayOptions(req.Relay)
	if err != nil {
		return StartedTransfer{}, err
	}
	return e.start(func(h *enginesession.TransferHandle) {
		pairedPeer := e.configureSavedTransfer(&opts, h.TransferID)
		opts.SavedPairOnly = req.pairOnly
		opts.SavedResume = req.resume
		requestID := ""
		if req.resume != nil {
			requestID = req.resume.RequestID
			opts.OnSavedPeerReady = func() { e.savedPeerReady(requestID) }
		}
		success := false
		defer func() { e.finishSavedJob(requestID, success) }()
		if req.pairOnly {
			defer os.RemoveAll(directory)
		}
		if err := os.MkdirAll(directory, 0o755); err != nil {
			emitFailure(h, err, code, opts.RelayPassword)
			return
		}
		var receivedText bytes.Buffer
		opts.SharedSecret, opts.ReceiveDirectory, opts.TextOutput = code, directory, &receivedText
		if err := setCodeRelay(&opts); err != nil {
			emitFailure(h, err, code, opts.RelayPassword)
			return
		}
		opts.Rename = true
		result := enginesession.CompletedPayload{Route: codeRoute, DestinationDir: directory}
		progress := &fileProgress{transfer: h}
		opts.OnFileProgress = progress.observe
		rejected := false
		opts.Prompt = func(ctx context.Context, q croc.Question) (bool, error) {
			emitState(h, enginesession.StateAwaitingAcceptance)
			var yes bool
			var err error
			if req.pairOnly {
				yes = true
			} else if prompt == nil {
				yes, err = e.prompts.ask(ctx, h, q)
			} else {
				yes, err = prompt(ctx, q)
			}
			if err == nil && yes {
				emitState(h, enginesession.StateTransferring)
				if q.Kind == croc.QuestionAccept {
					progress.setFiles(q.Files)
					for _, file := range q.Files {
						if len(result.ReceivedFiles) < 4 {
							result.ReceivedFiles = append(result.ReceivedFiles, file.Name)
						}
					}
					result.FilesCount = len(q.Files)
					for _, file := range q.Files {
						result.BytesTotal += file.Size
					}
				}
			}
			if q.Kind == croc.QuestionAccept && !yes && ctx.Err() == nil {
				rejected = true
			}
			return yes, err
		}
		emitState(h, enginesession.StateConnecting)
		client, err := croc.NewCtx(h.Ctx, opts)
		if err == nil {
			err = client.Receive()
		}
		if err != nil {
			if rejected {
				err = errRejected
			}
			emitFailure(h, err, code, opts.RelayPassword)
			return
		}
		if req.pairOnly {
			result.DestinationDir = ""
		}
		result.TextContent = receivedText.String()
		result.PeerKind = client.SavedPairStatus()
		if req.pairOnly && result.PeerKind != "app_paired" {
			emitFailure(h, errors.New("device information exchange was not confirmed"), code, opts.RelayPassword)
			return
		}
		success = true
		e.savedCompleted(requestID, result)
		if !req.pairOnly && req.resume == nil {
			e.recordCodeChat(h, pairedPeer(), result.ReceivedFiles, result.TextContent, true, &result)
		}
		h.EmitTerminal(Event{Type: enginesession.EventTransferCompleted, Payload: result})
	})
}

func (e *Engine) start(run func(*enginesession.TransferHandle)) (StartedTransfer, *TransferError) {
	return e.startAttempt("", run)
}

func (e *Engine) startAttempt(transferID string, run func(*enginesession.TransferHandle)) (StartedTransfer, *TransferError) {
	h, err := e.transfers.StartRetry(transferID)
	if err != nil {
		return StartedTransfer{}, err
	}
	e.transfers.Run(h, run)
	return StartedTransfer{TransferID: h.TransferID, AttemptID: h.AttemptID}, nil
}

func relayOptions(relay RelayOptions) (croc.Options, *TransferError) {
	if relay.LocalOnly && relay.RelayOnly {
		return croc.Options{}, invalidArgument("Choose either LAN only or relay only.")
	}
	if relay.Password == "" {
		relay.Password = models.DEFAULT_PASSPHRASE
	}
	if len(relay.Ports) == 0 {
		relay.Ports = []string{"9009", "9010", "9011", "9012", "9013"}
	}
	return croc.Options{
		RelayAddress: relay.Address, RelayAddress6: relay.Address6,
		PublicRelay:   relay.Address == "" && relay.Address6 == "" && !relay.LocalOnly,
		RelayPassword: relay.Password, RelayPorts: slices.Clone(relay.Ports),
		OnlyLocal: relay.LocalOnly, DisableLocal: relay.RelayOnly,
		Curve: "p256", HashAlgorithm: "xxhash", NoPrompt: true,
		DisableClipboard: true, HideSendInstructions: true,
	}, nil
}

func setCodeRelay(opts *croc.Options) error {
	if !opts.PublicRelay {
		return nil
	}
	relays := publicrelay.Relays()
	index, err := codephrase.RelayIndex(opts.SharedSecret, len(relays))
	if err != nil {
		return err
	}
	opts.RelayAddress = relays[index]
	return nil
}

func invalidArgument(message string) *TransferError {
	return &TransferError{Code: enginesession.ErrInvalidArgument, Message: message}
}

var errRejected = errors.New("transfer declined")

func emitState(h *enginesession.TransferHandle, state enginesession.TaskState) {
	h.Emit(Event{Type: enginesession.EventTransferState, Payload: enginesession.StatePayload{State: state, Route: codeRoute}})
}

func emitFailure(h *enginesession.TransferHandle, err error, code, password string) {
	if h.Ctx.Err() != nil {
		h.EmitTerminal(Event{Type: enginesession.EventTransferCancelled})
		return
	}
	result := &TransferError{Code: enginesession.ErrInternal, Message: fmt.Sprint(redact.Error(err, code, password))}
	switch {
	case errors.Is(err, errRejected):
		result.Code = enginesession.ErrRequestRejected
	case errors.Is(err, fs.ErrPermission):
		result.Code = enginesession.ErrPermissionDenied
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, fs.ErrInvalid):
		result.Code = enginesession.ErrPathInvalid
	case errors.Is(err, syscall.ENOSPC):
		result.Code = enginesession.ErrDiskFull
	case errors.Is(err, croc.ErrRelayConnection), errors.Is(err, syscall.ECONNREFUSED):
		result.Code, result.Retryable = enginesession.ErrRelayUnavailable, true
	}
	h.EmitTerminal(Event{Type: enginesession.EventTransferFailed, Error: result})
}
