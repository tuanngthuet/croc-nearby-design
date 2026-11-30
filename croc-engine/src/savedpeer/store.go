// Package savedpeer owns persistent Croc device identities, keys and revocation.
// The UI receives public View values only; key material never enters events.
package savedpeer

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/schollz/croc/v11/src/croc"
	"github.com/schollz/croc/v11/src/crypt"
	"golang.org/x/crypto/argon2"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

type Keyring interface {
	Load(context.Context) ([]byte, error)
	Save(context.Context, []byte) error
}
type Peer struct {
	Aliases         []string `json:"aliases,omitempty"`
	ProfileRevision uint64   `json:"profile_revision,omitempty"`
	Token           string   `json:"push_token,omitempty"`
	Platform        string   `json:"push_platform,omitempty"`
	ID              string   `json:"device_id"`
	Name            string   `json:"name"`
	PairID          string   `json:"pair_id"`
	OwnerID         string   `json:"owner_id"`
	PublicKey       []byte   `json:"public_key"`
	Key             []byte   `json:"key"`
	Confirmed       bool     `json:"confirmed"`
	AutoReceive     bool     `json:"auto_receive"`
	Directory       string   `json:"directory"`
	Linked          bool     `json:"linked"`
	Receipt         []byte   `json:"receipt"`
}
type View struct {
	Aliases     []string `json:"aliases,omitempty"`
	ID          string   `json:"device_id"`
	Name        string   `json:"name"`
	PairID      string   `json:"pair_id"`
	Confirmed   bool     `json:"confirmed"`
	AutoReceive bool     `json:"auto_receive"`
	Linked      bool     `json:"linked"`
}
type State struct {
	ReceiveDirectory string                     `json:"receive_directory,omitempty"`
	Aliases          []string                   `json:"aliases,omitempty"`
	ProfileRevision  uint64                     `json:"profile_revision,omitempty"`
	PushToken        string                     `json:"push_token,omitempty"`
	PushPlatform     string                     `json:"push_platform,omitempty"`
	FCMCredentials   json.RawMessage            `json:"fcm_credentials,omitempty"`
	Outbox           map[string]PendingPush     `json:"outbox,omitempty"`
	RevokeACK        map[string]PendingPush     `json:"revoke_ack,omitempty"`
	RevocationSynced map[string]bool            `json:"revocation_synced,omitempty"`
	Jobs             map[string]json.RawMessage `json:"jobs,omitempty"`
	Version          int                        `json:"version"`
	ID               string                     `json:"device_id"`
	Name             string                     `json:"name"`
	PrivateKey       []byte                     `json:"private_key"`
	Binding          string                     `json:"binding"`
	Peers            map[string]Peer            `json:"peers"`
	Revoked          map[string]bool            `json:"revoked"`
}
type Store struct {
	mu    sync.Mutex
	dir   string
	wrap  []byte
	state State
}

func UUID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	b[6] = b[6]&15 | 64
	b[8] = b[8]&63 | 128
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}
func validState(s State) error {
	if s.Version != 1 || len(s.ID) != 36 || len(s.PrivateKey) != 64 || s.Binding == "" || s.Peers == nil || s.Revoked == nil || len(s.Peers) > 512 {
		return errors.New("invalid saved-device profile")
	}
	for id, p := range s.Peers {
		if id != p.ID || len(id) != 36 || len(p.PairID) != 64 || len(p.Key) != 32 || len(p.PublicKey) != 32 {
			return errors.New("invalid saved peer")
		}
	}
	return nil
}
func Open(dir, name, binding string, k Keyring) (*Store, error) {
	if !filepath.IsAbs(dir) || binding == "" {
		return nil, errors.New("saved-device path/binding required")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("saved-device store must be a private directory")
	}
	if err := os.Chmod(dir, 0700); err != nil {
		return nil, err
	}
	for _, name := range []string{"state.enc", "wrapping.key"} {
		info, err := os.Lstat(filepath.Join(dir, name))
		if err == nil && (!info.Mode().IsRegular() || (runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0)) {
			return nil, errors.New("saved-device credentials must be private regular files")
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
	}
	s := &Store{dir: dir}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if k != nil {
		s.wrap, err = k.Load(ctx)
	} else {
		s.wrap, err = os.ReadFile(filepath.Join(dir, "wrapping.key"))
	}
	if errors.Is(err, fs.ErrNotExist) {
		s.wrap = make([]byte, 32)
		if _, err = rand.Read(s.wrap); err != nil {
			return nil, err
		}
		if k != nil {
			err = k.Save(ctx, s.wrap)
		} else {
			err = os.WriteFile(filepath.Join(dir, "wrapping.key"), s.wrap, 0600)
		}
	}
	if err != nil || len(s.wrap) != 32 {
		return nil, errors.New("cannot open saved-device credential store")
	}
	raw, err := os.ReadFile(filepath.Join(dir, "state.enc"))
	if errors.Is(err, fs.ErrNotExist) {
		_, priv, e := ed25519.GenerateKey(rand.Reader)
		if e != nil {
			return nil, e
		}
		s.state = State{Version: 1, ID: OSUUID(binding), ProfileRevision: uint64(time.Now().UnixMilli()), Name: name, PrivateKey: priv, Binding: binding, Peers: map[string]Peer{}, Revoked: map[string]bool{}}
		err = s.persist()
	} else if err == nil {
		var clear []byte
		clear, err = crypt.Decrypt(raw, s.wrap)
		if err == nil {
			err = json.Unmarshal(clear, &s.state)
		}
		if err == nil {
			err = validState(s.state)
		}
		if err == nil && s.state.Binding != binding {
			err = errors.New("saved-device profile belongs to another OS identity")
		}
	}
	if err == nil && s.state.ID != OSUUID(binding) {
		s.state.Aliases = appendUnique(s.state.Aliases, s.state.ID)
		s.state.ID = OSUUID(binding)
		s.state.ProfileRevision = nextProfileRevision(s.state.ProfileRevision)
		err = s.persist()
	}
	return s, err
}
func (s *Store) persist() error {
	raw, err := json.Marshal(s.state)
	if err != nil {
		return err
	}
	sealed, err := crypt.Encrypt(raw, s.wrap)
	if err != nil {
		return err
	}
	p := filepath.Join(s.dir, "state.enc")
	f, err := os.CreateTemp(s.dir, ".state-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = f.Chmod(0600); err == nil {
		_, err = f.Write(sealed)
	}
	if err == nil {
		err = f.Sync()
	}
	err = errors.Join(err, f.Close())
	if err != nil {
		return err
	}
	if err := os.Rename(f.Name(), p); err != nil {
		return err
	}
	directory, err := os.Open(s.dir)
	if err != nil {
		return err
	}
	if runtime.GOOS == "windows" {
		return directory.Close()
	}
	return errors.Join(directory.Sync(), directory.Close())
}
func (s *Store) Identity() croc.SavedIdentity {
	s.mu.Lock()
	defer s.mu.Unlock()
	priv := ed25519.PrivateKey(append([]byte(nil), s.state.PrivateKey...))
	return croc.SavedIdentity{Aliases: append([]string(nil), s.state.Aliases...), ProfileRevision: s.state.ProfileRevision, Token: s.state.PushToken, Platform: s.state.PushPlatform, ID: s.state.ID, Name: s.state.Name, PublicKey: priv.Public().(ed25519.PublicKey), PrivateKey: priv}
}
func (s *Store) Rename(name string) error {
	name = strings.TrimSpace(name)
	if len(name) == 0 || len(name) > 192 || !utf8.ValidString(name) {
		return errors.New("invalid device name")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state.Name == name {
		return nil
	}
	s.state.Name = name
	s.state.ProfileRevision = nextProfileRevision(s.state.ProfileRevision)
	return s.persist()
}
func (s *Store) SavePair(stage string, r croc.SavedPairResult) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := r.Peer.Validate(); err != nil {
		return err
	}
	if len(r.Key) != 32 {
		return errors.New("invalid peer key")
	}
	id := r.Peer.Identity.ID
	for oldID, old := range s.state.Peers {
		if oldID != id && containsID(r.Peer.Identity.Aliases, oldID) && ed25519.PublicKey(old.PublicKey).Equal(ed25519.PublicKey(r.Peer.Identity.PublicKey)) {
			delete(s.state.Peers, oldID)
			old.Aliases = appendUnique(old.Aliases, oldID)
			old.ID = id
			s.state.Peers[id] = old
			break
		}
	}
	if old, ok := s.state.Peers[id]; ok && old.Confirmed {
		if !ed25519.PublicKey(old.PublicKey).Equal(ed25519.PublicKey(r.Peer.Identity.PublicKey)) {
			return errors.New("saved-device identity changed")
		}
		if r.Peer.Identity.ProfileRevision >= old.ProfileRevision {
			old.Name = r.Peer.Identity.Name
			old.ProfileRevision = r.Peer.Identity.ProfileRevision
		}
		for _, alias := range r.Peer.Identity.Aliases {
			old.Aliases = appendUnique(old.Aliases, alias)
		}
		s.state.Peers[id] = old
		if r.Peer.Identity.Token != "" {
			old.Token = r.Peer.Identity.Token
			old.Platform = r.Peer.Identity.Platform
			old.Linked = true
			s.state.Peers[id] = old
			return s.persist()
		}
		return nil
	}
	if s.state.Revoked[r.Peer.PairID] {
		return errors.New("pair has been revoked")
	}
	if len(s.state.Peers) >= 512 {
		return errors.New("saved-device list is full")
	}
	p := Peer{Aliases: append([]string(nil), r.Peer.Identity.Aliases...), ProfileRevision: r.Peer.Identity.ProfileRevision, Token: r.Peer.Identity.Token, Platform: r.Peer.Identity.Platform, Linked: r.Peer.Identity.Token != "", ID: id, Name: r.Peer.Identity.Name, PairID: r.Peer.PairID, OwnerID: r.Peer.OwnerID, PublicKey: append([]byte(nil), r.Peer.Identity.PublicKey...), Key: append([]byte(nil), r.Key...), Confirmed: stage == "confirmed"}
	receipt, _ := json.Marshal(map[string]string{"pair_id": p.PairID, "a": s.state.ID, "b": p.ID})
	p.Receipt = ed25519.Sign(s.state.PrivateKey, receipt)
	s.state.Peers[id] = p
	return s.persist()
}
func (s *Store) Views() []View {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]View, 0, len(s.state.Peers))
	for _, p := range s.state.Peers {
		out = append(out, View{Aliases: append([]string(nil), p.Aliases...), ID: p.ID, Name: p.Name, PairID: p.PairID, Confirmed: p.Confirmed, AutoReceive: p.AutoReceive, Linked: p.Linked})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}
func (s *Store) Peer(id string) (Peer, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.state.Peers[id]
	if !ok {
		for _, candidate := range s.state.Peers {
			if containsID(candidate.Aliases, id) {
				p = candidate
				ok = true
				break
			}
		}
	}
	if !ok || !p.Confirmed || s.state.Revoked[p.PairID] {
		return Peer{}, errors.New("saved device is not paired")
	}
	p.Aliases = append([]string(nil), p.Aliases...)
	p.Key = append([]byte(nil), p.Key...)
	p.PublicKey = append([]byte(nil), p.PublicKey...)
	return p, nil
}
func (s *Store) Forget(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p, ok := s.state.Peers[id]; ok {
		s.state.Revoked[p.PairID] = true
		delete(s.state.Peers, id)
	}
	return s.persist()
}
func (s *Store) Policy(id string, auto bool, directory string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.state.Peers[id]
	if !ok {
		return errors.New("unknown peer")
	}
	if auto && !filepath.IsAbs(directory) {
		return errors.New("choose a receive directory first")
	}
	p.AutoReceive = auto
	p.Directory = directory
	s.state.Peers[id] = p
	return s.persist()
}
func (s *Store) Backup(password string) ([]byte, error) {
	if len(password) < 10 {
		return nil, errors.New("backup password must contain at least 10 characters")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	key := argon2.IDKey([]byte(password), salt, 3, 64*1024, 1, 32)
	raw, _ := json.Marshal(s.state)
	sealed, err := crypt.Encrypt(raw, key)
	if err != nil {
		return nil, err
	}
	return append(append([]byte("CROCPEER1"), salt...), sealed...), nil
}
func (s *Store) Restore(password string, data []byte) error {
	if len(data) < 53 || len(data) > 4<<20 || string(data[:9]) != "CROCPEER1" {
		return errors.New("invalid saved-device backup")
	}
	key := argon2.IDKey([]byte(password), data[9:25], 3, 64*1024, 1, 32)
	raw, err := crypt.Decrypt(data[25:], key)
	if err != nil {
		return errors.New("wrong password or damaged backup")
	}
	var state State
	if err = json.Unmarshal(raw, &state); err != nil {
		return err
	}
	if err = validState(state); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if state.Binding != s.state.Binding {
		return errors.New("backup belongs to another machine/user")
	}
	for id, p := range state.Peers {
		p.Linked = p.Token != ""
		p.AutoReceive = false
		p.Directory = ""
		state.Peers[id] = p
	}
	for pair := range s.state.Revoked {
		state.Revoked[pair] = true
		for id, p := range state.Peers {
			if p.PairID == pair {
				delete(state.Peers, id)
			}
		}
	}
	canonical := OSUUID(s.state.Binding)
	if state.ID != canonical {
		state.Aliases = appendUnique(state.Aliases, state.ID)
		state.ID = canonical
		state.ProfileRevision = nextProfileRevision(state.ProfileRevision)
	}
	for _, alias := range s.state.Aliases {
		state.Aliases = appendUnique(state.Aliases, alias)
	}
	state.Jobs = nil
	state.Outbox = map[string]PendingPush{}
	for id, pending := range s.state.Outbox {
		if pending.ProofHash != "" {
			state.Outbox[id] = pending
		}
	}
	state.RevokeACK = s.state.RevokeACK
	state.FCMCredentials = s.state.FCMCredentials
	state.PushToken = s.state.PushToken
	state.PushPlatform = s.state.PushPlatform
	old := s.state
	s.state = state
	if err = s.persist(); err != nil {
		s.state = old
	}
	return err
}
func Binding(value string) string {
	d := sha256.Sum256([]byte("croc/saved-device/os-binding/v1/" + value))
	return hex.EncodeToString(d[:])
}

func (s *Store) SaveJob(id string, job any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state.Jobs == nil {
		s.state.Jobs = map[string]json.RawMessage{}
	}
	if job == nil {
		delete(s.state.Jobs, id)
	} else {
		if len(s.state.Jobs) >= 1000 && s.state.Jobs[id] == nil {
			return errors.New("saved-device queue is full")
		}
		raw, err := json.Marshal(job)
		if err != nil {
			return err
		}
		s.state.Jobs[id] = raw
	}
	return s.persist()
}
func (s *Store) Jobs() map[string]json.RawMessage {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]json.RawMessage{}
	for id, raw := range s.state.Jobs {
		out[id] = append([]byte(nil), raw...)
	}
	return out
}

func (s *Store) AckRevocation(pair string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state.RevocationSynced == nil {
		s.state.RevocationSynced = map[string]bool{}
	}
	s.state.RevocationSynced[pair] = true
	return s.persist()
}
