//go:build linux && !android

package main

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/schollz/croc/v11/src/engine"
)

// Same connection strategy as Open QuickShare's join_wifi: join the phone's
// WPA2 group as a station, then restore the previous network on disconnect.
// Implemented via NetworkManager D-Bus so credentials never enter argv/logs.
type stationOffer struct {
	SSID string `json:"ssid"`
	PSK  string `json:"psk"`
}

func (o stationOffer) valid() bool {
	return len([]byte(o.SSID)) > 0 && len([]byte(o.SSID)) <= 32 && len(o.PSK) >= 8 && len(o.PSK) <= 63
}

type linuxStationNetwork struct {
	*linuxDirectNetwork
	offer     stationOffer
	prior     dbus.ObjectPath
	closeOnce sync.Once
}

func joinLinuxStation(ctx context.Context, offer stationOffer) (engine.WiFiDirectNetwork, error) {
	if !offer.valid() {
		return nil, errors.New("Invalid authenticated Wi-Fi group credentials")
	}
	bus, err := dbus.ConnectSystemBus()
	if err != nil {
		return nil, err
	}
	n, err := startLinuxStation(ctx, bus, offer)
	if err != nil {
		bus.Close()
	}
	return n, err
}
func startLinuxStation(ctx context.Context, bus *dbus.Conn, offer stationOffer) (*linuxStationNetwork, error) {
	device, err := nmStationDevice(ctx, bus)
	if err != nil {
		return nil, err
	}
	n := &linuxStationNetwork{linuxDirectNetwork: &linuxDirectNetwork{bus: bus, device: device}, offer: offer}
	var active dbus.ObjectPath
	if nmProperty(ctx, bus, device, nmDevice, "ActiveConnection", &active) == nil && active != "/" {
		_ = nmProperty(ctx, bus, active, nmService+".Connection.Active", "Connection", &n.prior)
	}
	return n, nil
}
func (n *linuxStationNetwork) DeviceAddress() string         { v, _ := json.Marshal(n.offer); return string(v) }
func (n *linuxStationNetwork) LocalIP() net.IP               { return n.ip }
func (n *linuxStationNetwork) Prepare(context.Context) error { return nil }
func (n *linuxStationNetwork) Activate(ctx context.Context) error {
	if n.active != "" {
		return nil
	}
	settings := map[string]map[string]dbus.Variant{
		"connection":               {"id": dbus.MakeVariant("Croc temporary Wi-Fi group"), "type": dbus.MakeVariant("802-11-wireless"), "autoconnect": dbus.MakeVariant(false)},
		"802-11-wireless":          {"ssid": dbus.MakeVariant([]byte(n.offer.SSID)), "mode": dbus.MakeVariant("infrastructure"), "hidden": dbus.MakeVariant(true)},
		"802-11-wireless-security": {"key-mgmt": dbus.MakeVariant("wpa-psk"), "psk": dbus.MakeVariant(n.offer.PSK)},
		"ipv4":                     {"method": dbus.MakeVariant("auto"), "never-default": dbus.MakeVariant(true), "ignore-auto-dns": dbus.MakeVariant(true)},
		"ipv6":                     {"method": dbus.MakeVariant("disabled")},
	}
	var profile dbus.ObjectPath
	var result map[string]dbus.Variant
	options := map[string]dbus.Variant{"persist": dbus.MakeVariant("volatile"), "bind-activation": dbus.MakeVariant("dbus-client")}
	// NM performs directed discovery for this hidden WPA2 profile, including
	// waiting for the newly formed group's first beacon; no P2P StartFind.
	return n.bus.Object(nmService, nmRoot).CallWithContext(ctx, nmService+".AddAndActivateConnection2", 0, settings, n.device, dbus.ObjectPath("/"), options).Store(&profile, &n.active, &result)
}
func (n *linuxStationNetwork) Ready(ctx context.Context) error {
	if err := n.Activate(ctx); err != nil {
		return err
	}
	return n.linuxDirectNetwork.Ready(ctx)
}
func (n *linuxStationNetwork) Close() error {
	n.closeOnce.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if n.active != "" {
			_ = n.bus.Object(nmService, nmRoot).CallWithContext(ctx, nmService+".DeactivateConnection", 0, n.active).Err
			// Restore only if our connection still owns the radio. A user selecting
			// another network while connected must not have that selection replaced.
			var current dbus.ObjectPath
			if n.prior != "" && n.prior != "/" && nmProperty(ctx, n.bus, n.device, nmDevice, "ActiveConnection", &current) == nil && (current == "/" || current == n.active) {
				_ = n.bus.Object(nmService, nmRoot).CallWithContext(ctx, nmService+".ActivateConnection", 0, n.prior, n.device, dbus.ObjectPath("/")).Err
			}
		}
		_ = n.bus.Close()
	})
	return nil
}

func nmStationDevice(ctx context.Context, bus *dbus.Conn) (dbus.ObjectPath, error) {
	var devices []dbus.ObjectPath
	if err := bus.Object(nmService, nmRoot).CallWithContext(ctx, nmService+".GetAllDevices", 0).Store(&devices); err != nil {
		return "", err
	}
	for _, d := range devices {
		var kind uint32
		if nmProperty(ctx, bus, d, nmDevice, "DeviceType", &kind) == nil && kind == 2 {
			return d, nil
		}
	}
	return "", errors.New("No NetworkManager Wi-Fi station interface")
}
