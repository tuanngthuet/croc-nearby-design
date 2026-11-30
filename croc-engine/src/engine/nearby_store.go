package engine

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"

	"github.com/schollz/croc/v11/internal/nearby"
	"github.com/schollz/croc/v11/src/receivefs"
)

// IdentityKeyring stores private Nearby identity material for one app profile.
// A missing key is reported as fs.ErrNotExist.
type IdentityKeyring interface {
	Load(context.Context) ([]byte, error)
	Save(context.Context, []byte) error
}

type TrustedPeer struct {
	Fingerprint string `json:"fingerprint"`
	Name        string `json:"name"`
}

type nearbyStore struct {
	mu      sync.Mutex
	dir     string
	keyring IdentityKeyring
	mode    string
	peers   map[string]string
}

func (s *nearbyStore) keyringMode() string {
	if provider, ok := s.keyring.(interface{ CredentialMode() string }); ok {
		return provider.CredentialMode()
	}
	return "secret_service"
}

func OpenWithNearbyStore(directory string, keyring IdentityKeyring) (*Engine, error) {
	if directory == "" || !filepath.IsAbs(directory) {
		return nil, errors.New("Nearby storage requires an absolute directory")
	}
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return nil, err
	}
	info, err := os.Lstat(directory)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || (runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0) {
		return nil, errors.New("Nearby storage directory must be private")
	}
	store := &nearbyStore{dir: directory, keyring: keyring, peers: make(map[string]string)}
	raw, err := readPrivate(filepath.Join(directory, "trusted-peers.json"))
	if err == nil {
		if err = json.Unmarshal(raw, &store.peers); err != nil || store.peers == nil || len(store.peers) > 512 {
			return nil, errors.New("invalid Nearby trusted peers")
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	e := New()
	e.nearby.store = store
	return e, nil
}

func (s *nearbyStore) identity(ctx context.Context) (nearby.Identity, error) {
	name := filepath.Join(s.dir, "identity.json")
	raw, err := readPrivate(name)
	if err == nil {
		if provider, ok := s.keyring.(interface{ MigratePrivateIdentity() bool }); ok && provider.MigratePrivateIdentity() {
			identity, decodeErr := nearby.DecodeIdentity(raw)
			if decodeErr != nil {
				return nearby.Identity{}, decodeErr
			}
			stored, loadErr := s.keyring.Load(ctx)
			if errors.Is(loadErr, fs.ErrNotExist) {
				if err := s.keyring.Save(ctx, raw); err != nil {
					return nearby.Identity{}, err
				}
			} else if loadErr != nil {
				return nearby.Identity{}, loadErr
			} else {
				protected, decodeErr := nearby.DecodeIdentity(stored)
				if decodeErr != nil || protected.Fingerprint != identity.Fingerprint {
					return nearby.Identity{}, errors.New("credential-store identity does not match the private file")
				}
			}
			if err := writePrivate(filepath.Join(s.dir, "keyring"), []byte(s.keyringMode()), true); err != nil {
				return nearby.Identity{}, err
			}
			if err := os.Remove(name); err != nil {
				return nearby.Identity{}, err
			}
			s.mode = s.keyringMode()
			return identity, nil
		}
		s.mode = "private_file"
		return nearby.DecodeIdentity(raw)
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return nearby.Identity{}, err
	}
	marker := filepath.Join(s.dir, "keyring")
	_, markerErr := readPrivate(marker)
	if markerErr != nil && !errors.Is(markerErr, fs.ErrNotExist) {
		return nearby.Identity{}, markerErr
	}
	var keyringMissing bool
	if s.keyring != nil {
		raw, err = s.keyring.Load(ctx)
		keyringMissing = errors.Is(err, fs.ErrNotExist)
		if err == nil {
			identity, err := nearby.DecodeIdentity(raw)
			if err != nil {
				return nearby.Identity{}, err
			}
			if err := writePrivate(marker, []byte("secret_service"), true); err != nil {
				return nearby.Identity{}, err
			}
			s.mode = s.keyringMode()
			return identity, nil
		}
	} else if markerErr == nil {
		return nearby.Identity{}, errors.New("Nearby identity requires the credential store")
	}
	if markerErr == nil {
		return nearby.Identity{}, errors.New("could not load Nearby identity from the credential store")
	}
	id, err := nearby.GenerateIdentity()
	if err != nil {
		return id, err
	}
	raw, err = id.Encode()
	if err != nil {
		return nearby.Identity{}, err
	}
	if keyringMissing {
		if err := s.keyring.Save(ctx, raw); err == nil {
			if err := writePrivate(marker, []byte("secret_service"), true); err != nil {
				return nearby.Identity{}, err
			}
			s.mode = s.keyringMode()
			return id, nil
		}
	}
	s.mode = "private_file"
	if err := writePrivate(name, raw, false); errors.Is(err, fs.ErrExist) {
		raw, err := readPrivate(name)
		if err != nil {
			return nearby.Identity{}, err
		}
		return nearby.DecodeIdentity(raw)
	} else if err != nil {
		return nearby.Identity{}, err
	}
	return id, nil
}

func readPrivate(name string) ([]byte, error) {
	info, err := os.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || (runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0) {
		return nil, errors.New("Nearby storage file must be private and regular")
	}
	file, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	actual, err := file.Stat()
	if err != nil || !os.SameFile(info, actual) {
		return nil, errors.New("Nearby storage file changed")
	}
	const maxSize = 256 << 10
	content, err := io.ReadAll(io.LimitReader(file, maxSize+1))
	if len(content) > maxSize {
		return nil, errors.New("Nearby storage file exceeds limit")
	}
	return content, err
}

func writePrivate(name string, data []byte, replace bool) error {
	stage, err := os.CreateTemp(filepath.Dir(name), ".nearby-")
	if err != nil {
		return err
	}
	defer os.Remove(stage.Name())
	_, writeErr := stage.Write(data)
	if err := errors.Join(writeErr, stage.Sync(), stage.Close()); err != nil {
		return err
	}
	if replace {
		return os.Rename(stage.Name(), name)
	}
	root, err := receivefs.OpenRoot(filepath.Dir(name))
	if err != nil {
		return err
	}
	defer root.Close()
	return root.PublishNew(filepath.Base(stage.Name()), filepath.Base(name))
}

func (s *nearbyStore) trusted(peer nearby.Verification) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, trusted := s.peers[peer.Fingerprint]
	return trusted
}

func (s *nearbyStore) changedKey(peer nearby.Verification) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for key, name := range s.peers {
		if key != peer.Fingerprint && name != "" && name == peer.DisplayName {
			return true
		}
	}
	return false
}

func (s *nearbyStore) update(peer TrustedPeer, forget bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !forget && len(s.peers) >= 512 {
		if _, exists := s.peers[peer.Fingerprint]; !exists {
			return errors.New("Nearby trusted peer list is full")
		}
	}
	previous, exists := s.peers[peer.Fingerprint]
	if forget {
		delete(s.peers, peer.Fingerprint)
	} else {
		s.peers[peer.Fingerprint] = peer.Name
	}
	data, err := json.Marshal(s.peers)
	if err == nil {
		err = writePrivate(filepath.Join(s.dir, "trusted-peers.json"), data, true)
	}
	if err != nil {
		if exists {
			s.peers[peer.Fingerprint] = previous
		} else {
			delete(s.peers, peer.Fingerprint)
		}
	}
	return err
}

func (e *Engine) TrustedNearbyPeers() []TrustedPeer {
	all := make([]TrustedPeer, 0)
	s := e.nearby.store
	if s == nil {
		return all
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for key, name := range s.peers {
		all = append(all, TrustedPeer{Fingerprint: key, Name: name})
	}
	slices.SortFunc(all, func(a, b TrustedPeer) int {
		return strings.Compare(a.Name+a.Fingerprint, b.Name+b.Fingerprint)
	})
	return all
}

func (e *Engine) ForgetNearbyPeer(fingerprint string) error {
	if e.nearby.store == nil {
		return errors.New("Nearby trust store is unavailable")
	}
	return e.nearby.store.update(TrustedPeer{Fingerprint: fingerprint}, true)
}

func (e *Engine) NearbyCredentialMode() string {
	e.nearby.mu.Lock()
	defer e.nearby.mu.Unlock()
	if e.nearby.store == nil {
		return "memory"
	}
	return e.nearby.store.mode
}
