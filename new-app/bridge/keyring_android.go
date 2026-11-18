package main

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"github.com/schollz/croc/v11/src/engine"
	"io/fs"
)

type androidKeyring struct{ name string }

func platformKeyring(directory string) engine.IdentityKeyring {
	hash := sha256.Sum256([]byte(directory))
	return androidKeyring{name: hex.EncodeToString(hash[:16])}
}
func (androidKeyring) CredentialMode() string       { return "android_keystore" }
func (androidKeyring) MigratePrivateIdentity() bool { return true }
func (k androidKeyring) Load(ctx context.Context) ([]byte, error) {
	value, err := platformCall(ctx, platformRequest{Operation: "identity_load", Name: k.name})
	if err != nil {
		return nil, err
	}
	if value == "not_found" {
		return nil, fs.ErrNotExist
	}
	return base64.StdEncoding.DecodeString(value)
}
func (k androidKeyring) Save(ctx context.Context, value []byte) error {
	_, err := platformCall(ctx, platformRequest{Operation: "identity_save", Name: k.name, Token: base64.StdEncoding.EncodeToString(value)})
	return err
}
