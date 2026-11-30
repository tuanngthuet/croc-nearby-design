package nearby

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"
)

func TestNearbyDoesNotFallBackAfterLANIdentityMismatch(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	sender, receiver, wrongIdentity := newIdentity(t), newIdentity(t), newIdentity(t)
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	from, err := (&net.Dialer{}).DialContext(ctx, "tcp4", l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	to, err := l.Accept()
	if err != nil {
		from.Close()
		t.Fatal(err)
	}
	type outcome struct {
		data  *Session
		relay bool
		err   error
	}
	receive := make(chan outcome, 1)
	go func() {
		control, err := Open(ctx, to, Options{Identity: receiver, PinnedFingerprint: sender.Fingerprint})
		if err != nil {
			receive <- outcome{err: err}
			return
		}
		defer control.Close()
		data, relay, err := control.OpenLANReceiver(ctx, receiver, true, nil)
		receive <- outcome{data: data, relay: relay, err: err}
	}()
	control, err := Open(ctx, from, Options{Identity: sender, Client: true, PinnedFingerprint: receiver.Fingerprint})
	if err != nil {
		t.Fatal(err)
	}
	defer control.Close()
	data, relay, err := control.OpenLANSender(ctx, wrongIdentity, true)
	peer := <-receive
	if data != nil || relay || !errors.Is(err, ErrAuthentication) {
		t.Fatalf("client allowed downgrade: data=%v relay=%v err=%v", data != nil, relay, err)
	}
	if peer.data != nil || peer.relay || !errors.Is(peer.err, ErrAuthentication) {
		t.Fatalf("server allowed downgrade: data=%v relay=%v err=%v", peer.data != nil, peer.relay, peer.err)
	}
}
