package savedpeer

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"path/filepath"
	"sync"
	"time"

	"github.com/schollz/croc/v11/src/comm"
	"github.com/schollz/croc/v11/src/crypt"
	"github.com/schollz/croc/v11/src/models"
	"github.com/schollz/croc/v11/src/tcp"
)

// ControlCredential cannot decrypt files. It may outlive a forgotten file key
// only while delivering a revocation and its acknowledgement.
type ControlCredential struct {
	PairID   string   `json:"pair_id"`
	PeerID   string   `json:"peer_id"`
	Aliases  []string `json:"aliases,omitempty"`
	Key      []byte   `json:"key"`
	Token    string   `json:"token"`
	Platform string   `json:"platform"`
}

func ControlFor(p Peer) ControlCredential {
	h := hmac.New(sha256.New, p.Key)
	h.Write([]byte("croc/saved-peer/rendezvous-key/v1/" + p.PairID))
	return ControlCredential{p.PairID, p.ID, append([]string(nil), p.Aliases...), h.Sum(nil), p.Token, p.Platform}
}

const RendezvousStep = 30 * time.Second

func (s *Store) SetReceiveDirectory(directory string) error {
	if !filepath.IsAbs(directory) {
		return errors.New("receive directory must be absolute")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state.ReceiveDirectory = directory
	return s.persist()
}
func (s *Store) ReceiveDirectory() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state.ReceiveDirectory != "" {
		return s.state.ReceiveDirectory
	}
	return filepath.Join(s.dir, "received")
}

func TimeSlot(now time.Time) int64 { return now.Unix() / int64(RendezvousStep/time.Second) }

// TimeRoom uses TOTP's shared-secret/time-counter construction without decimal
// truncation: relay room names retain the complete 256-bit HMAC output.
func TimeRoom(c ControlCredential, slot int64) string {
	h := hmac.New(sha256.New, c.Key)
	h.Write([]byte("croc/saved-peer/time-room/v1/" + c.PairID + "/"))
	var counter [8]byte
	binary.BigEndian.PutUint64(counter[:], uint64(slot))
	h.Write(counter[:])
	return hex.EncodeToString(h.Sum(nil))
}

func (s *Store) ControlPeer(id string) (ControlCredential, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range s.state.Peers {
		if p.ID == id || containsID(p.Aliases, id) {
			return ControlFor(p), nil
		}
	}
	for _, rows := range []map[string]PendingPush{s.state.Outbox, s.state.RevokeACK} {
		for _, p := range rows {
			if p.Control != nil && (p.Control.PeerID == id || containsID(p.Control.Aliases, id)) {
				return *p.Control, nil
			}
		}
	}
	return ControlCredential{}, errors.New("unknown saved device")
}

type controlHello struct {
	Kind      string `json:"kind"`
	Pair      string `json:"pair"`
	From      string `json:"from"`
	Slot      int64  `json:"slot"`
	Challenge string `json:"challenge"`
	Reply     string `json:"reply,omitempty"`
}
type controlRecord struct {
	Sequence uint64            `json:"sequence"`
	From     string            `json:"from"`
	Data     map[string]string `json:"data"`
}
type ControlSession struct {
	Conn           *comm.Comm
	key            []byte
	local, remote  string
	mu             sync.Mutex
	sent, received uint64
}

func receiveControl(c *comm.Comm, until time.Time, key []byte, dst any) error {
	for {
		raw, err := c.ReceiveWithDeadlineLimit(until, 8192)
		if err != nil {
			return err
		}
		// Original Croc relays send waiting-room keepalives before pairing.
		if len(raw) == 1 && raw[0] == 1 {
			continue
		}
		raw, err = crypt.Decrypt(raw, key)
		if err != nil {
			return errors.New("saved control authentication failed")
		}
		return json.Unmarshal(raw, dst)
	}
}
func sendControl(c *comm.Comm, key []byte, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if len(raw) > 7000 {
		return errors.New("control record too large")
	}
	raw, err = crypt.Encrypt(raw, key)
	if err != nil {
		return err
	}
	return c.Send(raw)
}

func OpenControl(ctx context.Context, relay, local string, cred ControlCredential, slot int64, initiator bool) (*ControlSession, error) {
	if len(cred.Key) != 32 || len(cred.PairID) != 64 || len(local) != 36 {
		return nil, errors.New("invalid control credential")
	}
	c, _, _, _, err := tcp.ConnectToTCPServerControlContext(ctx, relay, models.DEFAULT_PASSPHRASE, TimeRoom(cred, slot), 12*time.Second)
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, c.Close)
	defer stop()
	ready := false
	defer func() {
		if !ready {
			c.Close()
		}
	}()
	until := time.Now().Add(40 * time.Second)
	if d, ok := ctx.Deadline(); ok && d.Before(until) {
		until = d
	}
	c.Connection().SetWriteDeadline(until)
	nonce := make([]byte, 32)
	if _, err = rand.Read(nonce); err != nil {
		return nil, err
	}
	ours := hex.EncodeToString(nonce)
	valid := func(h controlHello, kind string) bool {
		return h.Kind == kind && h.Pair == cred.PairID && h.Slot == slot && len(h.Challenge) == 64 && (h.From == cred.PeerID || containsID(cred.Aliases, h.From))
	}
	var first, second controlHello
	if initiator {
		first = controlHello{"hello", cred.PairID, local, slot, ours, ""}
		if err = sendControl(c, cred.Key, first); err == nil {
			err = receiveControl(c, until, cred.Key, &second)
		}
		if err != nil {
			return nil, err
		}
		if !valid(second, "ready") || second.Reply != ours {
			return nil, errors.New("invalid fresh control proof")
		}
		finish := controlHello{"ack", cred.PairID, local, slot, ours, second.Challenge}
		if err = sendControl(c, cred.Key, finish); err != nil {
			return nil, err
		}
	} else {
		if err = receiveControl(c, until, cred.Key, &first); err != nil {
			return nil, err
		}
		if !valid(first, "hello") {
			return nil, errors.New("invalid control hello")
		}
		second = controlHello{"ready", cred.PairID, local, slot, ours, first.Challenge}
		if err = sendControl(c, cred.Key, second); err != nil {
			return nil, err
		}
		var finish controlHello
		if err = receiveControl(c, until, cred.Key, &finish); err != nil {
			return nil, err
		}
		if !valid(finish, "ack") || finish.Challenge != first.Challenge || finish.Reply != ours {
			return nil, errors.New("invalid fresh control acknowledgement")
		}
	}
	h := hmac.New(sha256.New, cred.Key)
	h.Write([]byte("croc/control-session/v1/" + TimeRoom(cred, slot) + first.Challenge + second.Challenge))
	remote := first.From
	if initiator {
		remote = second.From
	}
	ready = true
	c.Connection().SetWriteDeadline(time.Time{})
	return &ControlSession{Conn: c, key: h.Sum(nil), local: local, remote: remote}, nil
}

func (s *ControlSession) Send(data map[string]string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sent++
	s.Conn.Connection().SetWriteDeadline(time.Now().Add(10 * time.Second))
	return sendControl(s.Conn, s.key, controlRecord{s.sent, s.local, data})
}
func (s *ControlSession) Receive() (map[string]string, error) {
	var r controlRecord
	if err := receiveControl(s.Conn, time.Now().Add(45*time.Second), s.key, &r); err != nil {
		return nil, err
	}
	if r.From != s.remote || r.Sequence != s.received+1 {
		return nil, errors.New("replayed control record")
	}
	s.received = r.Sequence
	return r.Data, nil
}
