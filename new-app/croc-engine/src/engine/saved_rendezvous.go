package engine

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/schollz/croc/v11/src/savedpeer"
	"path/filepath"
	"time"
)

const savedReplyTimeout = 30 * time.Second
const savedRoomTimeout = 40 * time.Second

type savedPath struct {
	initiator bool
	phase     int
	slot      int64
	replied   time.Time
	sent      time.Time
}
type savedHandshake struct {
	started    time.Time
	initiator  bool
	selected   string
	responded  bool
	signaledBy string
	connecting time.Time
	paths      map[string]*savedPath
	cancel     context.CancelFunc
	session    *savedpeer.ControlSession
	relay      string
	failed     bool
}

func (e *Engine) SavedReceiveDirectory(directory string) error {
	if !filepath.IsAbs(directory) {
		return errors.New("receive directory must be absolute")
	}
	return e.savedStore().SetReceiveDirectory(directory)
}
func newSavedHandshake(now time.Time) *savedHandshake {
	return &savedHandshake{started: now, paths: map[string]*savedPath{}}
}

// Push payloads are wake hints, never proof of identity or permission to write.
func (e *Engine) SavedReceivePush(data map[string]string) error {
	return e.receiveSavedStep(data, "fcm")
}
func (e *Engine) receiveSavedStep(data map[string]string, channel string) error {
	if len(data) != 2 || len(data["uuid"]) != 36 {
		return errors.New("invalid rendezvous wake hint")
	}
	step := data["step"]
	if step != "HELLO" && step != "READY" && step != "ACK" {
		return errors.New("invalid rendezvous step")
	}
	s := e.savedStore()
	if s == nil {
		return errors.New("saved-device store unavailable")
	}
	cred, err := s.ControlPeer(data["uuid"])
	if err != nil {
		return err
	}
	local := s.Identity().ID
	now := time.Now()
	e.saved.mu.Lock()
	h := e.saved.handshakes[cred.PairID]
	if h != nil && h.failed {
		h = nil
	}
	if h != nil && h.signaledBy != "" {
		e.saved.mu.Unlock()
		return nil
	}
	if h == nil {
		if step != "HELLO" {
			e.saved.mu.Unlock()
			return nil
		}
		h = newSavedHandshake(now)
		e.saved.handshakes[cred.PairID] = h
	}
	p := h.paths[channel]
	reply := ""
	switch step {
	case "HELLO":
		if h.initiator && local < cred.PeerID {
			if p == nil {
				p = &savedPath{initiator: true, phase: 1, slot: savedpeer.TimeSlot(now)}
				h.paths[channel] = p
			}
			if now.Sub(p.sent) >= time.Second {
				p.sent = now
				reply = "HELLO"
			}
			break
		}
		if h.initiator {
			h.initiator = false
			h.selected = ""
			h.paths = map[string]*savedPath{}
			p = nil
		}
		if p == nil || p.initiator {
			p = &savedPath{phase: 1, slot: savedpeer.TimeSlot(now)}
			h.paths[channel] = p
		}
		h.responded = true
		if now.Sub(p.replied) >= time.Second {
			p.replied = now
			p.phase = 2
			reply = "READY"
		}
	case "READY":
		if p == nil || !p.initiator || p.phase < 1 {
			e.saved.mu.Unlock()
			return nil
		}
		h.responded = true
		if h.selected != "" && h.selected != channel {
			e.saved.mu.Unlock()
			return nil
		}
		h.selected = channel
		if now.Sub(p.replied) >= time.Second {
			p.replied = now
			p.phase = 3
			reply = "ACK"
		}
	case "ACK":
		if p == nil || p.initiator || p.phase != 2 {
			e.saved.mu.Unlock()
			return nil
		}
		p.phase = 3
		h.responded = true
		e.startControlLocked(cred, h, p, channel)
	}
	e.saved.mu.Unlock()
	if reply != "" {
		e.queueSavedStep(cred, reply, channel, h, p)
	}
	return nil
}
func (e *Engine) queueSavedStep(cred savedpeer.ControlCredential, step, channel string, h *savedHandshake, p *savedPath) {
	e.saved.mu.Lock()
	if e.saved.ctx.Err() != nil {
		e.saved.mu.Unlock()
		return
	}
	e.saved.wg.Add(1)
	ctx := e.saved.ctx
	sender := e.saved.sender
	e.saved.mu.Unlock()
	go func() {
		defer e.saved.wg.Done()
		data := map[string]string{"uuid": e.savedStore().Identity().ID, "step": step}
		var err error
		if channel == "lan" {
			err = e.sendSavedLANStep(cred, data)
		} else {
			if sender == nil || cred.Token == "" {
				return
			}
			call, cancel := context.WithTimeout(ctx, 20*time.Second)
			defer cancel()
			err = sender.Send(call, cred.Token, cred.Platform, data)
		}
		if err == nil && step == "ACK" {
			e.saved.mu.Lock()
			if e.saved.handshakes[cred.PairID] == h && h.paths[channel] == p {
				e.startControlLocked(cred, h, p, channel)
			}
			e.saved.mu.Unlock()
		} else if err != nil && step == "ACK" {
			e.saved.mu.Lock()
			if e.saved.handshakes[cred.PairID] == h && h.selected == channel && h.signaledBy == "" {
				h.selected = ""
				p.phase = 1
			}
			e.saved.mu.Unlock()
		}
	}()
}
func (e *Engine) ensureSavedHandshake(cred savedpeer.ControlCredential) {
	now := time.Now()
	e.saved.mu.Lock()
	h := e.saved.handshakes[cred.PairID]
	if h == nil {
		h = newSavedHandshake(now)
		h.initiator = true
		e.saved.handshakes[cred.PairID] = h
	}
	if h.failed || h.signaledBy != "" || !h.initiator || h.selected != "" {
		e.saved.mu.Unlock()
		return
	}
	type launch struct {
		channel string
		p       *savedPath
	}
	var launchers []launch
	for _, channel := range []string{"fcm", "lan"} {
		if old := h.paths[channel]; old != nil {
			if old.phase == 1 && now.Sub(old.sent) >= 3*time.Second {
				old.sent = now
				launchers = append(launchers, launch{channel, old})
			}
			continue
		}
		if channel == "lan" && !e.savedLANAvailableLocked(cred.PeerID) {
			continue
		}
		if channel == "fcm" && (e.saved.sender == nil || cred.Token == "") {
			continue
		}
		p := &savedPath{initiator: true, phase: 1, slot: savedpeer.TimeSlot(now), sent: now}
		h.paths[channel] = p
		launchers = append(launchers, launch{channel, p})
	}
	e.saved.mu.Unlock()
	for _, v := range launchers {
		e.queueSavedStep(cred, "HELLO", v.channel, h, v.p)
	}
}

// The first completed invitation wakes one public-relay session. Neither
// notification channel selects the file transport; Croc owns that decision.
func (e *Engine) startControlLocked(cred savedpeer.ControlCredential, h *savedHandshake, p *savedPath, channel string) {
	if h.signaledBy != "" || e.saved.ctx.Err() != nil {
		return
	}
	h.signaledBy = channel
	h.connecting = time.Now()
	ctx, cancel := context.WithTimeout(e.saved.ctx, savedRoomTimeout)
	h.cancel = cancel
	e.saved.wg.Add(1)
	go func() {
		defer e.saved.wg.Done()
		defer cancel()
		local := e.savedStore().Identity().ID
		relays := e.savedRelays()
		slots := []int64{p.slot}
		if !p.initiator {
			slots = []int64{p.slot, p.slot - 1, p.slot + 1}
		}
		type result struct {
			s     *savedpeer.ControlSession
			relay string
			err   error
		}
		results := make(chan result, len(slots))
		for _, slot := range slots {
			go func(slot int64) {
				relay := relays[int(uint64(slot)%uint64(len(relays)))]
				s, err := savedpeer.OpenControl(ctx, relay, local, cred, slot, p.initiator)
				results <- result{s, relay, err}
			}(slot)
		}
		var winner *savedpeer.ControlSession
		winnerRelay := ""
		for range slots {
			r := <-results
			if r.err == nil && winner == nil {
				winner = r.s
				winnerRelay = r.relay
				cancel()
			} else if r.s != nil {
				r.s.Conn.Close()
			}
		}
		e.saved.mu.Lock()
		if e.saved.handshakes[cred.PairID] != h || e.saved.ctx.Err() != nil {
			e.saved.mu.Unlock()
			if winner != nil {
				winner.Conn.Close()
			}
			return
		}
		if winner == nil {
			e.saved.mu.Unlock()
			e.failSavedInvitation(cred.PairID, "room_timeout", h)
			return
		}
		h.session = winner
		h.relay = winnerRelay
		h.cancel = winner.Conn.Close
		e.saved.mu.Unlock()
		e.wakeSaved()
		e.readSavedControl(cred, h, winner)
	}()
}
func (e *Engine) readSavedControl(cred savedpeer.ControlCredential, h *savedHandshake, session *savedpeer.ControlSession) {
	defer session.Conn.Close()
	ctx, cancel := context.WithCancel(e.saved.ctx)
	defer cancel()
	stop := context.AfterFunc(ctx, session.Conn.Close)
	defer stop()
	go func() {
		t := time.NewTicker(15 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if session.Send(map[string]string{"ping": "1"}) != nil {
					session.Conn.Close()
					return
				}
			}
		}
	}()
	for {
		data, err := session.Receive()
		if err != nil {
			break
		}
		if data["ping"] == "1" && len(data) == 1 {
			continue
		}
		if err = e.savedReceiveControl(cred.PairID, data); err != nil {
			break
		}
	}
	e.saved.mu.Lock()
	if e.saved.handshakes[cred.PairID] == h {
		delete(e.saved.handshakes, cred.PairID)
	}
	e.saved.mu.Unlock()
	e.wakeSaved()
}
func (e *Engine) sendSavedControl(pending savedpeer.PendingPush) (bool, error) {
	cred := pending.Control
	if cred == nil {
		p, err := e.savedStore().PeerByPair(pending.PairID)
		if err != nil {
			return false, errors.New("old notice has no saved control credential")
		}
		c := savedpeer.ControlFor(p)
		cred = &c
	}
	e.saved.mu.Lock()
	h := e.saved.handshakes[pending.PairID]
	var session *savedpeer.ControlSession
	if h != nil {
		session = h.session
	}
	e.saved.mu.Unlock()
	if session == nil {
		e.ensureSavedHandshake(*cred)
		return false, nil
	}
	if envelopeState(pending.Data) == "offered" {
		peer, err := e.savedStore().PeerByPair(pending.PairID)
		if err != nil {
			return false, err
		}
		var env savedpeer.Envelope
		if err = json.Unmarshal([]byte(pending.Data["croc"]), &env); err != nil {
			return false, err
		}
		notice, err := savedpeer.OpenNotice(peer, env)
		if err != nil {
			return false, err
		}
		e.saved.mu.Lock()
		if old := e.saved.jobs[notice.RequestID]; old != nil {
			copy := *old
			if old.FirstSentAt == 0 {
				copy.Notice.RoomStep = savedpeer.TimeSlot(time.Now())
			}
			notice.RoomStep = copy.Notice.RoomStep
			e.saved.jobs[notice.RequestID] = &copy
			err = e.saved.store.SaveJob(notice.RequestID, &copy)
		}
		e.saved.mu.Unlock()
		if err != nil {
			return false, err
		}
		pending.Data, err = savedpeer.Packet(peer, notice)
		if err != nil {
			return false, err
		}
	}
	if err := session.Send(pending.Data); err != nil {
		session.Conn.Close()
		return false, err
	}
	if envelopeState(pending.Data) == "offered" {
		var env savedpeer.Envelope
		_ = json.Unmarshal([]byte(pending.Data["croc"]), &env)
		e.saved.mu.Lock()
		if old := e.saved.jobs[env.RequestID]; old != nil && old.FirstSentAt == 0 {
			c := *old
			c.FirstSentAt = time.Now().UnixMilli()
			e.saved.jobs[env.RequestID] = &c
			_ = e.saved.store.SaveJob(env.RequestID, &c)
		}
		e.saved.mu.Unlock()
	}
	return true, nil
}
func (e *Engine) expireSavedInvitations(now time.Time) {
	e.saved.mu.Lock()
	var failed []struct {
		pair, reason string
		expected     *savedHandshake
	}
	for pair, h := range e.saved.handshakes {
		if h.session != nil || h.failed {
			continue
		}
		reason := ""
		if h.signaledBy != "" && now.Sub(h.connecting) >= savedRoomTimeout {
			reason = "room_timeout"
		} else if h.signaledBy == "" && now.Sub(h.started) >= savedReplyTimeout {
			if h.responded {
				reason = "handshake_timeout"
			} else {
				reason = "offline"
			}
		}
		if reason != "" {
			failed = append(failed, struct {
				pair, reason string
				expected     *savedHandshake
			}{pair, reason, h})
		}
	}
	e.saved.mu.Unlock()
	for _, f := range failed {
		e.failSavedInvitation(f.pair, f.reason, f.expected)
	}
	e.expireSavedFileWaits(now)
}

func (e *Engine) savedPeerReady(request string) {
	e.saved.mu.Lock()
	defer e.saved.mu.Unlock()
	if old := e.saved.jobs[request]; old != nil && !old.PeerReady && (old.State == "starting" || old.State == "started") {
		c := *old
		c.PeerReady = true
		e.saved.jobs[request] = &c
		_ = e.saved.store.SaveJob(request, &c)
	}
}
func (e *Engine) expireSavedFileWaits(now time.Time) {
	e.saved.mu.Lock()
	var changed []*savedJob
	for id, j := range e.saved.jobs {
		reason := ""
		if !j.Incoming && j.State == "offered" && j.FirstSentAt > 0 && now.UnixMilli()-j.FirstSentAt >= savedReplyTimeout.Milliseconds() {
			reason = "offline"
		}
		if j.State == "started" && !j.PeerReady && j.WaitStartedAt > 0 && now.UnixMilli()-j.WaitStartedAt >= savedRoomTimeout.Milliseconds() {
			reason = "room_timeout"
		}
		if reason != "" {
			c := *j
			c.State = "failed"
			c.FailureReason = reason
			e.saved.jobs[id] = &c
			changed = append(changed, &c)
		}
	}
	e.saved.mu.Unlock()
	for _, j := range changed {
		_ = e.savedStore().SaveJob(j.RequestID, j)
		_ = e.savedStore().DropPush(j.RequestID + "/offered")
		_ = e.savedStore().DropPush(j.RequestID + "/ready")
		if j.TransferID != "" {
			e.Cancel(j.TransferID)
		}
	}
}
func (e *Engine) failSavedInvitation(pair, reason string, expected *savedHandshake) {
	s := e.savedStore()
	e.saved.mu.Lock()
	h := e.saved.handshakes[pair]
	if h != expected {
		e.saved.mu.Unlock()
		return
	}
	if h != nil && h.session != nil {
		e.saved.mu.Unlock()
		return
	}
	if h != nil && h.cancel != nil {
		h.cancel()
	}
	if h != nil {
		h.failed = true
	}
	var changed []*savedJob
	for id, j := range e.saved.jobs {
		if !j.Incoming && j.Notice.PairID == pair && (j.State == "offered" || j.State == "ready") {
			c := *j
			c.State = "failed"
			c.FailureReason = reason
			e.saved.jobs[id] = &c
			changed = append(changed, &c)
		}
	}
	e.saved.mu.Unlock()
	for _, j := range changed {
		s.SaveJob(j.RequestID, j)
		s.DropPush(j.RequestID + "/offered")
		s.DropPush(j.RequestID + "/ready")
	}
}
func (e *Engine) SavedRetry(ctx context.Context, request string) (string, error) {
	e.saved.mu.Lock()
	j := e.saved.jobs[request]
	if j == nil || j.Incoming || j.State != "failed" {
		e.saved.mu.Unlock()
		return "", errors.New("message is not retryable")
	}
	copy := *j
	e.saved.mu.Unlock()
	id, err := e.SavedSend(ctx, copy.PeerID, copy.Paths, copy.Text)
	if err != nil {
		return "", err
	}
	e.saved.mu.Lock()
	copy.SupersededBy = id
	e.saved.jobs[request] = &copy
	e.saved.mu.Unlock()
	if err = e.savedStore().SaveJob(request, &copy); err != nil {
		return "", err
	}
	return id, nil
}
