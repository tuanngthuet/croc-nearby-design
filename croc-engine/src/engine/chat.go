package engine

import (
	"encoding/json"
	"errors"
	"github.com/schollz/croc/v11/src/savedpeer"
	"os"
	"path/filepath"
	"time"
)

func chatContains(ids []string, id string) bool {
	for _, v := range ids {
		if v == id {
			return true
		}
	}
	return false
}
func (e *Engine) SavedRename(name string) error {
	s := e.savedStore()
	if s == nil {
		return errors.New("saved-device store unavailable")
	}
	if err := s.Rename(name); err != nil {
		return err
	}
	e.wakeSaved()
	return nil
}
func (e *Engine) queueChatProfile() error {
	s := e.savedStore()
	local := s.Identity()
	e.saved.mu.Lock()
	queued := e.saved.profileQueued
	e.saved.mu.Unlock()
	if queued == local.ProfileRevision {
		return nil
	}
	for _, view := range s.Views() {
		p, err := s.Peer(view.ID)
		if err != nil {
			continue
		}
		// Supersede stale profile updates; never deliver an older name after a newer one.
		for _, push := range s.Pending() {
			if push.PairID == p.PairID {
				if envelopeState(push.Data) == "profile" {
					s.DropPush(push.ID)
				}
			}
		}
		n := e.newSavedNotice(p, "profile", savedpeer.UUID())
		n.Expires = 0
		if err = e.queueSaved(p, n, true); err != nil {
			return err
		}
	}
	e.saved.mu.Lock()
	e.saved.profileQueued = local.ProfileRevision
	e.saved.mu.Unlock()
	return nil
}
func (e *Engine) ChatPublished(request, directory string) error {
	s := e.savedStore()
	if s == nil {
		return errors.New("saved-device store unavailable")
	}
	e.saved.mu.Lock()
	j := e.saved.jobs[request]
	if j == nil || !j.Incoming || j.Completion == nil {
		e.saved.mu.Unlock()
		return errors.New("verified receive unavailable")
	}
	copy := *j
	copy.Published = true
	copy.PublishedDirectory = directory
	copy.PublishError = ""
	copy.State = "completed"
	if copy.ReceivedAt == 0 {
		copy.ReceivedAt = time.Now().UnixMilli()
	}
	e.saved.jobs[request] = &copy
	err := s.SaveJob(request, &copy)
	e.saved.mu.Unlock()
	if err != nil {
		return err
	}
	e.wakeSaved()
	return nil
}
func (e *Engine) ChatPublicationFailed(request, message string) error {
	s := e.savedStore()
	e.saved.mu.Lock()
	defer e.saved.mu.Unlock()
	j := e.saved.jobs[request]
	if j == nil || !j.Incoming {
		return errors.New("unknown received message")
	}
	copy := *j
	copy.State = "save_failed"
	copy.PublishError = message
	e.saved.jobs[request] = &copy
	return s.SaveJob(request, &copy)
}
func envelopeState(data map[string]string) string {
	var env savedpeer.Envelope
	_ = json.Unmarshal([]byte(data["croc"]), &env)
	return env.State
}

// SavedPair uses the original Croc PAKE/control channel with an empty manifest.
// No user file or dummy attachment is created or transferred.
func (e *Engine) SavedPair(code string) (StartedTransfer, *TransferError) {
	if e.savedStore() == nil {
		return StartedTransfer{}, invalidArgument("Kho thiết bị chưa sẵn sàng")
	}
	relay := RelayOptions{RelayOnly: true}
	if code == "" {
		return e.SendByCode(SendRequest{pairOnly: true, Relay: relay})
	}
	directory := filepath.Join(os.TempDir(), "croc-connect-"+savedpeer.UUID())
	return e.ReceiveByCode(ReceiveRequest{pairOnly: true, Code: code, Directory: directory, Relay: relay}, nil)
}
