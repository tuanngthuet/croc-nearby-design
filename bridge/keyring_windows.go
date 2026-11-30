//go:build windows

package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"unsafe"

	"github.com/schollz/croc/v11/src/engine"
)

const cryptProtectUIForbidden = 0x1

var (
	modCrypt32             = syscall.NewLazyDLL("crypt32.dll")
	procCryptProtectData   = modCrypt32.NewProc("CryptProtectData")
	procCryptUnprotectData = modCrypt32.NewProc("CryptUnprotectData")
	modKernel32            = syscall.NewLazyDLL("kernel32.dll")
	procLocalFree          = modKernel32.NewProc("LocalFree")
)

type dataBlob struct {
	cbData uint32
	pbData *byte
}

func makeDataBlob(data []byte) *dataBlob {
	if len(data) == 0 {
		return &dataBlob{}
	}
	return &dataBlob{
		cbData: uint32(len(data)),
		pbData: &data[0],
	}
}

func (b *dataBlob) bytes() []byte {
	if b.cbData == 0 || b.pbData == nil {
		return nil
	}
	out := make([]byte, b.cbData)
	copy(out, unsafe.Slice(b.pbData, b.cbData))
	return out
}

type windowsDPAPIKeyring struct {
	path    string
	entropy []byte
}

func platformKeyring(directory string) engine.IdentityKeyring {
	if directory == "" {
		return nil
	}
	cleanDir := filepath.Clean(directory)
	sum := sha256.Sum256([]byte("croc-nearby/windows-dpapi/v1/" + cleanDir))
	return windowsDPAPIKeyring{
		path:    filepath.Join(cleanDir, "keyring.dpapi"),
		entropy: sum[:],
	}
}

func (windowsDPAPIKeyring) CredentialMode() string       { return "windows_dpapi" }
func (windowsDPAPIKeyring) MigratePrivateIdentity() bool { return true }

func (k windowsDPAPIKeyring) Load(ctx context.Context) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	info, err := os.Lstat(k.path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fs.ErrNotExist
		}
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("Windows DPAPI keyring file must be a regular file")
	}
	ciphertext, err := os.ReadFile(k.path)
	if err != nil {
		return nil, err
	}
	if len(ciphertext) == 0 || len(ciphertext) > 64<<10 {
		return nil, errors.New("Windows DPAPI keyring data is invalid")
	}
	plain, err := dpapiUnprotect(ciphertext, k.entropy)
	if err != nil {
		return nil, err
	}
	if len(plain) == 0 || len(plain) > 32<<10 {
		return nil, errors.New("Windows DPAPI returned invalid identity data")
	}
	return plain, nil
}

func (k windowsDPAPIKeyring) Save(ctx context.Context, data []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(data) == 0 || len(data) > 32<<10 {
		return errors.New("Windows DPAPI identity payload is invalid")
	}
	dir := filepath.Dir(k.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	sealed, err := dpapiProtect(data, k.entropy)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".keyring-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	_, writeErr := tmp.Write(sealed)
	if err := errors.Join(writeErr, tmp.Sync(), tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmpName, k.path)
}

func dpapiProtect(plain, entropy []byte) ([]byte, error) {
	inBlob := makeDataBlob(plain)
	entBlob := makeDataBlob(entropy)
	var outBlob dataBlob
	r1, _, callErr := procCryptProtectData.Call(
		uintptr(unsafe.Pointer(inBlob)),
		0,
		uintptr(unsafe.Pointer(entBlob)),
		0,
		0,
		uintptr(cryptProtectUIForbidden),
		uintptr(unsafe.Pointer(&outBlob)),
	)
	if r1 == 0 {
		if callErr != nil && !errors.Is(callErr, syscall.Errno(0)) {
			return nil, errors.New("Windows DPAPI protect failed: " + callErr.Error())
		}
		return nil, errors.New("Windows DPAPI protect failed")
	}
	defer procLocalFree.Call(uintptr(unsafe.Pointer(outBlob.pbData)))
	return outBlob.bytes(), nil
}

func dpapiUnprotect(sealed, entropy []byte) ([]byte, error) {
	inBlob := makeDataBlob(sealed)
	entBlob := makeDataBlob(entropy)
	var outBlob dataBlob
	r1, _, callErr := procCryptUnprotectData.Call(
		uintptr(unsafe.Pointer(inBlob)),
		0,
		uintptr(unsafe.Pointer(entBlob)),
		0,
		0,
		uintptr(cryptProtectUIForbidden),
		uintptr(unsafe.Pointer(&outBlob)),
	)
	if r1 == 0 {
		if callErr != nil && !errors.Is(callErr, syscall.Errno(0)) {
			return nil, errors.New("Windows DPAPI unprotect failed: " + callErr.Error())
		}
		return nil, errors.New("Windows DPAPI unprotect failed")
	}
	defer procLocalFree.Call(uintptr(unsafe.Pointer(outBlob.pbData)))
	return outBlob.bytes(), nil
}
