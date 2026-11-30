package engine

import (
	"path/filepath"
	"time"

	"github.com/schollz/croc/v11/internal/enginesession"
	"github.com/schollz/croc/v11/src/savedpeer"
)

// A code transfer learns the authenticated device identity only after payload
// verification. Record it in the conversation then; legacy Croc peers and
// pair-only/resumed sessions never acquire an extra chat message.
func (e *Engine) recordCodeChat(h *enginesession.TransferHandle, peer string, paths []string, text string, incoming bool, result *enginesession.CompletedPayload) {
	s := e.savedStore()
	if s == nil || peer == "" || result.PeerKind != "app_paired" {
		return
	}
	if _, err := s.Peer(peer); err != nil {
		return
	}
	request := savedpeer.UUID()
	notice := savedpeer.Notice{RequestID: request, Kind: "file", Files: result.FilesCount, Bytes: result.BytesTotal}
	for _, path := range paths {
		if len(notice.Labels) == 4 {
			break
		}
		notice.Labels = append(notice.Labels, filepath.Base(path))
	}
	if text != "" {
		notice.Kind = "text"
		notice.Files = 0
		notice.Labels = nil
	}
	result.SavedRequestID = request
	completion := *result
	now := time.Now().UnixMilli()
	j := &savedJob{RequestID: request, PeerID: peer, CreatedAt: now,
		TransferID: h.TransferID, AttemptID: h.AttemptID, Text: text, Notice: notice,
		Incoming: incoming, State: "completed", Published: !incoming, Completion: &completion}
	if incoming {
		j.State = "received"
		j.ReceivedAt = now
		j.Directory = result.DestinationDir
	}
	// Do not retain sender paths: this settled message cannot be retried as an
	// invitation. Received files follow the same publication/recovery path as chat.
	e.saved.mu.Lock()
	defer e.saved.mu.Unlock()
	if err := s.SaveJob(request, j); err != nil {
		result.SavedRequestID = ""
		e.saved.lastError = "Đã truyền tệp nhưng chưa lưu được vào hội thoại."
		return
	}
	e.saved.jobs[request] = j
}
