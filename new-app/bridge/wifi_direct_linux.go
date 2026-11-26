//go:build linux && !android

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/godbus/dbus/v5"
	"github.com/schollz/croc/v11/src/engine"
	"net"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

const nmService = "org.freedesktop.NetworkManager"
const nmRoot = dbus.ObjectPath("/org/freedesktop/NetworkManager")
const nmDevice = nmService + ".Device"
const nmP2P = nmDevice + ".WifiP2P"

type linuxWiFiDirect struct{}

func (linuxWiFiDirect) WiFiDirectHint(ctx context.Context) (string, error) {
	bus, err := dbus.ConnectSystemBus()
	if err != nil {
		return "", err
	}
	defer bus.Close()
	device, err := nmP2PDevice(ctx, bus)
	if err != nil {
		if station, stationErr := nmStationDevice(ctx, bus); stationErr == nil && station != "" {
			return `{"s":true}`, nil
		}
		return "", err
	}
	var address string
	_ = nmProperty(ctx, bus, device, nmP2P, "HwAddress", &address)
	if mac, err := net.ParseMAC(address); err == nil && len(mac) == 6 {
		return linuxDirectHint(ctx, bus, device, mac.String()), nil
	}
	// Older NetworkManager leaves HwAddress empty for a P2P device backed by
	// the station interface. Its p2p-dev- interface name identifies that radio.
	var name string
	if err := nmProperty(ctx, bus, device, nmDevice, "Interface", &name); err != nil {
		return "", err
	}
	if !strings.HasPrefix(name, "p2p-dev-") {
		return "", errors.New("NetworkManager did not expose a P2P device address")
	}
	iface, err := net.InterfaceByName(strings.TrimPrefix(name, "p2p-dev-"))
	if err != nil || iface == nil || len(iface.HardwareAddr) != 6 {
		return "", errors.New("Cannot identify the NetworkManager P2P radio")
	}
	return linuxDirectHint(ctx, bus, device, iface.HardwareAddr.String()), nil
}

// A single radio may only support station + P2P on the same channel. Send
// the active AP frequency over authenticated control, never in the beacon.
func linuxDirectHint(ctx context.Context, bus *dbus.Conn, device dbus.ObjectPath, address string) string {
	var p2pName string
	_ = nmProperty(ctx, bus, device, nmDevice, "Interface", &p2pName)
	station := strings.TrimPrefix(p2pName, "p2p-dev-")
	var devices []dbus.ObjectPath
	_ = bus.Object(nmService, nmRoot).CallWithContext(ctx, nmService+".GetAllDevices", 0).Store(&devices)
	var frequency uint32
	for _, path := range devices {
		var name string
		if nmProperty(ctx, bus, path, nmDevice, "Interface", &name) != nil || name != station {
			continue
		}
		var ap dbus.ObjectPath
		if nmProperty(ctx, bus, path, nmDevice+".Wireless", "ActiveAccessPoint", &ap) == nil && ap != "/" {
			_ = nmProperty(ctx, bus, ap, nmService+".AccessPoint", "Frequency", &frequency)
		}
	}
	value, _ := json.Marshal(struct {
		Address   string `json:"a"`
		Frequency uint32 `json:"f"`
		Initiates bool   `json:"i"`
		Station   bool   `json:"s"`
	}{address, frequency, wifiDirectHostStatus() == "available", true})
	return string(value)
}

func wifiDirectHostStatus() string {
	for _, path := range []string{"/usr/sbin/dnsmasq", "/usr/bin/dnsmasq"} {
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0111 != 0 {
			return "available"
		}
	}
	if _, err := exec.LookPath("dnsmasq"); err != nil {
		return "missing_dhcp_server"
	}
	return "available"
}
func (linuxWiFiDirect) CanHost() bool    { return wifiDirectHostStatus() == "available" }
func (linuxWiFiDirect) PreferHost() bool { return false }
func (p linuxWiFiDirect) HostForPeer(ctx context.Context, peer string) (engine.WiFiDirectNetwork, error) {
	hint, err := p.WiFiDirectHint(ctx)
	if err != nil {
		return nil, err
	}
	network, err := p.Join(ctx, peer)
	if err != nil {
		return nil, err
	}
	network.(*linuxDirectNetwork).hint = hint
	return network, nil
}
func (linuxWiFiDirect) Host(context.Context) (engine.WiFiDirectNetwork, error) {
	return nil, errors.New("NetworkManager requires a peer hint to negotiate a Wi-Fi Direct group")
}
func installWiFiDirect(e *engine.Engine) { e.SetWiFiDirectProvider(linuxWiFiDirect{}) }

func nmProperty(ctx context.Context, bus *dbus.Conn, path dbus.ObjectPath, iface, key string, dst any) error {
	var value dbus.Variant
	if err := bus.Object(nmService, path).CallWithContext(ctx, "org.freedesktop.DBus.Properties.Get", 0, iface, key).Store(&value); err != nil {
		return err
	}
	return dbus.Store([]any{value.Value()}, dst)
}

var errNoP2PDevice = errors.New("This Linux Wi-Fi adapter has no NetworkManager P2P device")

func nmP2PDevice(ctx context.Context, bus *dbus.Conn) (dbus.ObjectPath, error) {
	var devices []dbus.ObjectPath
	if err := bus.Object(nmService, nmRoot).CallWithContext(ctx, nmService+".GetAllDevices", 0).Store(&devices); err != nil {
		return "", err
	}
	for _, path := range devices {
		var kind uint32
		if nmProperty(ctx, bus, path, nmDevice, "DeviceType", &kind) == nil && kind == 30 {
			return path, nil
		}
	}
	return "", errNoP2PDevice
}
func wifiDirectStatus() string {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	bus, err := dbus.ConnectSystemBus()
	if err != nil {
		return "unavailable"
	}
	defer bus.Close()
	var hardware bool
	if nmProperty(ctx, bus, nmRoot, nmService, "WirelessHardwareEnabled", &hardware) == nil && !hardware {
		return "hardware_blocked"
	}
	var enabled bool
	if nmProperty(ctx, bus, nmRoot, nmService, "WirelessEnabled", &enabled) != nil {
		return "unavailable"
	}
	if !enabled {
		return "radio_off"
	}
	if _, err := nmStationDevice(ctx, bus); err != nil {
		if errors.Is(err, errNoP2PDevice) {
			return "unsupported"
		}
		return "unavailable"
	}
	return "available"
}

type linuxDirectNetwork struct {
	bus            *dbus.Conn
	device, active dbus.ObjectPath
	ip             net.IP
	once           sync.Once
	finding        bool
	peer           dbus.ObjectPath
	mac            net.HardwareAddr
	hint, target   string
}

func (n *linuxDirectNetwork) DeviceAddress() string { return n.hint }
func (n *linuxDirectNetwork) LocalIP() net.IP       { return n.ip }
func (n *linuxDirectNetwork) Close() error {
	n.once.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		if n.active != "" {
			_ = n.bus.Object(nmService, nmRoot).CallWithContext(ctx, nmService+".DeactivateConnection", 0, n.active).Err
		}
		if n.finding {
			_ = n.bus.Object(nmService, n.device).CallWithContext(ctx, nmP2P+".StopFind", 0).Err
		}
		n.bus.Close()
	})
	return nil
}
func (linuxWiFiDirect) Join(ctx context.Context, address string) (engine.WiFiDirectNetwork, error) {
	if strings.HasPrefix(address, "{") {
		var offer stationOffer
		if json.Unmarshal([]byte(address), &offer) == nil && offer.SSID != "" {
			return joinLinuxStation(ctx, offer)
		}
	}
	bus, err := dbus.ConnectSystemBus()
	if err != nil {
		return nil, err
	}
	network, err := startLinuxDirect(ctx, bus, address)
	if err != nil {
		return nil, err
	}
	return network, nil
}

func startLinuxDirect(ctx context.Context, bus *dbus.Conn, address string) (_ *linuxDirectNetwork, resultErr error) {
	defer func() {
		if resultErr != nil {
			_ = bus.Close()
		}
	}()
	if strings.HasPrefix(address, "{") {
		var hint struct {
			Address string `json:"a"`
		}
		if len(address) > 512 || json.Unmarshal([]byte(address), &hint) != nil {
			return nil, errors.New("Invalid Wi-Fi Direct peer hint")
		}
		address = hint.Address
	}
	mac, err := net.ParseMAC(address)
	byName := strings.HasPrefix(address, "name:") && len(address) > 5 && len(address) <= 64
	if !byName && (err != nil || len(mac) != 6) {
		return nil, errors.New("Invalid Wi-Fi Direct peer address")
	}
	device, err := nmP2PDevice(ctx, bus)
	if err != nil {
		bus.Close()
		return nil, err
	}
	network := &linuxDirectNetwork{bus: bus, device: device, target: address, mac: mac}
	keep := false
	defer func() {
		if !keep {
			network.Close()
		}
	}()
	var state uint32
	if err := nmProperty(ctx, bus, device, nmDevice, "State", &state); err != nil {
		return nil, err
	}
	if state >= 40 && state <= 110 {
		return nil, errors.New("Wi-Fi Direct is already in use by another connection")
	}
	if err := bus.Object(nmService, device).CallWithContext(ctx, nmP2P+".StartFind", 0, map[string]dbus.Variant{"timeout": dbus.MakeVariant(int32(120))}).Err; err != nil {
		return nil, err
	}
	network.finding = true
	keep = true
	return network, nil
}

// Both peers must start discovery before either waits for a peer. In
// particular, Linux hosting must return its hint before Android starts Join.
func (network *linuxDirectNetwork) Prepare(ctx context.Context) error {
	bus, device, address, mac := network.bus, network.device, network.target, network.mac
	byName := strings.HasPrefix(address, "name:")
	var err error
	var peer dbus.ObjectPath
	nextFind := time.Now().Add(8 * time.Second)
	for peer == "" {
		var peers []dbus.ObjectPath
		if err := nmProperty(ctx, bus, device, nmP2P, "Peers", &peers); err != nil {
			return err
		}
		matches := 0
		for _, candidate := range peers {
			// NetworkManager can retain a valid peer without renewing LastSeen
			// in each discovery window. Connect performs live OS negotiation;
			// the data session is still pinned to authenticated BLE identity.
			var found, name string
			if nmProperty(ctx, bus, candidate, nmService+".WifiP2PPeer", "HwAddress", &found) != nil {
				continue
			}
			if byName {
				_ = nmProperty(ctx, bus, candidate, nmService+".WifiP2PPeer", "Name", &name)
			}
			if (!byName && strings.EqualFold(found, mac.String())) || (byName && name == strings.TrimPrefix(address, "name:")) {
				matches++
				peer = candidate
				mac, err = net.ParseMAC(found)
				if err != nil {
					return err
				}
			}
		}
		if matches > 1 {
			return errors.New("More than one Wi-Fi Direct peer has this device name")
		}
		if peer != "" {
			break
		}
		// NetworkManager may acknowledge StartFind even though supplicant
		// rejects the asynchronous scan while an AP scan is still pending.
		// Renew our own discovery request instead of waiting the full setup
		// timeout for a find operation that never actually started.
		if !time.Now().Before(nextFind) {
			_ = bus.Object(nmService, device).CallWithContext(ctx, nmP2P+".StopFind", 0).Err
			// StopFind is asynchronous at the supplicant/driver boundary.
			// Give its pending scan completion time to drain before StartFind.
			timer := time.NewTimer(500 * time.Millisecond)
			select {
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			case <-timer.C:
			}
			if err := bus.Object(nmService, device).CallWithContext(ctx, nmP2P+".StartFind", 0, map[string]dbus.Variant{"timeout": dbus.MakeVariant(int32(120))}).Err; err != nil {
				return fmt.Errorf("Wi-Fi Direct restart discovery: %w", err)
			}
			nextFind = time.Now().Add(8 * time.Second)
		}
		if err := directWait(ctx); err != nil {
			return fmt.Errorf("Wi-Fi Direct discovery: %w", err)
		}
	}
	network.peer, network.mac = peer, mac
	return nil
}

func (network *linuxDirectNetwork) Activate(ctx context.Context) error {
	if network.active != "" {
		return nil
	}
	bus, device, peer, mac := network.bus, network.device, network.peer, network.mac
	settings := map[string]map[string]dbus.Variant{
		"connection": {"id": dbus.MakeVariant("Croc Wi-Fi Direct"), "type": dbus.MakeVariant("wifi-p2p"), "autoconnect": dbus.MakeVariant(false)},
		"wifi-p2p":   {"peer": dbus.MakeVariant(mac.String()), "wps-method": dbus.MakeVariant(uint32(4))},
		"ipv4":       {"method": dbus.MakeVariant("auto"), "never-default": dbus.MakeVariant(true), "ignore-auto-dns": dbus.MakeVariant(true)},
		"ipv6":       {"method": dbus.MakeVariant("disabled")},
	}
	var profile dbus.ObjectPath
	var result map[string]dbus.Variant
	options := map[string]dbus.Variant{"persist": dbus.MakeVariant("volatile"), "bind-activation": dbus.MakeVariant("dbus-client")}
	if err := bus.Object(nmService, nmRoot).CallWithContext(ctx, nmService+".AddAndActivateConnection2", 0, settings, device, peer, options).Store(&profile, &network.active, &result); err != nil {
		return err
	}
	return nil
}

func (network *linuxDirectNetwork) Ready(ctx context.Context) error {
	if err := network.Activate(ctx); err != nil {
		return err
	}
	bus := network.bus
	var state uint32
	for {
		if err := nmProperty(ctx, bus, network.active, nmService+".Connection.Active", "State", &state); err != nil {
			return err
		}
		if state >= 3 {
			return errors.New("Wi-Fi Direct connection failed or was rejected")
		}
		if state == 2 {
			var config dbus.ObjectPath
			if err := nmProperty(ctx, bus, network.active, nmService+".Connection.Active", "Ip4Config", &config); err != nil {
				return err
			}
			var addresses []map[string]dbus.Variant
			if err := nmProperty(ctx, bus, config, nmService+".IP4Config", "AddressData", &addresses); err != nil {
				return err
			}
			for _, item := range addresses {
				if ip, ok := item["address"].Value().(string); ok {
					network.ip = net.ParseIP(ip).To4()
					if network.ip != nil {
						return nil
					}
				}
			}
		}
		if err := directWait(ctx); err != nil {
			return fmt.Errorf("Wi-Fi Direct activation: %w", err)
		}
	}
}
func directWait(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(200 * time.Millisecond):
		return nil
	}
}
