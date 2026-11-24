// Package keys generates and reloads the P-256 ECDH key material and the
// 16-byte Web Push auth secret. Base64 discipline: public/private/secret use
// RawURLEncoding (urlsafe, no padding), matching the Web Push p256dh/auth encoding.
package keys

import (
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"errors"
)

type Material struct {
	Public  string
	Private string
	Secret  string
}

func Generate() (Material, error) {
	priv, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return Material{}, err
	}
	der, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return Material{}, err
	}
	secret := make([]byte, 16)
	if _, err := rand.Read(secret); err != nil {
		return Material{}, err
	}
	return Material{
		Public:  base64.RawURLEncoding.EncodeToString(priv.PublicKey().Bytes()),
		Private: base64.RawURLEncoding.EncodeToString(der),
		Secret:  base64.RawURLEncoding.EncodeToString(secret),
	}, nil
}

// decodeTolerant accepts RawURL, URL (padded), and standard base64.
func decodeTolerant(s string) ([]byte, error) {
	for _, enc := range []*base64.Encoding{
		base64.RawURLEncoding, base64.URLEncoding,
		base64.RawStdEncoding, base64.StdEncoding,
	} {
		if b, err := enc.DecodeString(s); err == nil {
			return b, nil
		}
	}
	return nil, errors.New("keys: undecodable base64")
}

// PrivateKey reconstructs the ECDH private key from stored PKCS8 DER.
// PKCS8 EC keys parse to *ecdsa.PrivateKey; convert to *ecdh.PrivateKey.
func PrivateKey(m Material) (*ecdh.PrivateKey, error) {
	der, err := decodeTolerant(m.Private)
	if err != nil {
		return nil, err
	}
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
		return nil, errors.New("keys: unexpected private key type")
	}
}

func Secret(m Material) ([]byte, error)     { return decodeTolerant(m.Secret) }
func PublicRaw(m Material) ([]byte, error)  { return decodeTolerant(m.Public) }
func PrivateRaw(m Material) ([]byte, error) { return decodeTolerant(m.Private) }
