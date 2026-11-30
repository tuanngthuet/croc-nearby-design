package bluez

import (
	"bytes"
	"context"
	"errors"
	"net"
	"os"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

func TestGattControlRespectsDeviceAndExchangesFrames(t *testing.T) {
	deadline := time.Now().Add(3 * time.Second)
	s := &GATTServer{owner: ":1.2", incoming: make(chan net.Conn, 1), done: make(chan struct{})}
	rx, tx := gattRX{s}, gattTX{s}
	peer := map[string]dbus.Variant{"device": dbus.MakeVariant(dbus.ObjectPath("/peer"))}
	other := map[string]dbus.Variant{"device": dbus.MakeVariant(dbus.ObjectPath("/other"))}
	if err := rx.WriteValue(":1.2", []byte{gattOpen}, peer); err != nil {
		t.Fatal(err)
	}
	conn, err := s.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(deadline)
	if err := rx.WriteValue(":1.2", []byte{gattData, 'a'}, other); err == nil {
		t.Fatal("second device wrote to the active stream")
	}
	if _, err := tx.ReadValue(":1.2", other); err == nil {
		t.Fatal("second device read the active stream")
	}
	if err := rx.WriteValue(":1.2", []byte{gattData, 'b'}, peer); err != nil {
		t.Fatal(err)
	}
	data := make([]byte, 1)
	if _, err := conn.Read(data); err != nil || string(data) != "b" {
		t.Fatalf("read %q: %v", data, err)
	}
	if _, err := conn.Write([]byte("reply")); err != nil {
		t.Fatal(err)
	}
	for {
		packet, err := tx.ReadValue(":1.2", peer)
		if err != nil {
			t.Fatal(err)
		}
		if packet[0] == gattData && string(packet[1:]) == "reply" {
			break
		}
		if packet[0] != gattIdle || time.Now().After(deadline) {
			t.Fatalf("unexpected TX packet %v", packet)
		}
		time.Sleep(time.Millisecond)
	}
	if err := rx.WriteValue(":1.2", []byte{gattEnd}, peer); err != nil {
		t.Fatal(err)
	}
}

func TestGattPollingKeepsControlAliveDuringSeparateDataTransfer(t *testing.T) {
	s := &GATTServer{owner: ":1.2", incoming: make(chan net.Conn, 1), done: make(chan struct{})}
	peer := dbus.ObjectPath("/peer")
	active := newServerGattConn(peer)
	defer active.pipe.close()
	s.active = active
	active.lastActivity = time.Now().Add(-2 * gattIdleTimeout)
	packet, err := (gattTX{s}).ReadValue(":1.2", map[string]dbus.Variant{
		"device": dbus.MakeVariant(peer),
	})
	if err != nil || len(packet) != 1 || packet[0] != gattIdle {
		t.Fatalf("idle poll failed: %v, %v", packet, err)
	}
	s.expire(active)
	if s.active != active {
		t.Fatal("polling control connection expired during a separate data transfer")
	}
	active.lastActivity = time.Now().Add(-2 * gattIdleTimeout)
	s.expire(active)
	if s.active != nil {
		t.Fatal("abandoned control connection retained the GATT slot")
	}
	select {
	case <-active.pipe.done:
	default:
		t.Fatal("abandoned connection resources stayed open")
	}
}

func TestGattEngineCloseAllowsImmediateRetry(t *testing.T) {
	s := &GATTServer{incoming: make(chan net.Conn, 1), done: make(chan struct{})}
	peer := dbus.ObjectPath("/peer")
	if err := s.write(peer, []byte{gattOpen}); err != nil {
		t.Fatal(err)
	}
	first, err := s.Accept()
	if err != nil {
		t.Fatal(err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.write(peer, []byte{gattOpen}); err != nil {
		t.Fatalf("retry after engine closed was rejected: %v", err)
	}
	second, err := s.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	first.Close()
	if s.active == nil {
		t.Fatal("closing old connection again released the new session")
	}
	if err := s.write(peer, []byte{gattData, 'r'}); err != nil {
		t.Fatal(err)
	}
	second.SetReadDeadline(time.Now().Add(time.Second))
	data := make([]byte, 1)
	if _, err := second.Read(data); err != nil || data[0] != 'r' {
		t.Fatalf("retry stream failed: %q, %v", data, err)
	}
}

func TestGattClosePreservesQueuedFinalControlFrames(t *testing.T) {
	s := &GATTServer{owner: ":1.2", incoming: make(chan net.Conn, 1), done: make(chan struct{})}
	peer := dbus.ObjectPath("/peer")
	if err := s.write(peer, []byte{gattOpen}); err != nil {
		t.Fatal(err)
	}
	conn, err := s.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetWriteDeadline(time.Now().Add(time.Second))
	payload := bytes.Repeat([]byte("final result"), 8)
	if _, err := conn.Write(payload); err != nil {
		t.Fatal(err)
	}
	conn.Close()
	options := map[string]dbus.Variant{"device": dbus.MakeVariant(peer)}
	var received []byte
	deadline := time.Now().Add(time.Second)
	for {
		frame, err := (gattTX{s}).ReadValue(":1.2", options)
		if err != nil {
			t.Fatal(err)
		}
		if frame[0] == gattEnd {
			break
		}
		if frame[0] == gattData {
			received = append(received, frame[1:]...)
		}
		if time.Now().After(deadline) {
			t.Fatal("closed stream did not finish its queued frames")
		}
		time.Sleep(time.Millisecond)
	}
	if !bytes.Equal(received, payload) {
		t.Fatalf("closing control truncated final frames: got %d bytes, want %d", len(received), len(payload))
	}
	if s.retired != nil {
		t.Fatal("finished control retained its resources")
	}
}

func TestBlueZRegistersNearbyGATTAndAdvertisement(t *testing.T) {
	if os.Getenv("CROC_TEST_BLUEZ") != "1" {
		t.Skip("enable with CROC_TEST_BLUEZ=1 on Linux with BlueZ")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	server, err := (Provider{}).StartGATT(ctx, Metadata{Token: "0011223344556677", Name: "Croc test"})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	scanner, err := (Provider{}).StartScan(ctx, func(Observation) {}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer scanner.Close()
	wait := make(chan error, 1)
	go func() {
		conn, err := server.Accept()
		if conn != nil {
			conn.Close()
		}
		wait <- err
	}()
	cancel()
	select {
	case err := <-wait:
		if !errors.Is(err, net.ErrClosed) {
			t.Fatalf("Bluetooth control listener did not close: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Bluetooth control listener survived cancellation")
	}
}

func TestBlueZGattClosesAfterRadioLossNotification(t *testing.T) {
	if os.Getenv("CROC_TEST_BLUEZ") != "1" {
		t.Skip("enable with CROC_TEST_BLUEZ=1 on Linux with BlueZ")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	server, err := (Provider{}).StartGATT(ctx, Metadata{Token: "8899aabbccddeeff", Name: "Croc test"})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	signals := make(chan *dbus.Signal, 1)
	go watchRadio(ctx, server.bus, signals, server.owner, server.adapter, server.done, func() { _ = server.Close() })
	signals <- &dbus.Signal{
		Sender: server.owner, Path: server.adapter, Name: propertyInterface + ".PropertiesChanged",
		Body: []any{adapterInterface, map[string]dbus.Variant{"Powered": dbus.MakeVariant(false)}},
	}
	select {
	case <-server.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("GATT remained active after the radio loss notification")
	}
	if _, err := server.Accept(); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("GATT accepted after radio loss: %v", err)
	}
}

func TestGattRetirementDoesNotDisconnectReplacementSession(t *testing.T) {
	closed := make(chan dbus.ObjectPath, 4)
	s := &GATTServer{owner: ":1.2", incoming: make(chan net.Conn, 1), done: make(chan struct{}),
		disconnectDevice: func(_ context.Context, device dbus.ObjectPath) error { closed <- device; return nil }}
	open := func() *acceptedGattConn {
		t.Helper()
		if err := s.write("/peer", []byte{gattOpen}); err != nil {
			t.Fatal(err)
		}
		c, err := s.Accept()
		if err != nil {
			t.Fatal(err)
		}
		return c.(*acceptedGattConn)
	}
	first := open()
	first.Close()
	replacement := open()
	s.disconnectRetired(first.session)
	select {
	case <-closed:
		t.Fatal("old cleanup disconnected the replacement control")
	default:
	}
	if s.active != replacement.session {
		t.Fatal("replacement control was lost")
	}
	replacement.Close()
	s.disconnectRetired(replacement.session)
	select {
	case device := <-closed:
		if device != "/peer" {
			t.Fatalf("disconnected another peer: %s", device)
		}
	default:
		t.Fatal("finished control retained its physical bearer")
	}
}

func TestGattSetupRetriesTimeoutButNotPermanentFailure(t *testing.T) {
	calls := 0
	want := &remoteGATT{}
	got, err := retryGATTSetup(t.Context(), func(context.Context) (*remoteGATT, error) {
		calls++
		if calls == 1 {
			return nil, context.DeadlineExceeded
		}
		return want, nil
	})
	if err != nil || got != want || calls != 2 {
		t.Fatalf("transient setup did not recover: %v calls=%d", err, calls)
	}
	calls = 0
	denied := errors.New("permission denied")
	_, err = retryGATTSetup(t.Context(), func(context.Context) (*remoteGATT, error) { calls++; return nil, denied })
	if !errors.Is(err, denied) || calls != 1 {
		t.Fatal("permanent error retried")
	}
	ctx, cancel := context.WithCancel(t.Context())
	calls = 0
	_, err = retryGATTSetup(ctx, func(context.Context) (*remoteGATT, error) { calls++; cancel(); return nil, context.DeadlineExceeded })
	if err == nil || calls != 1 {
		t.Fatal("cancelled setup retried")
	}
}
