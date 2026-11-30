package engine

import (
	"crypto/sha256"
	"encoding/hex"
)

// NearbyDeviceID derives a public UUID from the persisted Nearby identity. It
// survives discovery restarts, renames, address changes and ordinary app updates.
func (e *Engine) NearbyDeviceID() (string, error) {
	identity, err := e.nearby.deviceIdentity()
	if err != nil {
		return "", err
	}
	hash := sha256.Sum256([]byte("croc/nearby/device-uuid/v1/" + identity.Fingerprint))
	hash[6] = hash[6]&0x0f | 0x80 // UUID version 8: application-defined identifier.
	hash[8] = hash[8]&0x3f | 0x80
	raw := hex.EncodeToString(hash[:16])
	return raw[:8] + "-" + raw[8:12] + "-" + raw[12:16] + "-" + raw[16:20] + "-" + raw[20:], nil
}
