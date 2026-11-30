package savedpeer

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// OSUUID is app-scoped and does not disclose the raw OS identifier.
func OSUUID(binding string) string {
	h := sha256.Sum256([]byte("croc/device-uuid/v1/" + binding))
	h[6] = h[6]&15 | 0x50
	h[8] = h[8]&63 | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", h[:4], h[4:6], h[6:8], h[8:10], h[10:16])
}
func containsID(ids []string, id string) bool {
	for _, v := range ids {
		if v == id {
			return true
		}
	}
	return false
}
func appendUnique(ids []string, id string) []string {
	if !containsID(ids, id) {
		ids = append(ids, id)
	}
	return ids
}
func nextProfileRevision(old uint64) uint64 {
	now := uint64(time.Now().UnixMilli())
	if now <= old {
		return old + 1
	}
	return now
}
func (s *Store) PeerByPair(pair string) (Peer, error) {
	s.mu.Lock()
	var id string
	for _, p := range s.state.Peers {
		if p.PairID == pair {
			id = p.ID
			break
		}
	}
	s.mu.Unlock()
	if id == "" {
		return Peer{}, errors.New("unknown pair")
	}
	return s.Peer(id)
}

// ApplyProfile is called only after authenticating a notice with the pair key.
func (s *Store) ApplyProfile(p Peer, id, name string, aliases []string, revision uint64) (Peer, error) {
	name = strings.TrimSpace(name)
	for _, alias := range aliases {
		if len(alias) != 36 {
			return p, errors.New("invalid prior UUID")
		}
	}
	if len(id) != 36 || len(aliases) > 8 || len(name) == 0 || len(name) > 192 || !utf8.ValidString(name) {
		return p, errors.New("invalid device profile")
	}
	if id != p.ID && !containsID(p.Aliases, id) && !containsID(aliases, p.ID) {
		return p, errors.New("device identity changed without prior identity")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	current, ok := s.state.Peers[p.ID]
	if !ok {
		return p, errors.New("unknown device")
	}
	if revision < current.ProfileRevision {
		return current, nil
	}
	if other, ok := s.state.Peers[id]; ok && other.PairID != p.PairID {
		return p, errors.New("device UUID collision")
	}
	if id != current.ID {
		delete(s.state.Peers, current.ID)
		current.Aliases = appendUnique(current.Aliases, current.ID)
		current.ID = id
	}
	for _, alias := range aliases {
		if len(alias) != 36 {
			return p, errors.New("invalid prior UUID")
		}
		current.Aliases = appendUnique(current.Aliases, alias)
	}
	current.Name = name
	current.ProfileRevision = revision
	s.state.Peers[id] = current
	return current, s.persist()
}
