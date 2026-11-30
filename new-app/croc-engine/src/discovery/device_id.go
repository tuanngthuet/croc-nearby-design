package discovery

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
)

func validDeviceID(id string) bool {
	if len(id) != 36 || id[8] != '-' || id[13] != '-' || id[18] != '-' || id[23] != '-' || id != strings.ToLower(id) {
		return false
	}
	raw, err := hex.DecodeString(strings.ReplaceAll(id, "-", ""))
	return err == nil && len(raw) == 16
}

func deviceToken(id string) string {
	hash := sha256.Sum256([]byte("croc/discovery/device/v1/" + id))
	return hex.EncodeToString(hash[:8])
}

// SetDeviceID sets a stable public UUID before starting discovery. Its compact
// marker fits legacy BLE advertisements and merges LAN/BLE without a GATT probe.
// Neither identifier authenticates a peer; each connection still runs PAKE.
func (s *Service) SetDeviceID(id string) error {
	if !validDeviceID(id) {
		return errors.New("invalid discovery device UUID")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.deviceID = id
	s.discoveryToken = deviceToken(id)
	return nil
}
