//go:build linux && !android

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"os/exec"

	"github.com/schollz/croc/v11/src/engine"
)

type secretTool struct {
	executable string
	profile    string
}

func platformKeyring(directory string) engine.IdentityKeyring {
	command, err := exec.LookPath("secret-tool")
	if err != nil {
		return nil
	}
	digest := sha256.Sum256([]byte(directory))
	return secretTool{executable: command, profile: hex.EncodeToString(digest[:])}
}

func (s secretTool) Load(ctx context.Context) ([]byte, error) {
	cmd := exec.CommandContext(ctx, s.executable, "lookup", "application", "croc-nearby", "kind", "identity", "profile", s.profile)
	raw, err := cmd.Output()
	if err != nil {
		var status *exec.ExitError
		if errors.As(err, &status) && status.ExitCode() == 1 && len(bytes.TrimSpace(status.Stderr)) == 0 {
			return nil, fs.ErrNotExist
		}
		return nil, errors.New("Linux Secret Service lookup failed")
	}
	if len(raw) == 0 || len(raw) > 32<<10 {
		return nil, errors.New("Linux Secret Service returned invalid identity data")
	}
	return raw, nil
}

func (s secretTool) Save(ctx context.Context, data []byte) error {
	cmd := exec.CommandContext(ctx, s.executable, "store", "--label=Croc Nearby device identity",
		"application", "croc-nearby", "kind", "identity", "profile", s.profile)
	cmd.Stdin = bytes.NewReader(data)
	if err := cmd.Run(); err != nil {
		return errors.New("Linux Secret Service could not save the identity")
	}
	return nil
}
