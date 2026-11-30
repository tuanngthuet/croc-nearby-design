//go:build linux && !android

package main

import (
	"bufio"
	"context"
	"os/exec"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

const directFixtureDevice = dbus.ObjectPath("/org/freedesktop/NetworkManager/Devices/1")
const directFixturePeer = dbus.ObjectPath("/org/freedesktop/NetworkManager/WifiP2PPeers/1")

type directDiscoveryFixture struct {
	started, available, stopped atomic.Bool
	ready, deactivated          atomic.Bool
	activations                 atomic.Int32
	finds                       atomic.Int32
	recoverFind                 bool
	station                     bool
	restored                    atomic.Bool
	settingsMu                  sync.Mutex
	settings                    map[string]map[string]dbus.Variant
}

func (f *directDiscoveryFixture) AddAndActivateConnection2(settings map[string]map[string]dbus.Variant, _ dbus.ObjectPath, _ dbus.ObjectPath, _ map[string]dbus.Variant) (dbus.ObjectPath, dbus.ObjectPath, map[string]dbus.Variant, *dbus.Error) {
	f.settingsMu.Lock()
	f.settings = settings
	f.settingsMu.Unlock()
	f.activations.Add(1)
	return "/profile", "/active", map[string]dbus.Variant{}, nil
}
func (f *directDiscoveryFixture) DeactivateConnection(dbus.ObjectPath) *dbus.Error {
	f.deactivated.Store(true)
	return nil
}

func (f *directDiscoveryFixture) GetAllDevices() ([]dbus.ObjectPath, *dbus.Error) {
	return []dbus.ObjectPath{directFixtureDevice}, nil
}
func (f *directDiscoveryFixture) StartFind(map[string]dbus.Variant) *dbus.Error {
	f.started.Store(true)
	if f.finds.Add(1) >= 2 && f.recoverFind {
		f.available.Store(true)
	}
	return nil
}
func (f *directDiscoveryFixture) StopFind() *dbus.Error { f.stopped.Store(true); return nil }
func (f *directDiscoveryFixture) Get(iface, key string) (dbus.Variant, *dbus.Error) {
	var value any
	switch iface + "." + key {
	case nmDevice + ".DeviceType":
		value = uint32(30)
		if f.station {
			value = uint32(2)
		}
	case nmDevice + ".ActiveConnection":
		value = dbus.ObjectPath("/prioractive")
		if f.deactivated.Load() {
			value = dbus.ObjectPath("/")
		}
	case nmService + ".Connection.Active.Connection":
		value = dbus.ObjectPath("/priorprofile")
	case nmDevice + ".State":
		value = uint32(30)
	case nmP2P + ".Peers":
		value = []dbus.ObjectPath{}
		if f.available.Load() {
			value = []dbus.ObjectPath{directFixturePeer}
		}
	case nmService + ".WifiP2PPeer.LastSeen":
		// NM may retain this timestamp across a later, valid discovery.
		value = int32(1)
	case nmService + ".WifiP2PPeer.HwAddress":
		value = "02:00:00:00:00:01"
	case nmService + ".Connection.Active.State":
		value = uint32(1)
		if f.ready.Load() {
			value = uint32(2)
		}
	case nmService + ".Connection.Active.Ip4Config":
		value = dbus.ObjectPath("/ip4")
	case nmService + ".IP4Config.AddressData":
		value = []map[string]dbus.Variant{{"address": dbus.MakeVariant("10.42.0.1")}}
	default:
		return dbus.Variant{}, dbus.NewError("org.freedesktop.DBus.Error.InvalidArgs", nil)
	}
	return dbus.MakeVariant(value), nil
}

// Neither host nor client may wait for peer discovery before returning the
// local hint: the other platform has not started its Join/discovery yet.
func TestLinuxDirectReturnsHintPhaseBeforeWaitingForRemoteDiscovery(t *testing.T) {
	testLinuxDirectDiscovery(t, false)
}
func TestLinuxDirectRetriesAcknowledgedButUnstartedScan(t *testing.T) {
	testLinuxDirectDiscovery(t, true)
}
func testLinuxDirectDiscovery(t *testing.T, recoverFind bool) {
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
	line := bufio.NewScanner(out)
	if !line.Scan() {
		t.Fatal("no private bus address")
	}
	server, err := dbus.Connect(line.Text())
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	if _, err := server.RequestName(nmService, dbus.NameFlagDoNotQueue); err != nil {
		t.Fatal(err)
	}
	f := &directDiscoveryFixture{recoverFind: recoverFind}
	for _, export := range []struct {
		path  dbus.ObjectPath
		iface string
	}{
		{nmRoot, nmService}, {directFixtureDevice, "org.freedesktop.DBus.Properties"},
		{directFixtureDevice, nmP2P}, {directFixturePeer, "org.freedesktop.DBus.Properties"},
		{"/active", "org.freedesktop.DBus.Properties"}, {"/ip4", "org.freedesktop.DBus.Properties"},
	} {
		if err := server.Export(f, export.path, export.iface); err != nil {
			t.Fatal(err)
		}
	}
	client, err := dbus.Connect(line.Text())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	network, err := startLinuxDirect(ctx, client, `{"a":"02:00:00:00:00:01","f":2462}`)
	if err != nil {
		t.Fatal(err)
	}
	defer network.Close()
	if !f.started.Load() || f.available.Load() {
		t.Fatal("setup did not start discovery independently")
	}
	done := make(chan error, 1)
	go func() { done <- network.Prepare(ctx) }()
	select {
	case err := <-done:
		t.Fatalf("preparation accepted an unobserved peer: %v", err)
	case <-time.After(30 * time.Millisecond):
	}
	if !recoverFind {
		f.available.Store(true)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if network.peer != directFixturePeer {
		t.Fatal("prepared a different peer")
	}
	if recoverFind && f.finds.Load() < 2 {
		t.Fatal("pending AP scan was not retried")
	}
	// Starting OS negotiation must not wait for IPv4 or an additional BLE
	// acknowledgement: Android already issued its own P2P connect request.
	if err := network.Activate(ctx); err != nil {
		t.Fatal(err)
	}
	if err := network.Activate(ctx); err != nil {
		t.Fatal(err)
	}
	if f.activations.Load() != 1 || f.ready.Load() {
		t.Fatal("activation waited for readiness or created duplicate groups")
	}
	go func() { done <- network.Ready(ctx) }()
	select {
	case err := <-done:
		t.Fatalf("ready before OS group/IP: %v", err)
	case <-time.After(30 * time.Millisecond):
	}
	f.ready.Store(true)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if network.LocalIP().String() != "10.42.0.1" {
		t.Fatal("lost the P2P interface address")
	}
	if err := network.Close(); err != nil {
		t.Fatal(err)
	}
	if !f.stopped.Load() || !f.deactivated.Load() {
		t.Fatal("owned discovery session leaked")
	}
}

func (f *directDiscoveryFixture) ActivateConnection(profile, device, specific dbus.ObjectPath) (dbus.ObjectPath, *dbus.Error) {
	if profile != "/priorprofile" || device != directFixtureDevice {
		return "/", dbus.NewError("invalid restore", nil)
	}
	f.restored.Store(true)
	return "/restored", nil
}
func TestLinuxStationJoinsWithoutP2PAndRestoresNetwork(t *testing.T) {
	cmd := exec.Command("dbus-daemon", "--session", "--nofork", "--print-address=1")
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	line := bufio.NewScanner(out)
	if !line.Scan() {
		t.Fatal("no bus")
	}
	server, err := dbus.Connect(line.Text())
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	if _, err = server.RequestName(nmService, dbus.NameFlagDoNotQueue); err != nil {
		t.Fatal(err)
	}
	f := &directDiscoveryFixture{station: true}
	f.ready.Store(true)
	for _, e := range []struct {
		path  dbus.ObjectPath
		iface string
	}{
		{nmRoot, nmService}, {directFixtureDevice, "org.freedesktop.DBus.Properties"}, {"/prioractive", "org.freedesktop.DBus.Properties"}, {"/active", "org.freedesktop.DBus.Properties"}, {"/ip4", "org.freedesktop.DBus.Properties"},
	} {
		if err = server.Export(f, e.path, e.iface); err != nil {
			t.Fatal(err)
		}
	}
	client, err := dbus.Connect(line.Text())
	if err != nil {
		t.Fatal(err)
	}
	n, err := startLinuxStation(t.Context(), client, stationOffer{SSID: "DIRECT-test", PSK: "test-password"})
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	if err = n.Prepare(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err = n.Ready(t.Context()); err != nil {
		t.Fatal(err)
	}
	if f.finds.Load() != 0 || f.activations.Load() != 1 {
		t.Fatal("used P2P discovery or repeated activation")
	}
	f.settingsMu.Lock()
	if f.settings["802-11-wireless-security"]["psk"].Value() != "test-password" || f.settings["connection"]["type"].Value() != "802-11-wireless" {
		t.Fatal("wrong WPA2 station settings")
	}
	f.settingsMu.Unlock()
	if n.LocalIP().String() != "10.42.0.1" {
		t.Fatal("wrong local IP")
	}
	n.Close()
	n.Close()
	if !f.deactivated.Load() || !f.restored.Load() {
		t.Fatal("did not restore previous Wi-Fi")
	}
}
