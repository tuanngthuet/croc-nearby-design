// Package ece decrypts Web Push payloads. It supports two content encodings:
//   - "aesgcm"     ECE draft-03 (RFC 8291's predecessor), the path FCM uses.
//   - "aes128gcm"  RFC 8188 records keyed per RFC 8291 (Web Push).
//
// HKDF is HKDF-SHA-256 (RFC 5869). ECDH is P-256 (crypto/ecdh). Single record only.
package ece

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/hkdf"
	"crypto/sha256"
	"crypto/x509"
	"encoding/binary"
	"errors"
)

type Params struct {
	Encoding   string
	UAPrivate  []byte
	UAPublic   []byte
	AuthSecret []byte
	ASPublic   []byte
	Salt       []byte
	Ciphertext []byte
}

func uaPrivECDH(der []byte) (*ecdh.PrivateKey, error) {
	parsed, err := x509.ParsePKCS8PrivateKey(der)
	if err != nil {
		return nil, err
	}
	switch k := parsed.(type) {
	case *ecdh.PrivateKey:
		return k, nil
	case *ecdsa.PrivateKey:
		return k.ECDH()
	default:
		return nil, errors.New("ece: unexpected ua private key type")
	}
}

func hk(secret, salt []byte, info string, n int) []byte {
	out, err := hkdf.Key(sha256.New, secret, salt, info, n)
	if err != nil {
		panic(err) // inputs are fixed-size; HKDF cannot fail here
	}
	return out
}

func gcmOpen(cek, nonce, ct []byte) ([]byte, error) {
	block, err := aes.NewCipher(cek)
	if err != nil {
		return nil, err
	}
	g, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return g.Open(nil, nonce, ct, nil)
}

func Decrypt(p Params) ([]byte, error) {
	uaPriv, err := uaPrivECDH(p.UAPrivate)
	if err != nil {
		return nil, err
	}
	switch p.Encoding {
	case "aesgcm":
		return decryptAESGCM(uaPriv, p)
	case "aes128gcm":
		return decryptAES128GCM(uaPriv, p)
	default:
		return nil, errors.New("ece: unknown encoding " + p.Encoding)
	}
}

func len16(b []byte) []byte {
	var l [2]byte
	binary.BigEndian.PutUint16(l[:], uint16(len(b)))
	return l[:]
}

func decryptAESGCM(uaPriv *ecdh.PrivateKey, p Params) ([]byte, error) {
	asPub, err := ecdh.P256().NewPublicKey(p.ASPublic)
	if err != nil {
		return nil, err
	}
	shared, err := uaPriv.ECDH(asPub)
	if err != nil {
		return nil, err
	}
	// IKM uses "auth", NOT "WebPush: info".
	ikm := hk(shared, p.AuthSecret, "Content-Encoding: auth\x00", 32)
	// context = "P-256\0" || len16(ua)||ua || len16(as)||as
	ctx := []byte("P-256\x00")
	ctx = append(ctx, len16(p.UAPublic)...)
	ctx = append(ctx, p.UAPublic...)
	ctx = append(ctx, len16(p.ASPublic)...)
	ctx = append(ctx, p.ASPublic...)
	cek := hk(ikm, p.Salt, string(append([]byte("Content-Encoding: aesgcm\x00"), ctx...)), 16)
	nonce := hk(ikm, p.Salt, string(append([]byte("Content-Encoding: nonce\x00"), ctx...)), 12)
	plain, err := gcmOpen(cek, nonce, p.Ciphertext)
	if err != nil {
		return nil, err
	}
	// draft-03 padding: pad_len(2 BE) || pad_len zero bytes || data
	if len(plain) < 2 {
		return nil, errors.New("ece: short plaintext")
	}
	padLen := int(binary.BigEndian.Uint16(plain[:2]))
	if 2+padLen > len(plain) {
		return nil, errors.New("ece: bad pad length")
	}
	for _, b := range plain[2 : 2+padLen] { // padding MUST be zero
		if b != 0 {
			return nil, errors.New("ece: non-zero padding")
		}
	}
	return plain[2+padLen:], nil
}

func decryptAES128GCM(uaPriv *ecdh.PrivateKey, p Params) ([]byte, error) {
	// header: salt(16) || rs(uint32 BE) || idlen(1) || keyid(idlen=65 -> as_public)
	body := p.Ciphertext
	if len(body) < 21 {
		return nil, errors.New("ece: short aes128gcm header")
	}
	salt := body[0:16]
	idlen := int(body[20])
	off := 21 + idlen
	if off > len(body) {
		return nil, errors.New("ece: truncated keyid")
	}
	asPubBytes := body[21:off]
	ciphertext := body[off:]
	asPub, err := ecdh.P256().NewPublicKey(asPubBytes)
	if err != nil {
		return nil, err
	}
	shared, err := uaPriv.ECDH(asPub)
	if err != nil {
		return nil, err
	}
	// key_info = "WebPush: info\0" || ua_pub(65) || as_pub(65); NO context block.
	keyInfo := append([]byte("WebPush: info\x00"), p.UAPublic...)
	keyInfo = append(keyInfo, asPubBytes...)
	ikm := hk(shared, p.AuthSecret, string(keyInfo), 32)
	cek := hk(ikm, salt, "Content-Encoding: aes128gcm\x00", 16)
	nonce := hk(ikm, salt, "Content-Encoding: nonce\x00", 12)
	plain, err := gcmOpen(cek, nonce, ciphertext)
	if err != nil {
		return nil, err
	}
	// aes128gcm padding: trailing zeros then a 0x02 delimiter (last record).
	i := len(plain) - 1
	for i >= 0 && plain[i] == 0x00 {
		i--
	}
	if i < 0 || plain[i] != 0x02 {
		return nil, errors.New("ece: missing record delimiter")
	}
	return plain[:i], nil
}
