package savedpeer

import (
	"context"
	"encoding/json"
	"errors"
	fcmrecv "github.com/cpz/firebase_recv"
)

type PendingPush struct {
	Control   *ControlCredential `json:"control,omitempty"`
	AwaitACK  bool               `json:"await_ack,omitempty"`
	ID        string             `json:"id"`
	PairID    string             `json:"pair_id"`
	Token     string             `json:"token"`
	Platform  string             `json:"platform"`
	Data      map[string]string  `json:"data"`
	ProofHash string             `json:"proof_hash,omitempty"`
	RetryAt   int64              `json:"retry_at"`
	Until     int64              `json:"until,omitempty"`
}

func (s *Store) PushToken(token, platform string) error {
	if len(token) > 2048 || (platform != "android" && platform != "desktop") {
		return errors.New("invalid FCM registration")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state.PushToken != token {
		s.state.ProfileRevision = nextProfileRevision(s.state.ProfileRevision)
	}
	s.state.PushToken = token
	s.state.PushPlatform = platform
	return s.persist()
}
func (s *Store) PeerToken(id, token, platform string) error {
	if token == "" || len(token) > 2048 || (platform != "android" && platform != "desktop") {
		return errors.New("invalid peer FCM registration")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.state.Peers[id]
	if !ok {
		return errors.New("unknown peer")
	}
	p.Token = token
	p.Platform = platform
	p.Linked = true
	s.state.Peers[id] = p
	for key, pending := range s.state.Outbox {
		if pending.PairID == p.PairID {
			pending.Token = token
			pending.Platform = platform
			s.state.Outbox[key] = pending
		}
	}
	return s.persist()
}
func (s *Store) Queue(push PendingPush) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state.Outbox == nil {
		s.state.Outbox = map[string]PendingPush{}
	}
	if len(s.state.Outbox) >= 200 {
		if _, ok := s.state.Outbox[push.ID]; !ok {
			return errors.New("FCM queue full")
		}
	}
	s.state.Outbox[push.ID] = push
	return s.persist()
}
func (s *Store) Pending() []PendingPush {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]PendingPush, 0, len(s.state.Outbox))
	for _, p := range s.state.Outbox {
		out = append(out, p)
	}
	return out
}
func (s *Store) DropPush(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.state.Outbox, id)
	return s.persist()
}

// ForgetQueued removes the file key and commits its encrypted revoke notice atomically.
func (s *Store) ForgetQueued(id string, push PendingPush) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state.Outbox == nil {
		s.state.Outbox = map[string]PendingPush{}
	}
	s.state.Outbox[push.ID] = push
	if p, ok := s.state.Peers[id]; ok {
		s.state.Revoked[p.PairID] = true
		delete(s.state.Peers, id)
	}
	return s.persist()
}
func (s *Store) RevokeReceived(pair string, ack PendingPush) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state.RevokeACK == nil {
		s.state.RevokeACK = map[string]PendingPush{}
	}
	if s.state.Outbox == nil {
		s.state.Outbox = map[string]PendingPush{}
	}
	s.state.RevokeACK[pair] = ack
	s.state.Outbox[ack.ID] = ack
	s.state.Revoked[pair] = true
	for id, p := range s.state.Peers {
		if p.PairID == pair {
			delete(s.state.Peers, id)
		}
	}
	return s.persist()
}
func (s *Store) CachedRevokeACK(pair string) (PendingPush, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.state.RevokeACK[pair]
	return p, ok
}

// The desktop receiver's registration and MCS resume IDs share the encrypted profile.
func (s *Store) Load(ctx context.Context) (*fcmrecv.Credentials, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.state.FCMCredentials) == 0 {
		return nil, nil
	}
	var c fcmrecv.Credentials
	err := json.Unmarshal(s.state.FCMCredentials, &c)
	return &c, err
}
func (s *Store) Save(ctx context.Context, c *fcmrecv.Credentials) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	raw, err := json.Marshal(c)
	if err != nil {
		return err
	}
	s.state.FCMCredentials = raw
	return s.persist()
}

// RetryPush cannot resurrect a notice concurrently acknowledged or cancelled.
func (s *Store) RetryPush(push PendingPush) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.state.Outbox[push.ID]; ok {
		s.state.Outbox[push.ID] = push
		return s.persist()
	}
	return nil
}
