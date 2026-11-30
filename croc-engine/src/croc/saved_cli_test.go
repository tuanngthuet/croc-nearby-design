package croc

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// Run against an independently built official release, never our own CLI.
func TestSavedPeerOfficialCLI(t *testing.T) {
	binary := os.Getenv("CROC_OFFICIAL_CLI")
	if binary == "" {
		t.Skip("set CROC_OFFICIAL_CLI to an official Croc binary")
	}
	for _, appSends := range []bool{true, false} {
		name := "official-to-app"
		if appSends {
			name = "app-to-official"
		}
		t.Run(name, func(t *testing.T) {
			relay := startTestRelay(t, 2)
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			source := filepath.Join(t.TempDir(), "original.bin")
			payload := bytes.Repeat([]byte("unaltered file payload\x00\xff"), 4096)
			if err := os.WriteFile(source, payload, 0600); err != nil {
				t.Fatal(err)
			}
			out := t.TempDir()
			code := "alpha-bravo-charlie"
			opts := Options{SharedSecret: code, IsSender: appSends, RelayAddress: relay.address, RelayPassword: "pass123", DisableLocal: true, NoPrompt: true, Transport: TransportRelay, Curve: "p256", DisableClipboard: true, NoUpdateCheck: true, ReceiveDirectory: out, SavedIdentity: savedTestIdentity("00000000-0000-4000-8000-000000000001", "App"), Prompt: func(context.Context, Question) (bool, error) { return true, nil }}
			if !appSends {
				opts.Transport = TransportAuto
			}
			paired := false
			opts.OnSavedPair = func(string, SavedPairResult) error { paired = true; return nil }
			client, err := NewCtx(ctx, opts)
			if err != nil {
				t.Fatal(err)
			}
			args := []string{"--relay", relay.address, "--relay6", "", "--pass", "pass123", "--yes", "--no-update-check", "--disable-clipboard", "--ignore-stdin", "--out", out}
			if appSends {
				args = append(args, "--testing")
			} else {
				args = append(args, "send", "--code", code, source)
			}
			cmd := exec.CommandContext(ctx, binary, args...)
			cmd.Env = append(os.Environ(), "CROC_NO_UPDATE_CHECK=true", "CROC_SECRET="+code)
			var output bytes.Buffer
			cmd.Stdout = &output
			cmd.Stderr = &output
			if err = cmd.Start(); err != nil {
				t.Fatal(err)
			}
			cliResult := make(chan error, 1)
			go func() { cliResult <- cmd.Wait() }()
			if appSends {
				files, folders, n, e := GetFilesInfo([]string{source}, false, false, nil)
				if e != nil {
					t.Fatal(e)
				}
				err = client.Send(files, folders, n)
			} else {
				err = client.Receive()
			}
			cliErr := <-cliResult
			if err != nil || cliErr != nil {
				t.Fatalf("app=%v official=%v\n%s", err, cliErr, output.String())
			}
			got, err := os.ReadFile(filepath.Join(out, "original.bin"))
			if err != nil || !bytes.Equal(got, payload) {
				t.Fatal("official interop changed file", err)
			}
			if paired || client.SavedPairStatus() != "croc_original" {
				t.Fatal("app metadata negotiated with official CLI")
			}
		})
	}
}
