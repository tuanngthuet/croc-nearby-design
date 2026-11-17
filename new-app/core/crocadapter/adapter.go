package crocadapter

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/croc-nearby/core/session"
	"github.com/schollz/croc/v11/src/croc"
	"github.com/schollz/croc/v11/src/models"
	"github.com/schollz/croc/v11/src/utils"
	"github.com/skip2/go-qrcode"
)

const (
	defaultRelay           = "croc.schollz.com"
	defaultRelay6          = "croc6.schollz.com"
	defaultCurve           = "p256"
	defaultHashAlgo        = "xxhash"
	maxTextTransferBytes   = 1024 * 1024 // 1 MiB limit enforced by croc v11.5+
	progressSampleInterval = 150 * time.Millisecond
)

// SendRequest describes a code-based croc send operation.
type SendRequest struct {
	Paths         []string `json:"paths"`
	TextContent   string   `json:"text_content,omitempty"`
	SendingText   bool     `json:"sending_text,omitempty"`
	CodePhrase    string   `json:"code_phrase,omitempty"`
	TempDir       string   `json:"temp_dir,omitempty"`
	RelayAddress  string   `json:"relay_address,omitempty"`
	RelayAddress6 string   `json:"relay_address6,omitempty"`
	RelayPorts    string   `json:"relay_ports,omitempty"`
	RelayPassword string   `json:"relay_password,omitempty"`
	OnlyLocal     bool     `json:"only_local,omitempty"`
	DisableLocal  bool     `json:"disable_local,omitempty"`
	NoCompress    bool     `json:"no_compress,omitempty"`
	ZipFolder     bool     `json:"zip_folder,omitempty"`
	GitIgnore     bool     `json:"git_ignore,omitempty"`
	Overwrite     bool     `json:"overwrite,omitempty"`
	Exclude       []string `json:"exclude,omitempty"`
}

// ReceiveRequest describes a code-based croc receive operation.
type ReceiveRequest struct {
	CodePhrase    string `json:"code_phrase"`
	OutputDir     string `json:"output_dir,omitempty"`
	RelayAddress  string `json:"relay_address,omitempty"`
	RelayAddress6 string `json:"relay_address6,omitempty"`
	RelayPorts    string `json:"relay_ports,omitempty"`
	RelayPassword string `json:"relay_password,omitempty"`
	OnlyLocal     bool   `json:"only_local,omitempty"`
	Overwrite     bool   `json:"overwrite,omitempty"`
	Rename        *bool  `json:"rename,omitempty"`
}

// QRResult holds a row-major QR matrix ('1' for dark, '0' for light) including quiet zone.
type QRResult struct {
	Size    int    `json:"size"`
	Modules string `json:"modules"`
}

// GenerateShareCode creates a CSPRNG-backed croc share code using croc's word generator.
func GenerateShareCode() string {
	return utils.GetRandomName()
}

// EncodeQR encodes text into a QR matrix at Medium error correction.
func EncodeQR(text string) (*QRResult, error) {
	qr, err := qrcode.New(text, qrcode.Medium)
	if err != nil {
		return nil, err
	}
	bitmap := qr.Bitmap()
	size := len(bitmap)
	out := make([]byte, 0, size*size)
	for _, row := range bitmap {
		for _, dark := range row {
			if dark {
				out = append(out, '1')
			} else {
				out = append(out, '0')
			}
		}
	}
	return &QRResult{Size: size, Modules: string(out)}, nil
}

// WebReceiveURL returns croc's canonical receive URL for a share code.
func WebReceiveURL(code string) string {
	return croc.WebReceiveURL(code)
}

// ExecuteSend runs a croc send transfer inside the given TransferHandle.
func ExecuteSend(h *session.TransferHandle, req SendRequest) {
	h.Emit(session.EventEnvelope{
		Type: session.EventTransferState,
		Payload: session.StatePayload{
			State: session.StatePreparing,
			Route: "croc_code",
		},
	})

	paths := req.Paths
	sendingText := req.SendingText && req.TextContent != ""
	if sendingText {
		if len(req.TextContent) > maxTextTransferBytes {
			emitFailure(h, session.ErrInvalidArgument,
				fmt.Sprintf("text exceeds %d bytes limit", maxTextTransferBytes), false)
			return
		}
		tmpFile, err := os.CreateTemp(req.TempDir, "croc-stdin-*.txt")
		if err != nil {
			emitFailure(h, session.ErrPathInvalid, fmt.Sprintf("temp file: %v", err), false)
			return
		}
		defer os.Remove(tmpFile.Name())
		if _, err := tmpFile.WriteString(req.TextContent); err != nil {
			tmpFile.Close()
			emitFailure(h, session.ErrDiskFull, fmt.Sprintf("write text: %v", err), false)
			return
		}
		tmpFile.Close()
		paths = []string{tmpFile.Name()}
	}

	if len(paths) == 0 {
		emitFailure(h, session.ErrInvalidArgument, "no files or text provided", false)
		return
	}

	code := strings.TrimSpace(req.CodePhrase)
	if code == "" {
		code = GenerateShareCode()
	}

	relayAddr, relayAddr6, relayPass, relayPorts := resolveRelay(
		req.RelayAddress, req.RelayAddress6, req.RelayPassword, req.RelayPorts,
	)

	crocOpts := croc.Options{
		IsSender:         true,
		SharedSecret:     code,
		Debug:            false,
		RelayAddress:     relayAddr,
		RelayAddress6:    relayAddr6,
		RelayPorts:       relayPorts,
		RelayPassword:    relayPass,
		NoPrompt:         true,
		DisableLocal:     req.DisableLocal,
		OnlyLocal:        req.OnlyLocal,
		Curve:            defaultCurve,
		HashAlgorithm:    defaultHashAlgo,
		NoCompress:       req.NoCompress,
		Overwrite:        req.Overwrite,
		ZipFolder:        req.ZipFolder,
		GitIgnore:        req.GitIgnore,
		SendingText:      sendingText,
		Quiet:            true,
		DisableClipboard: true,
		LibraryMode:      true,
	}

	h.Emit(session.EventEnvelope{
		Type:    session.EventTransferCodeReady,
		Payload: session.CodeReadyPayload{CodePhrase: code},
	})
	h.Emit(session.EventEnvelope{
		Type: session.EventTransferState,
		Payload: session.StatePayload{
			State: session.StateAwaitingPeer,
			Route: "croc_code",
		},
	})

	c, err := croc.NewCtx(h.Ctx, crocOpts)
	if err != nil {
		emitCrocError(h, err)
		return
	}

	restoreStderr := captureStderr(h)
	defer restoreStderr()

	filesInfo, emptyFolders, totalFolders, err := croc.GetFilesInfo(
		paths, crocOpts.ZipFolder, crocOpts.GitIgnore, req.Exclude,
	)
	if err != nil {
		emitCrocError(h, err)
		return
	}

	var totalSize int64
	for _, f := range filesInfo {
		totalSize += f.Size
	}

	sampler := startProgressSampler(h, c)
	defer sampler.stop()

	err = c.Send(filesInfo, emptyFolders, totalFolders)
	if err != nil {
		emitCrocError(h, err)
		return
	}

	h.EmitTerminal(session.EventEnvelope{
		Type: session.EventTransferCompleted,
		Payload: session.CompletedPayload{
			Route:      "croc_code",
			FilesCount: len(filesInfo),
			BytesTotal: totalSize,
		},
	})
}

// ExecuteReceive runs a croc receive transfer inside the given TransferHandle.
func ExecuteReceive(h *session.TransferHandle, req ReceiveRequest) {
	code := strings.TrimSpace(req.CodePhrase)
	if code == "" {
		emitFailure(h, session.ErrInvalidArgument, "code_phrase is required", false)
		return
	}

	h.Emit(session.EventEnvelope{
		Type: session.EventTransferState,
		Payload: session.StatePayload{
			State: session.StateConnecting,
			Route: "croc_code",
		},
	})

	relayAddr, relayAddr6, relayPass, relayPorts := resolveRelay(
		req.RelayAddress, req.RelayAddress6, req.RelayPassword, req.RelayPorts,
	)

	rename := true
	if req.Rename != nil {
		rename = *req.Rename
	}

	crocOpts := croc.Options{
		IsSender:      false,
		SharedSecret:  code,
		Debug:         false,
		RelayAddress:  relayAddr,
		RelayAddress6: relayAddr6,
		RelayPorts:    relayPorts,
		RelayPassword: relayPass,
		NoPrompt:      true,
		OnlyLocal:     req.OnlyLocal,
		Curve:         defaultCurve,
		HashAlgorithm: defaultHashAlgo,
		Overwrite:     req.Overwrite,
		Rename:        rename,
		Quiet:         true,
		LibraryMode:   true,
	}

	c, err := croc.NewCtx(h.Ctx, crocOpts)
	if err != nil {
		emitCrocError(h, err)
		return
	}

	restoreStderr := captureStderr(h)
	defer restoreStderr()

	outputDir := strings.TrimSpace(req.OutputDir)
	if outputDir != "" {
		if err := os.MkdirAll(outputDir, 0o755); err != nil {
			emitFailure(h, session.ErrPathInvalid, fmt.Sprintf("output dir: %v", err), false)
			return
		}
		if oldWd, wdErr := os.Getwd(); wdErr == nil {
			if chErr := os.Chdir(outputDir); chErr == nil {
				defer os.Chdir(oldWd)
			}
		}
	}

	sampler := startProgressSampler(h, c)
	defer sampler.stop()

	var capturedStdout string
	oldStdout := os.Stdout
	r, w, pipeErr := os.Pipe()
	if pipeErr == nil {
		os.Stdout = w
		var stdoutBuf bytes.Buffer
		stdoutDone := make(chan struct{})
		go func() {
			io.Copy(&stdoutBuf, r)
			r.Close()
			close(stdoutDone)
		}()

		err = c.Receive()

		w.Close()
		os.Stdout = oldStdout
		<-stdoutDone
		capturedStdout = stdoutBuf.String()
	} else {
		err = c.Receive()
	}

	if err != nil {
		emitCrocError(h, err)
		return
	}

	var totalSize int64
	var receivedFiles []string
	var textContent string

	if c.Options.SendingText {
		textContent = capturedStdout
		if textContent == "" && len(c.FilesToTransfer) == 1 {
			f := c.FilesToTransfer[0]
			if data, readErr := os.ReadFile(filepath.Join(f.FolderRemote, f.Name)); readErr == nil {
				textContent = string(data)
			}
		}
	} else {
		for _, f := range c.FilesToTransfer {
			if f.Name != "" {
				receivedFiles = append(receivedFiles, f.Name)
			}
			totalSize += f.Size
		}
	}

	h.EmitTerminal(session.EventEnvelope{
		Type: session.EventTransferCompleted,
		Payload: session.CompletedPayload{
			Route:          "croc_code",
			FilesCount:     len(receivedFiles),
			BytesTotal:     totalSize,
			DestinationDir: outputDir,
			ReceivedFiles:  receivedFiles,
			TextContent:    textContent,
		},
	})
}

func resolveRelay(addr, addr6, pass, ports string) (string, string, string, []string) {
	if addr == "" {
		addr = models.DEFAULT_RELAY
	}
	if addr == "" {
		addr = defaultRelay
	}
	if addr6 == "" {
		addr6 = models.DEFAULT_RELAY6
	}
	if addr6 == "" {
		addr6 = defaultRelay6
	}
	if pass == "" {
		pass = models.DEFAULT_PASSPHRASE
	}
	var parsedPorts []string
	for _, p := range strings.Split(ports, ",") {
		p = strings.TrimSpace(p)
		if p != "" {
			parsedPorts = append(parsedPorts, p)
		}
	}
	return addr, addr6, pass, parsedPorts
}

func emitFailure(h *session.TransferHandle, code session.ErrorCode, msg string, retryable bool) {
	h.EmitTerminal(session.EventEnvelope{
		Type: session.EventTransferFailed,
		Error: &session.StructuredError{
			Code:      code,
			Message:   msg,
			Retryable: retryable,
		},
	})
}

func emitCrocError(h *session.TransferHandle, err error) {
	if errors.Is(err, context.Canceled) || errors.Is(h.Ctx.Err(), context.Canceled) {
		h.EmitTerminal(session.EventEnvelope{
			Type: session.EventTransferCancelled,
			Error: &session.StructuredError{
				Code:      session.ErrCancelled,
				Message:   "transfer cancelled",
				Retryable: true,
			},
		})
		return
	}

	code, retryable := ClassifyCrocError(err)
	h.EmitTerminal(session.EventEnvelope{
		Type: session.EventTransferFailed,
		Error: &session.StructuredError{
			Code:      code,
			Message:   err.Error(),
			Retryable: retryable,
		},
	})
}

// ClassifyCrocError maps croc errors into stable design-spec error codes.
func ClassifyCrocError(err error) (session.ErrorCode, bool) {
	if err == nil {
		return session.ErrNone, false
	}
	msg := strings.ToLower(err.Error())
	switch {
	case strings.Contains(msg, "context canceled") || strings.Contains(msg, "cancelled"):
		return session.ErrCancelled, true
	case strings.Contains(msg, "no space left") || strings.Contains(msg, "disk full"):
		return session.ErrDiskFull, false
	case strings.Contains(msg, "permission denied") || strings.Contains(msg, "access is denied"):
		return session.ErrPermissionDenied, false
	case strings.Contains(msg, "no such file") || strings.Contains(msg, "cannot find the path"):
		return session.ErrPathInvalid, false
	case strings.Contains(msg, "hash") || strings.Contains(msg, "checksum") || strings.Contains(msg, "pake"):
		return session.ErrChecksumMismatch, true
	case strings.Contains(msg, "dial") || strings.Contains(msg, "connection refused") ||
		strings.Contains(msg, "timeout") || strings.Contains(msg, "relay") ||
		strings.Contains(msg, "eof"):
		return session.ErrRelayUnavailable, true
	default:
		return session.ErrInternal, true
	}
}

func captureStderr(h *session.TransferHandle) func() {
	oldStderr := os.Stderr
	r, w, err := os.Pipe()
	if err != nil {
		return func() {}
	}
	os.Stderr = w
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer r.Close()
		buf := make([]byte, 4096)
		carry := ""
		for {
			n, readErr := r.Read(buf)
			if n > 0 {
				carry = scanNotices(carry+string(buf[:n]), h)
			}
			if readErr != nil {
				return
			}
		}
	}()
	return func() {
		w.Close()
		os.Stderr = oldStderr
		<-done
	}
}

func scanNotices(chunk string, h *session.TransferHandle) string {
	for {
		i := strings.IndexByte(chunk, '\n')
		if i < 0 {
			break
		}
		line := chunk[:i]
		if strings.Contains(line, "transfer interruption") || strings.Contains(line, "Retrying securely") {
			h.Emit(session.EventEnvelope{
				Type:    session.EventTransferStatus,
				Payload: session.StatusPayload{Notice: "reconnecting"},
			})
		}
		chunk = chunk[i+1:]
	}
	if len(chunk) > 4096 {
		return chunk[len(chunk)-512:]
	}
	return chunk
}

type progressSampler struct {
	handle   *session.TransferHandle
	client   *croc.Client
	stopOnce sync.Once
	done     chan struct{}
	stopped  chan struct{}
	lastSent int64
	lastAt   time.Time
}

func startProgressSampler(h *session.TransferHandle, c *croc.Client) *progressSampler {
	sm := &progressSampler{
		handle:  h,
		client:  c,
		done:    make(chan struct{}),
		stopped: make(chan struct{}),
		lastAt:  time.Now(),
	}
	go sm.run()
	return sm
}

func (sm *progressSampler) stop() {
	if sm == nil {
		return
	}
	sm.stopOnce.Do(func() { close(sm.done) })
	<-sm.stopped
}

func (sm *progressSampler) run() {
	defer close(sm.stopped)
	ticker := time.NewTicker(progressSampleInterval)
	defer ticker.Stop()
	for {
		select {
		case <-sm.done:
			return
		case <-ticker.C:
			sm.handle.Emit(sm.sample())
		}
	}
}

func (sm *progressSampler) sample() session.EventEnvelope {
	snap := sm.client.ProgressSnapshot()
	now := time.Now()
	elapsed := now.Sub(sm.lastAt).Seconds()
	var speed float64
	if elapsed > 0 && snap.TransferredSize >= sm.lastSent {
		speed = float64(snap.TransferredSize-sm.lastSent) / elapsed
	}
	sm.lastSent, sm.lastAt = snap.TransferredSize, now

	phase := "waiting"
	if sm.client.LifecycleSnapshot().ChannelSecured || snap.TransferredSize > 0 {
		phase = "transferring"
	}

	index := snap.CurrentFileIndex
	if snap.TotalFiles == 0 {
		index = 0
	}

	return session.EventEnvelope{
		Type: session.EventTransferProgress,
		Payload: session.ProgressPayload{
			Route:            "croc_code",
			Phase:            phase,
			TotalFiles:       snap.TotalFiles,
			CurrentFileIndex: index,
			CurrentFile:      snap.CurrentFile,
			BytesTransferred: snap.TransferredSize,
			BytesTotal:       snap.TotalSize,
			SpeedBytesPerSec: speed,
		},
	}
}
