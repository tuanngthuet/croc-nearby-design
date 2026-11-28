package savedkey

import (
	"bytes"
	"github.com/schollz/croc/v11/src/crypt"
	"testing"
)

func TestRecordBindingReplayAndCounters(t *testing.T) {
	key := bytes.Repeat([]byte{7}, 32)
	a, _ := New(key, 0, 2, "pair/request")
	b, _ := New(key, 1, 2, "pair/request")
	raw, err := crypt.EncryptAEAD([]byte("payload"), a)
	if err != nil {
		t.Fatal(err)
	}
	bad := append([]byte(nil), raw...)
	bad[len(bad)-1] ^= 1
	if _, err = crypt.DecryptAEAD(bad, b); err == nil {
		t.Fatal("forgery accepted")
	}
	got, err := crypt.DecryptAEAD(raw, b)
	if err != nil || string(got) != "payload" {
		t.Fatal(err)
	}
	if _, err = crypt.DecryptAEAD(raw, b); err == nil {
		t.Fatal("replay accepted")
	}
	for _, other := range []struct {
		dir     byte
		lane    byte
		binding string
	}{{0, 2, "pair/request"}, {1, 2, "pair/other-request"}, {1, 3, "pair/request"}, {1, 2, "pair/other"}} {
		c, _ := New(key, other.dir, other.lane, other.binding)
		if _, err = crypt.DecryptAEAD(raw, c); err == nil {
			t.Fatal("cross-context ciphertext accepted")
		}
	}
	a.next = (1 << 48) - 1
	if _, err = crypt.EncryptAEAD([]byte("wrapped"), a); err == nil {
		t.Fatal("nonce counter wrapped")
	}
}
func TestRecordAllowsBoundedReordering(t *testing.T) {
	key := bytes.Repeat([]byte{1}, 32)
	a, _ := New(key, 0, 0, "bootstrap")
	b, _ := New(key, 1, 0, "bootstrap")
	var packets [][]byte
	for range 130 {
		p, err := crypt.EncryptAEAD([]byte("x"), a)
		if err != nil {
			t.Fatal(err)
		}
		packets = append(packets, p)
	}
	for _, i := range []int{129, 128, 2, 127, 3} {
		if _, err := crypt.DecryptAEAD(packets[i], b); err != nil {
			t.Fatal(i, err)
		}
	}
	if _, err := crypt.DecryptAEAD(packets[0], b); err == nil {
		t.Fatal("stale record accepted")
	}
}
