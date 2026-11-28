package croc

import (
	"bytes"
	"context"
	"github.com/schollz/croc/v11/src/codephrase"
	"io"
	"net"
	"sync"
	"testing"
	"time"
)

type recordedDeviceConn struct {
	net.Conn
	mu   sync.Mutex
	wire bytes.Buffer
}

func (c *recordedDeviceConn) Write(p []byte) (int, error) {
	c.mu.Lock()
	c.wire.Write(p)
	c.mu.Unlock()
	return c.Conn.Write(p)
}
func TestDeviceSessionNativePAKE(t *testing.T) {
	code, err := codephrase.Generate()
	if err != nil {
		t.Fatal(err)
	}
	for _, match := range []bool{true, false} {
		t.Run(map[bool]string{true: "matching", false: "wrong-code"}[match], func(t *testing.T) {
			a, b := net.Pipe()
			defer a.Close()
			defer b.Close()
			ra, rb := &recordedDeviceConn{Conn: a}, &recordedDeviceConn{Conn: b}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			other := code
			if !match {
				for other == code {
					other, err = codephrase.Generate()
					if err != nil {
						t.Fatal(err)
					}
				}
			}
			type result struct {
				s   *DeviceSession
				err error
			}
			done := make(chan result, 1)
			go func() { s, err := OpenDeviceSession(ctx, rb, other, false); done <- result{s, err} }()
			left, leftErr := OpenDeviceSession(ctx, ra, code, true)
			right := <-done
			if !match {
				if leftErr == nil || right.err == nil {
					t.Fatalf("wrong code accepted: %v / %v", leftErr, right.err)
				}
				return
			}
			if leftErr != nil || right.err != nil {
				t.Fatalf("native PAKE failed: %v / %v", leftErr, right.err)
			}
			defer left.Close()
			defer right.s.Close()
			if !bytes.Equal(left.ExportKey("connection"), right.s.ExportKey("connection")) {
				t.Fatal("different confirmed keys")
			}
			payload := bytes.Repeat([]byte("private-device-session-payload"), 4000)
			written := make(chan error, 1)
			go func() { _, err := left.Write(payload); written <- err }()
			received := make([]byte, len(payload))
			if _, err := io.ReadFull(right.s, received); err != nil {
				t.Fatal(err)
			}
			if err := <-written; err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(received, payload) {
				t.Fatal("payload changed")
			}
			for _, r := range []*recordedDeviceConn{ra, rb} {
				r.mu.Lock()
				wire := append([]byte(nil), r.wire.Bytes()...)
				r.mu.Unlock()
				if bytes.Contains(wire, []byte(code)) || bytes.Contains(wire, []byte("private-device-session-payload")) {
					t.Fatal("secret or plaintext on wire")
				}
			}
			// Deadline on an established session must still bound an idle read.
			right.s.SetReadDeadline(time.Now().Add(30 * time.Millisecond))
			var one [1]byte
			if _, err := right.s.Read(one[:]); err == nil {
				t.Fatal("ignored caller read deadline")
			}
		})
	}
}

func TestDeviceSessionRejectsReplayedOrTamperedRecords(t *testing.T) {
	for _, tamper := range []bool{false, true} {
		t.Run(map[bool]string{false: "replay", true: "tamper"}[tamper], func(t *testing.T) {
			a, b := net.Pipe()
			defer a.Close()
			defer b.Close()
			a.SetDeadline(time.Now().Add(time.Second))
			b.SetDeadline(time.Now().Add(time.Second))
			ra := &recordedDeviceConn{Conn: a}
			key := bytes.Repeat([]byte{3}, 32)
			left, err := ResumeDeviceSession(ra, key, "fresh-nonce-binding", true)
			if err != nil {
				t.Fatal(err)
			}
			defer left.Close()
			right, err := ResumeDeviceSession(b, key, "fresh-nonce-binding", false)
			if err != nil {
				t.Fatal(err)
			}
			defer right.Close()
			done := make(chan error, 1)
			go func() { _, err := left.Write([]byte("payload")); done <- err }()
			p := make([]byte, 7)
			if _, err = io.ReadFull(right, p); err != nil {
				t.Fatal(err)
			}
			if err = <-done; err != nil {
				t.Fatal(err)
			}
			ra.mu.Lock()
			record := append([]byte(nil), ra.wire.Bytes()...)
			ra.mu.Unlock()
			if tamper {
				record[len(record)-1] ^= 1
			}
			go func() { _, err := a.Write(record); done <- err }()
			if _, err = right.Read(p); err == nil {
				t.Fatal("invalid record accepted")
			}
			<-done
		})
	}
}
