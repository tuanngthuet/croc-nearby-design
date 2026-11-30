// Package savedkey binds a saved Croc key to one authenticated file session.
package savedkey

import (
	"crypto/cipher"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"golang.org/x/crypto/chacha20poly1305"
	"sync"
)

// The exact PAKE-derived 32-byte key is reused. XChaCha20's 24-byte nonce
// separates direction, a 128-bit session binding, socket lane and a 48-bit
// record sequence. No cloud counter or new transport is required.
type Cipher struct {
	cipher.AEAD
	mu        sync.Mutex
	direction byte
	lane      byte
	session   [16]byte
	context   []byte
	next      uint64
	high      uint64
	seen      [2]uint64
}

func New(key []byte, direction byte, lane byte, binding string) (*Cipher, error) {
	if len(key) != 32 || direction > 1 || binding == "" {
		return nil, errors.New("invalid saved-key record context")
	}
	a, err := chacha20poly1305.NewX(key)
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256([]byte(binding))
	c := &Cipher{AEAD: a, direction: direction, lane: lane, context: []byte("croc/saved-key/v2/" + binding)}
	copy(c.session[:], digest[:16])
	return c, nil
}
func (c *Cipher) NextNonce() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.next >= (1<<48)-1 {
		return nil, errors.New("saved-key record limit reached; create a new request")
	}
	c.next++
	n := make([]byte, 24)
	n[0] = c.direction
	copy(n[1:17], c.session[:])
	n[17] = c.lane
	var seq [8]byte
	binary.BigEndian.PutUint64(seq[:], c.next)
	copy(n[18:], seq[2:])
	return n, nil
}
func (c *Cipher) aad(a []byte) []byte { return append(append([]byte(nil), c.context...), a...) }
func (c *Cipher) Seal(dst, nonce, plain, aad []byte) []byte {
	return c.AEAD.Seal(dst, nonce, plain, c.aad(aad))
}
func (c *Cipher) Open(dst, nonce, encrypted, aad []byte) ([]byte, error) {
	if len(nonce) != 24 || nonce[0] != 1-c.direction || nonce[17] != c.lane || string(nonce[1:17]) != string(c.session[:]) {
		return nil, errors.New("saved-key session/direction/lane mismatch")
	}
	var b [8]byte
	copy(b[2:], nonce[18:])
	seq := binary.BigEndian.Uint64(b[:])
	if seq == 0 {
		return nil, errors.New("invalid saved-key sequence")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if seq <= c.high {
		d := c.high - seq
		if d >= 128 || c.seen[d/64]&(uint64(1)<<(d%64)) != 0 {
			return nil, errors.New("saved-key replay rejected")
		}
	}
	plain, err := c.AEAD.Open(dst, nonce, encrypted, c.aad(aad))
	if err != nil {
		return nil, err
	}
	if seq > c.high {
		shift := seq - c.high
		if shift >= 128 {
			c.seen = [2]uint64{}
		} else if shift >= 64 {
			c.seen = [2]uint64{0, c.seen[0] << (shift - 64)}
		} else {
			c.seen = [2]uint64{c.seen[0] << shift, c.seen[1]<<shift | c.seen[0]>>(64-shift)}
		}
		c.high = seq
	}
	d := c.high - seq
	c.seen[d/64] |= uint64(1) << (d % 64)
	return plain, nil
}
