package nearby

import (
	"bytes"
	"context"
	"net"
	"testing"
	"time"
)

func TestScreenConnectionProofIsScopedToAcceptedSession(t *testing.T) {
	for _, kind := range []string{"accepted", "wrong key", "stale id", "wrong token", "spoofed fingerprint"} {
		t.Run(kind, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			left, right := net.Pipe()
			key := bytes.Repeat([]byte{71}, 32)
			client := Options{CrocDirect: true, Client: true, ConnectionID: "accepted-session", ConnectionKey: key, LocalToken: "accepted-token", Identity: Identity{Fingerprint: "accepted-peer"}}
			switch kind {
			case "wrong key":
				client.ConnectionKey = bytes.Repeat([]byte{72}, 32)
			case "stale id":
				client.ConnectionID = "old-session"
			case "wrong token":
				client.LocalToken = "other-token"
			case "spoofed fingerprint":
				client.Identity.Fingerprint = "other-peer"
			}
			server := Options{CrocDirect: true, ResolveConnection: func(id, token, fingerprint string) []byte {
				if id != "accepted-session" || token != "accepted-token" || fingerprint != "accepted-peer" {
					return nil
				}
				return key
			}}
			type result struct {
				s   *Session
				err error
			}
			done := make(chan result, 1)
			go func() { s, err := Open(ctx, right, server); done <- result{s, err} }()
			a, err := Open(ctx, left, client)
			b := <-done
			if a != nil {
				defer a.Close()
			}
			if b.s != nil {
				defer b.s.Close()
			}
			if kind == "accepted" {
				if err != nil || b.err != nil || a.BoundConnectionID != "accepted-session" || b.s.BoundConnectionID != "accepted-session" {
					t.Fatalf("accepted proof failed: %v / %v", err, b.err)
				}
			} else if err == nil || b.err == nil {
				t.Fatalf("invalid proof accepted: %v / %v", err, b.err)
			}
		})
	}
}
