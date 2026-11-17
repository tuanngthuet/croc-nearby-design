// Package bluez provides native Bluetooth adapters for Linux.
package bluez

import (
	"context"
	"errors"
	"fmt"

	"github.com/godbus/dbus/v5"
	"golang.org/x/sys/unix"
)

const daemon = "org.bluez"
const adapterInterface = "org.bluez.Adapter1"
const deviceInterface = "org.bluez.Device1"

var (
	ErrNoAdapter        = failure{"unsupported_capability", "Bluetooth adapter unavailable"}
	ErrRadioOff         = failure{"radio_off", "Bluetooth radio is off"}
	ErrPermissionDenied = failure{"permission_denied", "Bluetooth access denied by the operating system"}
	ErrPeerExpired      = failure{"peer_expired", "BLE address expired; wait for discovery and reconnect"}
)

type failure struct{ code, message string }

func (f failure) Error() string              { return f.message }
func (f failure) BluetoothErrorCode() string { return f.code }

type Provider struct{}

type Capability struct {
	Powered      bool `json:"powered"`
	BLEScan      bool `json:"ble_scan"`
	BLEAdvertise bool `json:"ble_advertise"`
}

type adapter struct {
	path    dbus.ObjectPath
	address string
}

type deviceObjects map[dbus.ObjectPath]map[string]map[string]dbus.Variant

func objects(ctx context.Context, bus *dbus.Conn) (deviceObjects, error) {
	var all deviceObjects
	err := bus.Object(daemon, "/").CallWithContext(ctx,
		"org.freedesktop.DBus.ObjectManager.GetManagedObjects", 0).Store(&all)
	return all, err
}

func selectAdapter(all deviceObjects) (adapter, error) {
	var selected adapter
	available := false
	for id, interfaces := range all {
		properties := interfaces[adapterInterface]
		if properties == nil {
			continue
		}
		available = true
		powered, _ := properties["Powered"].Value().(bool)
		address, _ := properties["Address"].Value().(string)
		if powered && address != "" && (selected.path == "" || id < selected.path) {
			selected = adapter{path: id, address: address}
		}
	}
	if selected.path != "" {
		return selected, nil
	}
	if available {
		return adapter{}, ErrRadioOff
	}
	return adapter{}, ErrNoAdapter
}

func (Provider) Probe(ctx context.Context) (_ Capability, resultErr error) {
	defer func() { resultErr = classifyBluetoothError(resultErr) }()
	bus, err := dbus.ConnectSystemBus()
	if err != nil {
		return Capability{}, err
	}
	defer bus.Close()
	all, err := objects(ctx, bus)
	if err != nil {
		return Capability{}, err
	}
	local, err := selectAdapter(all)
	if err != nil {
		return Capability{}, err
	}
	result := Capability{Powered: true, BLEScan: true}
	result.BLEAdvertise = all[local.path]["org.bluez.LEAdvertisingManager1"] != nil
	return result, nil
}

func isDBusError(err error, name string) bool {
	var remote dbus.Error
	if errors.As(err, &remote) {
		return remote.Name == name
	}
	var pointer *dbus.Error
	return errors.As(err, &pointer) && pointer != nil && pointer.Name == name
}

func classifyBluetoothError(err error) error {
	if err == nil || errors.Is(err, ErrPermissionDenied) {
		return err
	}
	if errors.Is(err, unix.EACCES) || errors.Is(err, unix.EPERM) ||
		isDBusError(err, "org.freedesktop.DBus.Error.AccessDenied") {
		return fmt.Errorf("%w: %w", ErrPermissionDenied, err)
	}
	return err
}
