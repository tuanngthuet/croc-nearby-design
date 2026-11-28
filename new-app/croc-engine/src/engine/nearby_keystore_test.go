package engine

import (
	"context"
	"github.com/schollz/croc/v11/internal/nearby"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

type migratingKeyring struct{ data []byte }

func (k *migratingKeyring) Load(context.Context) ([]byte, error) {
	if k.data == nil {
		return nil, fs.ErrNotExist
	}
	return k.data, nil
}
func (k *migratingKeyring) Save(_ context.Context, data []byte) error {
	k.data = append([]byte(nil), data...)
	return nil
}
func (*migratingKeyring) CredentialMode() string       { return "android_keystore" }
func (*migratingKeyring) MigratePrivateIdentity() bool { return true }

func TestIdentityMigratesWithoutChangingTrustedKey(t *testing.T) {
	dir := t.TempDir()
	os.Chmod(dir, 0700)
	identity, err := nearby.GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := identity.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "identity.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	keyring := &migratingKeyring{}
	for range 2 {
		e, err := OpenWithNearbyStore(dir, keyring)
		if err != nil {
			t.Fatal(err)
		}
		got, err := e.nearby.deviceIdentity()
		if err != nil {
			t.Fatal(err)
		}
		if got.Fingerprint != identity.Fingerprint || e.NearbyCredentialMode() != "android_keystore" {
			t.Fatal("identity changed during migration/restart")
		}
		e.Shutdown()
	}
	if _, err := os.Stat(filepath.Join(dir, "identity.json")); !os.IsNotExist(err) {
		t.Fatal("plaintext identity retained")
	}
}
