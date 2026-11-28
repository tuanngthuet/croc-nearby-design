package quictransport

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"testing"
	"time"
)

func TestCrocQUICStreamsAndDatagrams(t *testing.T) {
	for _, media := range []bool{false, true} {
		t.Run(mediaLabel(media), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			key := bytes.Repeat([]byte{41}, 32)
			l, err := Listen(ctx, net.IPv4(127, 0, 0, 1), key, media)
			if err != nil {
				t.Fatal(err)
			}
			defer l.Close()
			type result struct {
				b   *Bundle
				err error
			}
			accepted := make(chan result, 1)
			go func() { b, err := l.Accept(ctx); accepted <- result{b, err} }()
			b, err := Dial(ctx, l.Offer(), key, net.IPv4(127, 0, 0, 1))
			if err != nil {
				t.Fatal(err)
			}
			defer b.Close()
			peer := <-accepted
			if peer.err != nil {
				t.Fatal(peer.err)
			}
			defer peer.b.Close()
			if b.Conn.RemoteAddr().Network() != "udp" {
				t.Fatal("payload is not using UDP")
			}
			if media {
				payload := []byte("encoded video fragment")
				if err := b.Conn.SendDatagram(payload); err != nil {
					t.Fatal(err)
				}
				received, err := peer.b.Conn.ReceiveDatagram(ctx)
				if err != nil || !bytes.Equal(received, payload) {
					t.Fatalf("datagram: %q %v", received, err)
				}
			}
			payload := bytes.Repeat([]byte("reliable Croc control feedback"), 65536)
			sent := make(chan error, 1)
			go func() { _, err := b.Connections()[0].Write(payload); sent <- err }()
			received := make([]byte, len(payload))
			_, err = io.ReadFull(peer.b.Connections()[0], received)
			if err != nil || !bytes.Equal(received, payload) {
				t.Fatalf("reliable payload integrity: %v", err)
			}
			if err := <-sent; err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestCrocQUICRejectsWrongSessionAndInternetBeforeDial(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	key := bytes.Repeat([]byte{91}, 32)
	l, err := Listen(ctx, net.IPv4(127, 0, 0, 1), key, false)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if !errors.Is(ValidateOffer(l.Offer(), bytes.Repeat([]byte{90}, 32)), ErrAuthentication) {
		t.Fatal("accepted another Croc session key")
	}
	if _, err := Dial(ctx, l.Offer(), key, net.IPv4(127, 0, 0, 2)); !errors.Is(err, ErrAuthentication) {
		t.Fatal("dialed an address other than the Croc control peer")
	}
	for _, address := range []string{"example.invalid:443", "8.8.8.8:443", "0.0.0.0:443", "127.0.0.1:0"} {
		o := offer{Address: address, Fingerprint: hex.EncodeToString(make([]byte, 32))}
		o.MAC = hex.EncodeToString(tag(key, o.Address, o.Fingerprint, mediaLabel(false)))
		raw, _ := json.Marshal(o)
		if !errors.Is(ValidateOffer(string(raw), key), ErrAuthentication) {
			t.Fatalf("accepted %s", address)
		}
	}
	if _, err := Listen(ctx, net.IPv4zero, key, false); err == nil {
		t.Fatal("bound wildcard UDP instead of a selected LAN/P2P address")
	}
}
