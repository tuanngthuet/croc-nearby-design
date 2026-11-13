package engine

import (
	"context"
	"errors"
	"github.com/schollz/croc/v11/internal/nearby"
	"github.com/schollz/croc/v11/src/codephrase"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/schollz/croc/v11/internal/enginesession"
	"github.com/schollz/croc/v11/src/croc"
)

const EventConsentRequested = "transfer.consent_requested"

type ConsentRequest struct {
	CodePhrase  string `json:"code_phrase,omitempty"`
	ID          string `json:"request_id"`
	Kind        string `json:"kind"`
	Name        string `json:"name,omitempty"`
	FilesCount  int    `json:"files_count"`
	FolderCount int    `json:"folder_count"`
	BytesTotal  int64  `json:"bytes_total"`
	SAS         string `json:"sas,omitempty"`
	CanTrust    bool   `json:"can_trust,omitempty"`
	KeyChanged  bool   `json:"key_changed,omitempty"`
	Text        bool   `json:"text,omitempty"`
	Media       bool   `json:"media,omitempty"`
}

type consentAnswer struct {
	code      string
	accept    bool
	trust     bool
	directory string
}

type prompts struct {
	mu       sync.Mutex
	serial   uint64
	id       string
	pending  chan consentAnswer
	canTrust bool
	kind     string
}

func (p *prompts) ask(ctx context.Context, h *enginesession.TransferHandle, q croc.Question) (bool, error) {
	request := ConsentRequest{Kind: "accept", Name: q.Name, FilesCount: len(q.Files), FolderCount: q.EmptyFolders}
	if q.Kind == croc.QuestionOverwrite {
		request.Kind = "overwrite"
	}
	for _, f := range q.Files {
		request.BytesTotal += f.Size
	}
	return p.askRequest(ctx, h, request)
}

func (p *prompts) askRequest(ctx context.Context, h *enginesession.TransferHandle, request ConsentRequest) (bool, error) {
	answer, err := p.askChoice(ctx, h, request)
	return answer.accept, err
}

func (p *prompts) askChoice(ctx context.Context, h *enginesession.TransferHandle, request ConsentRequest) (consentAnswer, error) {
	reply := make(chan consentAnswer, 1)
	p.mu.Lock()
	p.serial++
	request.ID = strconv.FormatUint(p.serial, 10)
	p.id, p.pending = request.ID, reply
	p.canTrust = request.CanTrust
	p.kind = request.Kind
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		p.id, p.pending = "", nil
		p.canTrust = false
		p.kind = ""
		p.mu.Unlock()
	}()

	h.Emit(Event{Type: EventConsentRequested, Payload: request})
	select {
	case <-ctx.Done():
		return consentAnswer{}, ctx.Err()
	case answer := <-reply:
		if err := ctx.Err(); err != nil {
			return consentAnswer{}, err
		}
		answer.trust = answer.accept && request.CanTrust && answer.trust
		return answer, nil
	}
}

// ReplyReceiveDirectory binds the selected local path to this exact file offer.
// A stale picker cannot redirect a different receive or an authentication prompt.
func (e *Engine) ReplyReceiveDirectory(id, directory string) bool {
	if !filepath.IsAbs(directory) {
		return false
	}
	return e.replyConsent(id, consentAnswer{accept: true, directory: filepath.Clean(directory)})
}

// ReplyConsent answers an outstanding question exactly once.
func (e *Engine) ReplyConsent(id string, accept bool) bool {
	return e.replyConsent(id, consentAnswer{accept: accept})
}

func (e *Engine) ReplyAndTrust(id string) bool {
	return e.replyConsent(id, consentAnswer{accept: true, trust: true})
}

func (e *Engine) replyConsent(id string, answer consentAnswer) bool {
	p := &e.prompts
	p.mu.Lock()
	defer p.mu.Unlock()
	if (p.kind == "pairing_input" && answer.accept && answer.code == "") || (answer.code != "" && p.kind != "pairing_input") || id != p.id || p.pending == nil || (answer.trust && !p.canTrust) ||
		(answer.directory != "" && p.kind != "receive_directory") ||
		(p.kind == "receive_directory" && answer.accept && answer.directory == "") {
		return false
	}
	p.pending <- answer
	p.pending = nil
	return true
}

// Pairing reuses the native Croc PAKE implementation; this prompt only collects
// the local secret. A boolean consent can never bypass entering that secret.
func (e *Engine) pairNearby(ctx context.Context, h *enginesession.TransferHandle, p nearby.Verification, code string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	if code != "" {
		// The creator only displays the secret. Authentication still waits for
		// the other device to supply it through the native Croc PAKE exchange.
		e.prompts.mu.Lock()
		e.prompts.serial++
		id := strconv.FormatUint(e.prompts.serial, 10)
		e.prompts.mu.Unlock()
		h.Emit(Event{Type: EventConsentRequested, Payload: ConsentRequest{
			ID: id, Kind: "pairing_display", Name: p.DisplayName, CodePhrase: code,
		}})
		return code, nil
	}
	answer, err := e.prompts.askChoice(ctx, h, ConsentRequest{Kind: "pairing_input", Name: p.DisplayName})
	if err != nil {
		return "", err
	}
	if !answer.accept {
		return "", errors.New("Croc pairing declined")
	}
	return answer.code, nil
}
func (e *Engine) ReplyPairingCode(id, code string) bool {
	code = strings.ToLower(strings.Join(strings.Fields(strings.ReplaceAll(code, "-", " ")), "-"))
	parts, err := codephrase.Parse(code)
	if err != nil || parts.Format != codephrase.FormatThreeWord {
		return false
	}
	return e.replyConsent(id, consentAnswer{accept: true, code: code})
}
