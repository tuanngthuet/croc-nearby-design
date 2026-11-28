package nearby

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"
)

func TestConnectionConsentHasBoundedLifetime(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	first, second := newIdentity(t), newIdentity(t)
	a, b := net.Pipe()
	type outcome struct {
		session *Session
		err     error
	}
	opened := make(chan outcome, 1)
	go func() {
		s, err := Open(ctx, b, Options{Identity: second, PinnedFingerprint: first.Fingerprint})
		opened <- outcome{s, err}
	}()
	left, err := Open(ctx, a, Options{Identity: first, Client: true, Purpose: "connect", PinnedFingerprint: second.Fingerprint})
	if err != nil {
		t.Fatal(err)
	}
	right := <-opened
	if right.err != nil {
		t.Fatal(right.err)
	}
	defer left.Close()
	defer right.session.Close()
	defer cancel()
	requested := make(chan error, 1)
	go func() { requested <- left.RequestConnection(ConnectionRequest{}) }()
	_, err = right.session.AcceptConnection(ctx, func(decision context.Context) (bool, error) {
		deadline, ok := decision.Deadline()
		if !ok || time.Until(deadline) <= 0 || time.Until(deadline) > 61*time.Second {
			t.Error("connection consent can outlive the initiating device's wait")
		}
		return false, nil
	})
	if !errors.Is(err, ErrRejected) || !errors.Is(<-requested, ErrRejected) {
		t.Fatal("declining must release both connection attempts")
	}
}
