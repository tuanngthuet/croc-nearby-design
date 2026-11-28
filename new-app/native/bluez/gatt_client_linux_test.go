package bluez

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
	"golang.org/x/sys/unix"
)

func TestGattSetupLocalAbortRetriesOnceAndPreservesFailure(t *testing.T) {
	calls := 0
	_, err := retryGATTSetup(t.Context(), func(context.Context) (*remoteGATT, error) {
		calls++
		return nil, unix.ECONNABORTED
	})
	if calls != 2 || !errors.Is(err, unix.ECONNABORTED) {
		t.Fatalf("abort retry was unbounded or lost its route error: calls=%d error=%v", calls, err)
	}
}

type advertisingFixture struct{ registered, unregistered atomic.Int32 }

func (f *advertisingFixture) RegisterAdvertisement(dbus.ObjectPath, map[string]dbus.Variant) *dbus.Error {
	f.registered.Add(1)
	return nil
}
func (f *advertisingFixture) UnregisterAdvertisement(dbus.ObjectPath) *dbus.Error {
	f.unregistered.Add(1)
	return nil
}

func TestGattOutgoingSuspendsOwnBeaconAndDoesNotResurrectClosedServer(t *testing.T) {
	for _, closed := range []bool{false, true} {
		t.Run(fmt.Sprint("closed=", closed), func(t *testing.T) {
			g, _ := delayedDisconnectDevice(t)
			f := &advertisingFixture{}
			const path = dbus.ObjectPath("/org/bluez/hci0")
			if err := g.bus.Export(f, path, advertManager); err != nil {
				t.Fatal(err)
			}
			s := &GATTServer{bus: g.bus, owner: g.bus.Names()[0], adapter: path, done: make(chan struct{}), advertising: true}
			localGATTServers.Lock()
			localGATTServers.servers[s] = struct{}{}
			localGATTServers.Unlock()
			t.Cleanup(func() { localGATTServers.Lock(); delete(localGATTServers.servers, s); localGATTServers.Unlock() })
			resume, err := pauseLocalGATTAdvertisements(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if s.Advertising() || f.unregistered.Load() != 1 {
				t.Fatal("own beacon stayed active while opening central link")
			}
			if closed {
				close(s.done)
			}
			resume()
			want := int32(1)
			if closed {
				want = 0
			}
			if f.registered.Load() != want || s.Advertising() == closed {
				t.Fatal("beacon resume did not respect server lifetime")
			}
		})
	}
}

// A private bus keeps these regressions independent of the user's radio.
func delayedDisconnectDevice(t *testing.T) (*remoteGATT, *disconnectFixture) {
	t.Helper()
	if _, err := exec.LookPath("dbus-daemon"); err != nil {
		t.Skip("requires dbus-daemon")
	}
	cmd := exec.Command("dbus-daemon", "--session", "--nofork", "--print-address=1")
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	scanner := bufio.NewScanner(out)
	if !scanner.Scan() {
		t.Fatal("private bus did not publish its address")
	}
	server, err := dbus.Connect(scanner.Text())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Close() })
	if _, err := server.RequestName(daemon, dbus.NameFlagDoNotQueue); err != nil {
		t.Fatal(err)
	}
	f := &disconnectFixture{started: make(chan struct{}), release: make(chan struct{})}
	f.connected.Store(true)
	const path = dbus.ObjectPath("/org/bluez/hci0/dev_fixture")
	if err := server.Export(f, path, deviceInterface); err != nil {
		t.Fatal(err)
	}
	if err := server.Export(f, path, propertyInterface); err != nil {
		t.Fatal(err)
	}
	client, err := dbus.Connect(scanner.Text())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.resume(); _ = client.Close() })
	return &remoteGATT{bus: client, device: path, ownedLink: true}, f
}

type disconnectFixture struct {
	connected atomic.Bool
	started   chan struct{}
	release   chan struct{}
	once      sync.Once
	deferred  atomic.Bool
}

func (f *disconnectFixture) resume() { f.once.Do(func() { close(f.release) }) }

func (f *disconnectFixture) Disconnect() *dbus.Error {
	close(f.started)
	if f.deferred.Load() {
		<-f.release
		f.connected.Store(false)
	}
	return nil
}

func (f *disconnectFixture) Get(iface, name string) (dbus.Variant, *dbus.Error) {
	if iface != deviceInterface || name != "Connected" {
		return dbus.Variant{}, dbus.MakeFailedError(errors.New("unexpected property"))
	}
	return dbus.MakeVariant(f.connected.Load()), nil
}

func TestGattCloseWaitsForDelayedPhysicalDisconnect(t *testing.T) {
	g, f := delayedDisconnectDevice(t)
	f.deferred.Store(true)
	done := make(chan struct{})
	go func() { g.close(); close(done) }()
	select {
	case <-f.started:
	case <-time.After(time.Second):
		t.Fatal("disconnect was not requested")
	}
	// The previous one-second cleanup deadline released the next dial here,
	// even though BlueZ still had a disconnect queued for the physical link.
	select {
	case <-done:
		t.Fatal("released the link before the deferred disconnect completed")
	case <-time.After(1100 * time.Millisecond):
	}
	f.resume()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("cleanup did not finish after physical disconnect")
	}
}

func TestGattCloseChecksConnectedAfterDisconnectReply(t *testing.T) {
	g, f := delayedDisconnectDevice(t)
	done := make(chan struct{})
	go func() { g.close(); close(done) }()
	<-f.started
	select {
	case <-done:
		t.Fatal("released a link still reported connected")
	case <-time.After(75 * time.Millisecond):
	}
	f.connected.Store(false)
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("cleanup did not observe physical disconnect")
	}
}

func TestGattDisconnectWaitIsBounded(t *testing.T) {
	g, _ := delayedDisconnectDevice(t)
	ctx, cancel := context.WithTimeout(context.Background(), 75*time.Millisecond)
	defer cancel()
	if err := disconnectRemoteGATT(ctx, g.bus, g.device); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected bounded cleanup, got %v", err)
	}
}

func TestGattCloseDoesNotDisconnectAnUnownedLink(t *testing.T) {
	g, f := delayedDisconnectDevice(t)
	g.ownedLink = false
	g.close()
	select {
	case <-f.started:
		t.Fatal("disconnected another client's link")
	default:
	}
}

func TestGattIdlePollingLimitsRadioTrafficAndCancels(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 250*time.Millisecond)
	defer cancel()
	reads := 0
	err := pollGatt(ctx, func(context.Context) ([]byte, error) {
		reads++
		return []byte{gattIdle}, nil
	}, func([]byte) error {
		t.Fatal("delivered an idle frame as payload")
		return nil
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("idle polling did not honor cancellation: %v", err)
	}
	if reads > 8 {
		t.Fatalf("idle control saturated the radio: %d ATT reads in 250 ms", reads)
	}
}

func TestGattPollingDeliversReplyAfterIdleWithoutLoss(t *testing.T) {
	packets := [][]byte{{gattIdle}, {gattIdle}, {gattData, 'a', 'b'}, {gattData, 'c'}, {gattEnd}}
	var received bytes.Buffer
	err := pollGatt(t.Context(), func(context.Context) ([]byte, error) {
		if len(packets) == 0 {
			t.Fatal("read past the end of the control stream")
		}
		packet := packets[0]
		packets = packets[1:]
		return packet, nil
	}, func(p []byte) error { _, err := received.Write(p); return err })
	if err != nil || received.String() != "abc" || len(packets) != 0 {
		t.Fatalf("reply after idle: payload=%q pending=%d error=%v", received.String(), len(packets), err)
	}
}
