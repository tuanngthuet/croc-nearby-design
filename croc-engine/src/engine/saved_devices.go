package engine

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/schollz/croc/v11/internal/enginesession"
	"github.com/schollz/croc/v11/src/croc"
	"github.com/schollz/croc/v11/src/discovery"
	"github.com/schollz/croc/v11/src/fcmpush"
	"github.com/schollz/croc/v11/src/publicrelay"
	"github.com/schollz/croc/v11/src/savedpeer"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"sync"
	"sync/atomic"
	"time"
)

type pushSender interface {
	Send(context.Context, string, string, map[string]string) error
}
type savedDeviceState struct {
	interfaces      discovery.InterfaceProvider
	lan             *savedLAN
	wg              sync.WaitGroup
	mu              sync.Mutex
	store           *savedpeer.Store
	ctx             context.Context
	cancel          context.CancelFunc
	wake            chan struct{}
	sender          pushSender
	config          fcmpush.Config
	lastConnected   string
	profileQueued   uint64
	receiverStarted bool
	lastError       string
	active          *savedActive
	jobs            map[string]*savedJob
	running         map[string]bool
	relays          []string
	handshakes      map[string]*savedHandshake
}
type savedJob struct {
	FirstSentAt   int64  `json:"first_sent_at,omitempty"`
	WaitStartedAt int64  `json:"wait_started_at,omitempty"`
	PeerReady     bool   `json:"peer_ready,omitempty"`
	FailureReason string `json:"failure_reason,omitempty"`
	SupersededBy  string `json:"superseded_by,omitempty"`
	CreatedAt     int64  `json:"created_at"`
	ReceivedAt    int64  `json:"received_at,omitempty"`

	PublishedDirectory string                          `json:"published_directory,omitempty"`
	PublishError       string                          `json:"publish_error,omitempty"`
	TransferID         string                          `json:"transfer_id,omitempty"`
	AttemptID          string                          `json:"attempt_id,omitempty"`
	Completion         *enginesession.CompletedPayload `json:"completion,omitempty"`
	Published          bool                            `json:"published"`
	Sources            map[string]string               `json:"sources,omitempty"`
	RequestID          string                          `json:"request_id"`
	PeerID             string                          `json:"peer_id"`
	Paths              []string                        `json:"paths"`
	Text               string                          `json:"text"`
	Notice             savedpeer.Notice                `json:"notice"`
	State              string                          `json:"state"`
	Directory          string                          `json:"directory,omitempty"`
	Incoming           bool                            `json:"incoming"`
}
type savedOffer struct {
	RequestID string `json:"request_id"`
	PeerID    string `json:"peer_id"`
	Name      string `json:"name"`
	Files     int    `json:"files"`
	Bytes     int64  `json:"bytes"`
	Expires   int64  `json:"expires"`
}
type savedActive struct {
	TransferID string `json:"transfer_id"`
	AttemptID  string `json:"attempt_id"`
	RequestID  string `json:"request_id"`
	Incoming   bool   `json:"incoming"`
	Directory  string `json:"directory"`
}

func (e *Engine) EnableSavedDevices(dir, name, binding string, k IdentityKeyring) error {
	e.saved.mu.Lock()
	defer e.saved.mu.Unlock()
	if e.saved.store != nil {
		return nil
	}
	s, err := savedpeer.Open(dir, name, savedpeer.Binding(binding), k)
	if err != nil {
		return err
	}
	e.saved.store = s
	e.saved.wake = make(chan struct{}, 1)
	e.saved.jobs = map[string]*savedJob{}
	e.saved.running = map[string]bool{}
	e.saved.handshakes = map[string]*savedHandshake{}
	for id, raw := range s.Jobs() {
		var j savedJob
		if json.Unmarshal(raw, &j) == nil {
			if j.State == "sent" || j.State == "delivered" {
				j.State = "completed"
			}
			if j.State == "starting" || j.State == "started" {
				j.State = "interrupted"
			}
			if (j.State == "offered" || j.State == "ready") && j.CreatedAt > 0 && time.Now().UnixMilli()-j.CreatedAt > 90000 {
				j.State = "failed"
				j.FailureReason = "offline"
				_ = s.DropPush(id + "/offered")
				_ = s.DropPush(id + "/ready")
			}
			e.saved.jobs[id] = &j
		}
	}
	for _, pending := range s.Pending() {
		if state := envelopeState(pending.Data); state == "delivered" || state == "receipt_ack" {
			_ = s.DropPush(pending.ID)
		}
	}
	e.saved.ctx, e.saved.cancel = context.WithCancel(context.Background())
	e.saved.wg.Add(1)
	go func() { defer e.saved.wg.Done(); e.savedLoop(e.saved.ctx) }()
	e.saved.wg.Add(1)
	go func() { defer e.saved.wg.Done(); e.runSavedLAN(e.saved.ctx) }()
	return nil
}
func (e *Engine) savedStore() *savedpeer.Store {
	e.saved.mu.Lock()
	defer e.saved.mu.Unlock()
	return e.saved.store
}
func (e *Engine) wakeSaved() {
	e.saved.mu.Lock()
	w := e.saved.wake
	e.saved.mu.Unlock()
	if w != nil {
		select {
		case w <- struct{}{}:
		default:
		}
	}
}
func (e *Engine) SavedDevicesStatus() map[string]any {
	s := e.savedStore()
	if s == nil {
		return map[string]any{"available": false}
	}
	id := s.Identity()
	peers := s.Views()
	e.saved.mu.Lock()
	defer e.saved.mu.Unlock()
	jobs := []map[string]any{}
	offers := []savedOffer{}
	var recovered *savedActive
	for _, j := range e.saved.jobs {
		if j.SupersededBy != "" {
			continue
		}
		created := j.CreatedAt
		if created == 0 {
			created = (j.Notice.Expires - 86400) * 1000
		}
		text := j.Text
		if j.Incoming && j.Completion != nil {
			text = j.Completion.TextContent
		}
		jobs = append(jobs, map[string]any{"request_id": j.RequestID, "peer_id": j.PeerID, "state": j.State, "expires": j.Notice.Expires, "incoming": j.Incoming, "published": j.Published, "created_at": created, "failure_reason": j.FailureReason, "received_at": j.ReceivedAt, "kind": j.Notice.Kind, "labels": j.Notice.Labels, "files": j.Notice.Files, "bytes": j.Notice.Bytes, "text": text, "directory": j.PublishedDirectory, "publish_error": j.PublishError, "transfer_id": j.TransferID, "attempt_id": j.AttemptID, "staging_directory": j.Directory})
		if j.Incoming && j.State == "offered" && j.Notice.Expires > time.Now().Unix() {
			offers = append(offers, savedOffer{j.RequestID, j.PeerID, j.Notice.Name, j.Notice.Files, j.Notice.Bytes, j.Notice.Expires})
		}
		if j.Incoming && (j.State == "received" || j.State == "completed" || j.State == "save_failed") && !j.Published && j.Completion != nil && (recovered == nil || j.RequestID < recovered.RequestID) {
			recovered = &savedActive{j.TransferID, j.AttemptID, j.RequestID, true, j.Directory}
		}
	}
	sort.Slice(jobs, func(i, j int) bool {
		if jobs[i]["created_at"].(int64) == jobs[j]["created_at"].(int64) {
			return jobs[i]["request_id"].(string) < jobs[j]["request_id"].(string)
		}
		return jobs[i]["created_at"].(int64) < jobs[j]["created_at"].(int64)
	})
	active := e.saved.active
	if active != nil {
		if j := e.saved.jobs[active.RequestID]; j == nil || j.State != "started" {
			active = nil
		}
	}
	return map[string]any{"available": true, "device_id": id.ID, "name": id.Name, "peers": peers, "offers": offers, "jobs": jobs, "active": active, "recovered": recovered, "error": e.saved.lastError, "fcm_configured": e.saved.sender != nil, "fcm_registered": id.Token != "", "last_connected_peer_id": e.saved.lastConnected, "firebase": e.saved.config.Public()}
}
func (e *Engine) configureSavedTransfer(opts *croc.Options, hID string) func() string {
	var confirmed atomic.Pointer[string]
	peerID := func() string {
		if value := confirmed.Load(); value != nil {
			return *value
		}
		return ""
	}
	s := e.savedStore()
	if s == nil {
		return peerID
	}
	id := s.Identity()
	opts.SavedIdentity = &id
	opts.OnSavedPair = func(stage string, r croc.SavedPairResult) error {
		err := s.SavePair(stage, r)
		if err == nil && stage == "confirmed" {
			id := r.Peer.Identity.ID
			confirmed.Store(&id)
			e.saved.mu.Lock()
			e.saved.lastConnected = r.Peer.Identity.ID
			e.saved.mu.Unlock()
			e.wakeSaved()
		}
		return err
	}
	opts.OnSavedPairError = func(error) {
		e.transfers.Bus().Emit(Event{Type: "saved_pair_incomplete", TransferID: hID, Payload: map[string]string{"message": "Tệp được giữ; kết nối thiết bị chưa được xác nhận."}})
	}
	return peerID
}
func (e *Engine) SavedConfigureFCM(cfg fcmpush.Config) error {
	e.saved.mu.Lock()
	e.saved.config = cfg
	ctx := e.saved.ctx
	e.saved.mu.Unlock()
	if cfg.ProjectID == "" {
		return nil
	}
	sender, err := fcmpush.NewSender(cfg)
	if err != nil {
		return err
	}
	e.saved.mu.Lock()
	e.saved.sender = sender
	start := runtime.GOOS != "android" && !e.saved.receiverStarted
	e.saved.receiverStarted = e.saved.receiverStarted || start
	e.saved.mu.Unlock()
	if start {
		go func() {
			for ctx.Err() == nil {
				err := fcmpush.Receive(ctx, cfg, e.savedStore(), func(token string) error { return e.SavedConfigure(token, "desktop") }, e.SavedReceivePush)
				if ctx.Err() != nil {
					return
				}
				e.saved.mu.Lock()
				if err != nil {
					e.saved.lastError = "Không kết nối được FCM receiver trên desktop"
				}
				e.saved.mu.Unlock()
				select {
				case <-ctx.Done():
					return
				case <-time.After(30 * time.Second):
				}
			}
		}()
	}
	e.wakeSaved()
	return nil
}
func (e *Engine) SavedConfigure(token, platform string) error {
	s := e.savedStore()
	if s == nil {
		return errors.New("saved-device store unavailable")
	}
	if token == "" {
		return nil
	}
	old := s.Identity()
	if old.Token == token {
		e.wakeSaved()
		return nil
	}
	if err := s.PushToken(token, platform); err != nil {
		return err
	}
	e.wakeSaved()
	return nil
}
func (e *Engine) newSavedNotice(p savedpeer.Peer, state, request string) savedpeer.Notice {
	local := e.savedStore().Identity()
	return savedpeer.Notice{Aliases: append([]string(nil), local.Aliases...), ProfileRevision: local.ProfileRevision, RequestID: request, PairID: p.PairID, From: local.ID, To: p.ID, State: state, Expires: time.Now().Add(90 * time.Second).Unix(), Name: local.Name, Token: local.Token, Platform: local.Platform}
}
func (e *Engine) queueSaved(p savedpeer.Peer, n savedpeer.Notice, retry bool) error {
	data, err := savedpeer.Packet(p, n)
	if err != nil {
		return err
	}
	until := n.Expires
	if !retry {
		until = 0
	}
	control := savedpeer.ControlFor(p)
	return e.savedStore().Queue(savedpeer.PendingPush{Control: &control, AwaitACK: retry, ID: n.RequestID + "/" + n.State, PairID: p.PairID, Token: p.Token, Platform: p.Platform, Data: data, Until: until})
}
func (e *Engine) SavedSend(ctx context.Context, id string, paths []string, text string) (string, error) {
	s := e.savedStore()
	if s == nil {
		return "", errors.New("saved-device store unavailable")
	}
	p, err := s.Peer(id)
	if err != nil {
		return "", err
	}
	if (len(paths) == 0) == (text == "") {
		return "", errors.New("choose files or text")
	}
	sources := map[string]string{}
	var total int64
	count := 0
	for _, path := range paths {
		if err := filepath.WalkDir(path, func(name string, d os.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if len(sources) >= 100000 {
				return errors.New("source tree too large")
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			if !info.IsDir() && !info.Mode().IsRegular() {
				return errors.New("invalid source")
			}
			sources[name] = fmt.Sprintf("%d/%d/%d", info.Size(), info.ModTime().UnixNano(), info.Mode())
			if info.Mode().IsRegular() {
				total += info.Size()
				count++
			}
			return nil
		}); err != nil {
			return "", err
		}
	}
	request := savedpeer.UUID()
	n := e.newSavedNotice(p, "offered", request)
	n.Files = count
	n.Bytes = total
	n.Kind = "file"
	for _, path := range paths {
		if len(n.Labels) < 4 {
			n.Labels = append(n.Labels, filepath.Base(path))
		}
	}
	if text != "" {
		n.Kind = "text"
		n.Bytes = int64(len(text))
		n.Files = 0
	}
	j := &savedJob{CreatedAt: time.Now().UnixMilli(), Sources: sources, RequestID: request, PeerID: p.ID, Paths: append([]string(nil), paths...), Text: text, Notice: n, State: "offered"}
	if err = s.SaveJob(request, j); err != nil {
		return "", err
	}
	e.saved.mu.Lock()
	e.saved.jobs[request] = j
	if h := e.saved.handshakes[p.PairID]; h != nil && h.failed {
		delete(e.saved.handshakes, p.PairID)
	}
	e.saved.mu.Unlock()
	if err = e.queueSaved(p, n, true); err != nil {
		return "", err
	}
	e.wakeSaved()
	return request, nil
}
func (e *Engine) SavedReply(ctx context.Context, request, directory string, accept bool) error {
	s := e.savedStore()
	e.saved.mu.Lock()
	j := e.saved.jobs[request]
	if j != nil {
		copy := *j
		j = &copy
	}
	e.saved.mu.Unlock()
	if j == nil || !j.Incoming || j.State != "offered" || j.Notice.Expires < time.Now().Unix() {
		return errors.New("offer no longer available")
	}
	p, err := s.Peer(j.PeerID)
	if err != nil {
		return err
	}
	state := "rejected"
	if accept {
		if !filepath.IsAbs(directory) {
			return errors.New("choose a receive directory")
		}
		if err = os.MkdirAll(directory, 0700); err != nil {
			return err
		}
		state = "ready"
	}
	n := e.newSavedNotice(p, state, request)
	n.Relay = j.Notice.Relay
	n.RoomStep = j.Notice.RoomStep
	n.Expires = j.Notice.Expires
	j.State = state
	j.Directory = directory
	if err = s.SaveJob(request, j); err != nil {
		return err
	}
	e.saved.mu.Lock()
	e.saved.jobs[request] = j
	e.saved.mu.Unlock()
	if err = e.queueSaved(p, n, accept); err != nil {
		return err
	}
	e.wakeSaved()
	return nil
}
func (e *Engine) SavedCancel(ctx context.Context, request string) error {
	e.saved.mu.Lock()
	j := e.saved.jobs[request]
	if j != nil {
		copy := *j
		j = &copy
	}
	e.saved.mu.Unlock()
	if j == nil || j.Incoming {
		return errors.New("unknown outgoing request")
	}
	p, err := e.savedStore().Peer(j.PeerID)
	if err != nil {
		return err
	}
	if j.TransferID != "" {
		e.Cancel(j.TransferID)
	}
	j.State = "cancelled"
	e.savedStore().SaveJob(request, j)
	e.saved.mu.Lock()
	e.saved.jobs[request] = j
	e.saved.mu.Unlock()
	e.savedStore().DropPush(request + "/offered")
	err = e.queueSaved(p, e.newSavedNotice(p, "cancelled", request), false)
	e.wakeSaved()
	return err
}
func (e *Engine) SavedForget(id string) error {
	s := e.savedStore()
	p, err := s.Peer(id)
	if err != nil {
		return err
	}
	n := e.newSavedNotice(p, "revoked", savedpeer.UUID())
	n.Expires = 0
	proof := make([]byte, 32)
	if _, err = rand.Read(proof); err != nil {
		return err
	}
	n.Proof = base64.RawURLEncoding.EncodeToString(proof)
	data, err := savedpeer.Packet(p, n)
	if err != nil {
		return err
	}
	digest := sha256.Sum256([]byte(n.Proof))
	control := savedpeer.ControlFor(p)
	pending := savedpeer.PendingPush{Control: &control, ID: n.RequestID + "/revoked", PairID: p.PairID, Token: p.Token, Platform: p.Platform, Data: data, ProofHash: hex.EncodeToString(digest[:])}
	if err = s.ForgetQueued(p.ID, pending); err != nil {
		return err
	}
	e.cancelSavedPair(p.PairID)
	e.wakeSaved()
	return nil
}
func (e *Engine) cancelSavedPair(pair string) {
	for _, pending := range e.savedStore().Pending() {
		var envelope savedpeer.Envelope
		_ = json.Unmarshal([]byte(pending.Data["croc"]), &envelope)
		if pending.PairID == pair && pending.ProofHash == "" && envelope.State != "revoke_ack" {
			e.savedStore().DropPush(pending.ID)
		}
	}

	e.saved.mu.Lock()
	var ids []string
	var changed []*savedJob
	for _, original := range e.saved.jobs {
		if original.Notice.PairID == pair {
			copy := *original
			j := &copy
			if j.TransferID != "" {
				ids = append(ids, j.TransferID)
			}
			j.State = "revoked"
			e.saved.jobs[j.RequestID] = j
			changed = append(changed, j)
		}
	}
	e.saved.mu.Unlock()
	for _, id := range ids {
		e.Cancel(id)
	}
	for _, j := range changed {
		e.savedStore().SaveJob(j.RequestID, j)
	}
}
func (e *Engine) savedReceiveControl(pair string, data map[string]string) error {
	raw := data["croc"]
	if len(raw) == 0 || len(raw) > 3500 {
		return errors.New("invalid Croc FCM message")
	}
	var env savedpeer.Envelope
	if json.Unmarshal([]byte(raw), &env) != nil {
		return errors.New("invalid Croc FCM envelope")
	}
	if env.PairID != pair {
		return errors.New("control session belongs to another pair")
	}
	s := e.savedStore()
	if s == nil {
		return errors.New("saved-device store unavailable")
	}
	local := s.Identity()
	if env.To != local.ID && !chatContains(local.Aliases, env.To) {
		return errors.New("FCM message for another device")
	}
	if env.State == "revoke_ack" {
		digest := sha256.Sum256([]byte(env.Proof))
		want := hex.EncodeToString(digest[:])
		for _, pending := range s.Pending() {
			if pending.PairID == env.PairID && pending.ProofHash != "" && pending.ID == env.RequestID+"/revoked" && hmac.Equal([]byte(want), []byte(pending.ProofHash)) {
				s.DropPush(pending.ID)
				return s.AckRevocation(env.PairID)
			}
		}
		return errors.New("unknown revocation acknowledgement")
	}
	p, err := s.Peer(env.From)
	if err != nil {
		p, err = s.PeerByPair(env.PairID)
	}
	if err != nil {
		if ack, ok := s.CachedRevokeACK(env.PairID); ok && env.State == "revoked" {
			s.Queue(ack)
			e.wakeSaved()
			return nil
		}
		return err
	}
	n, err := savedpeer.OpenNotice(p, env)
	if err != nil {
		return err
	}
	if n.From != p.ID && !chatContains(p.Aliases, n.From) && !chatContains(n.Aliases, p.ID) {
		return errors.New("FCM sender identity mismatch")
	}
	if n.ProfileRevision >= p.ProfileRevision {
		p, err = s.ApplyProfile(p, n.From, n.Name, n.Aliases, n.ProfileRevision)
		if err != nil {
			return err
		}
		if n.Token != "" {
			if err = s.PeerToken(p.ID, n.Token, n.Platform); err != nil {
				return err
			}
			p.Token = n.Token
			p.Platform = n.Platform
		}
	}
	if n.State == "token" {
		return nil
	}
	if n.State == "profile" {
		ack := e.newSavedNotice(p, "profile_ack", n.RequestID)
		ack.Expires = 0
		if err = e.queueSaved(p, ack, false); err != nil {
			return err
		}
		e.wakeSaved()
		return nil
	}
	if n.State == "profile_ack" {
		return s.DropPush(n.RequestID + "/profile")
	}
	if n.State == "delivered" || n.State == "receipt_ack" {
		return nil
	} // retired protocol notices are ignored
	if n.State == "revoked" {
		if len(n.Proof) != 43 {
			return errors.New("invalid revoke proof")
		}
		ack := savedpeer.Envelope{RequestID: n.RequestID, PairID: p.PairID, From: local.ID, To: p.ID, State: "revoke_ack", Proof: n.Proof}
		raw, _ := json.Marshal(ack)
		control := savedpeer.ControlFor(p)
		pending := savedpeer.PendingPush{Control: &control, ID: n.RequestID + "/revoke_ack", PairID: p.PairID, Token: p.Token, Platform: p.Platform, Data: map[string]string{"croc": string(raw)}}
		if err = s.RevokeReceived(p.PairID, pending); err != nil {
			return err
		}
		e.cancelSavedPair(p.PairID)
		e.wakeSaved()
		return nil
	}
	e.saved.mu.Lock()
	j := e.saved.jobs[n.RequestID]
	if j != nil {
		copy := *j
		j = &copy
	}
	e.saved.mu.Unlock()
	switch n.State {
	case "offered":
		if n.Expires < time.Now().Unix() {
			return errors.New("expired offer")
		}
		if j == nil {
			j = &savedJob{CreatedAt: time.Now().UnixMilli(), RequestID: n.RequestID, PeerID: p.ID, Notice: n, State: "offered", Incoming: true}
		} else if !j.Incoming || j.Notice.PairID != p.PairID {
			return errors.New("request collision")
		} else if j.State == "ready" || j.State == "started" {
			reply := e.newSavedNotice(p, "ready", j.RequestID)
			reply.Expires = j.Notice.Expires
			reply.Relay = j.Notice.Relay
			reply.RoomStep = j.Notice.RoomStep
			e.queueSaved(p, reply, true)
			return nil
		} else {
			return nil
		}
	case "ready":
		if j == nil || j.Incoming || j.Notice.PairID != p.PairID {
			return errors.New("unexpected ready")
		}
		if j.State != "offered" {
			return nil
		}
		if n.Relay != j.Notice.Relay || n.RoomStep != j.Notice.RoomStep {
			return errors.New("relay mismatch")
		}
		j.State = "ready"
		s.DropPush(j.RequestID + "/offered")
	case "rejected", "cancelled":
		if j == nil || j.Notice.PairID != p.PairID || j.State == "completed" || j.State == "revoked" {
			return nil
		}
		if (n.State == "cancelled" && !j.Incoming) || (n.State == "rejected" && j.Incoming) {
			return errors.New("invalid control direction")
		}
		j.State = n.State
		if j.TransferID != "" {
			e.Cancel(j.TransferID)
		}
		s.DropPush(j.RequestID + "/offered")
	case "completed", "failed":
		return nil
	default:
		return errors.New("unknown FCM control state")
	}
	if err = s.SaveJob(j.RequestID, j); err != nil {
		return err
	}
	e.saved.mu.Lock()
	e.saved.jobs[j.RequestID] = j
	e.saved.mu.Unlock()
	e.wakeSaved()
	return nil
}
func (e *Engine) savedLoop(ctx context.Context) {
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-e.saved.wake:
		}
		err := e.syncSaved(ctx)
		e.saved.mu.Lock()
		if err != nil {
			e.saved.lastError = err.Error()
		} else {
			e.saved.lastError = ""
		}
		e.saved.mu.Unlock()
	}
}
func (e *Engine) syncSaved(ctx context.Context) error {
	s := e.savedStore()
	e.expireSavedInvitations(time.Now())
	if err := e.queueChatProfile(); err != nil {
		return err
	}
	e.saved.mu.Lock()
	jobs := []*savedJob{}
	for _, j := range e.saved.jobs {
		copy := *j
		jobs = append(jobs, &copy)
	}
	e.saved.mu.Unlock()
	var last error
	{
		for _, pending := range s.Pending() {
			if pending.RetryAt > time.Now().Unix() {
				continue
			}
			if pending.Until > 0 && pending.Until < time.Now().Unix() {
				s.DropPush(pending.ID)
				continue
			}
			sent, err := e.sendSavedControl(pending)
			if !sent {
				if err != nil {
					last = err
				}
				continue
			}
			if err != nil {
				last = err
			}
			if err == nil && !pending.AwaitACK && pending.ProofHash == "" {
				s.DropPush(pending.ID)
			} else {
				pending.RetryAt = time.Now().Add(30 * time.Second).Unix()
				s.RetryPush(pending)
			}
		}
	}
	for _, j := range jobs {
		if j.Notice.Expires < time.Now().Unix() && (j.State == "offered" || j.State == "ready") {
			j.State = "expired"
			e.saved.mu.Lock()
			e.saved.jobs[j.RequestID] = j
			_ = s.SaveJob(j.RequestID, j)
			e.saved.mu.Unlock()
			continue
		}
		p, err := s.Peer(j.PeerID)
		if err != nil {
			continue
		}
		if j.Incoming && j.State == "offered" && p.Confirmed {
			directory := filepath.Join(s.ReceiveDirectory(), "chat-"+j.RequestID)
			if err = e.SavedReply(ctx, j.RequestID, directory, true); err != nil {
				last = err
			}
			continue
		}
		if j.State == "ready" {
			if err = e.startSavedJob(j, p); err != nil {
				last = err
			}
		}
	}
	return last
}
func (e *Engine) startSavedJob(j *savedJob, p savedpeer.Peer) error {
	s := e.savedStore()
	for path, want := range j.Sources {
		st, err := os.Lstat(path)
		if err != nil || fmt.Sprintf("%d/%d/%d", st.Size(), st.ModTime().UnixNano(), st.Mode()) != want {
			return errors.New("source changed; cancel and create a new request")
		}
	}
	if j.Notice.Relay < 0 || j.Notice.Relay >= len(e.savedRelays()) {
		return errors.New("relay is not in the public Croc pool")
	}
	resume := &croc.SavedResume{PeerAliases: append([]string(nil), p.Aliases...), Key: p.Key, PairID: p.PairID, OwnerID: p.OwnerID, PeerID: p.ID, PeerPublicKey: p.PublicKey, Room: savedpeer.Room(p, j.RequestID, j.Notice.RoomStep), RequestID: j.RequestID}
	relay := RelayOptions{Address: e.savedRelays()[j.Notice.Relay]}
	// Persist the one-shot request before a network worker can send records.
	e.saved.mu.Lock()
	live := e.saved.jobs[j.RequestID]
	if e.saved.running[j.RequestID] || live == nil || live.State != "ready" {
		e.saved.mu.Unlock()
		return nil
	}
	j.State = "starting"
	j.WaitStartedAt = time.Now().UnixMilli()
	if err := s.SaveJob(j.RequestID, j); err != nil {
		e.saved.mu.Unlock()
		return err
	}
	e.saved.running[j.RequestID] = true
	e.saved.jobs[j.RequestID] = j
	e.saved.mu.Unlock()
	var started StartedTransfer
	var failure *TransferError
	if j.Incoming {
		started, failure = e.ReceiveByCode(ReceiveRequest{Code: "saved-device-session", Directory: j.Directory, Relay: relay, resume: resume}, func(context.Context, Question) (bool, error) { return true, nil })
	} else {
		started, failure = e.SendByCode(SendRequest{Paths: j.Paths, Text: j.Text, Relay: relay, resume: resume})
	}
	if failure != nil {
		// The engine rejected startup before creating a transfer worker.
		e.saved.mu.Lock()
		if current := e.saved.jobs[j.RequestID]; current != nil {
			copy := *current
			j = &copy
		}
		if j.State == "starting" {
			j.State = "ready"
		}
		delete(e.saved.running, j.RequestID)
		e.saved.jobs[j.RequestID] = j
		e.saved.mu.Unlock()
		if err := s.SaveJob(j.RequestID, j); err != nil {
			return err
		}
		return fmt.Errorf("saved transfer: %s", failure.Message)
	}
	e.saved.mu.Lock()
	if current := e.saved.jobs[j.RequestID]; current != nil {
		copy := *current
		j = &copy
	}
	if j.State == "starting" {
		j.State = "started"
	}
	j.TransferID = started.TransferID
	j.AttemptID = started.AttemptID
	e.saved.jobs[j.RequestID] = j
	e.saved.active = &savedActive{started.TransferID, started.AttemptID, j.RequestID, j.Incoming, j.Directory}
	persistErr := s.SaveJob(j.RequestID, j)
	e.saved.mu.Unlock()
	if j.State == "cancelled" || j.State == "revoked" {
		e.Cancel(started.TransferID)
	}
	return persistErr
}
func (e *Engine) finishSavedJob(request string, ok bool) {
	if request == "" {
		return
	}
	s := e.savedStore()
	if s == nil {
		return
	}
	e.saved.mu.Lock()
	j := e.saved.jobs[request]
	if j != nil {
		copy := *j
		j = &copy
		if j.State != "revoked" && j.State != "cancelled" {
			if ok {
				if j.Incoming {
					if j.Published {
						j.State = "completed"
					} else {
						j.State = "received"
					}
					j.ReceivedAt = time.Now().UnixMilli()
				} else {
					j.State = "completed"
				}
			} else {
				j.State = "failed"
				if j.FailureReason == "" {
					j.FailureReason = "transfer_failed"
				}
			}

		}
		e.saved.jobs[request] = j
		s.SaveJob(request, j)
	}
	e.saved.mu.Unlock()
	if j == nil {
		return
	}
	s.DropPush(request + "/ready")
	s.DropPush(request + "/offered")
	if p, err := s.Peer(j.PeerID); err == nil && !j.Incoming && !ok {
		e.queueSaved(p, e.newSavedNotice(p, j.State, request), false)
		e.wakeSaved()
	}
}
func (e *Engine) SavedStoreForHost() *savedpeer.Store { return e.savedStore() }
func (e *Engine) WakeSavedDevices()                   { e.wakeSaved() }
func (e *Engine) savedCompleted(request string, result enginesession.CompletedPayload) {
	if request == "" {
		return
	}
	s := e.savedStore()
	if s == nil {
		return
	}
	e.saved.mu.Lock()
	defer e.saved.mu.Unlock()
	if j := e.saved.jobs[request]; j != nil {
		copy := *j
		copy.Completion = &result
		e.saved.jobs[request] = &copy
		s.SaveJob(request, &copy)
	}
}
func (e *Engine) SavedPublished(request string) error { return e.ChatPublished(request, "") }
func (e *Engine) SavedRestore(password string, data []byte) error {
	if e.TransferActive() {
		return errors.New("stop transfers before restoring a profile")
	}
	s := e.savedStore()
	if s == nil {
		return errors.New("saved-device store unavailable")
	}
	if err := s.Restore(password, data); err != nil {
		return err
	}
	e.saved.mu.Lock()
	e.saved.jobs = map[string]*savedJob{}
	e.saved.running = map[string]bool{}
	e.saved.active = nil
	e.saved.mu.Unlock()
	if s.Identity().Token != "" {
		for _, view := range s.Views() {
			if p, err := s.Peer(view.ID); err == nil && p.Token != "" {
				_ = e.queueSaved(p, e.newSavedNotice(p, "token", savedpeer.UUID()), false)
			}
		}
	}
	e.wakeSaved()
	return nil
}

func (e *Engine) SavedRecover(request string) error {
	e.saved.mu.Lock()
	defer e.saved.mu.Unlock()
	j := e.saved.jobs[request]
	if j == nil || !j.Incoming || j.Published || j.Completion == nil || j.State != "completed" && j.State != "received" && j.State != "save_failed" {
		return errors.New("completion unavailable")
	}
	e.transfers.Bus().Emit(Event{Type: enginesession.EventTransferCompleted, TransferID: j.TransferID, AttemptID: j.AttemptID, Payload: *j.Completion})
	return nil
}

func (e *Engine) savedRelays() []string {
	e.saved.mu.Lock()
	defer e.saved.mu.Unlock()
	if len(e.saved.relays) > 0 {
		return append([]string(nil), e.saved.relays...)
	}
	return publicrelay.Relays()
}
