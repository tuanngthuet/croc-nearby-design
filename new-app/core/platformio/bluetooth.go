package platformio

import (
	"errors"
	"net"
	"sync"
	"time"
)

// AvailabilityState describes whether a runtime capability is usable per Section 9.4.
type AvailabilityState string

const (
	AvailAvailable        AvailabilityState = "available"
	AvailUnsupported      AvailabilityState = "unsupported"
	AvailPermissionDenied AvailabilityState = "permission_denied"
	AvailRadioOff         AvailabilityState = "radio_off"
	AvailServiceMissing   AvailabilityState = "service_missing"
	AvailBusy             AvailabilityState = "busy"
)

// CapabilityEntry reports one runtime capability's availability and diagnostic reason.
type CapabilityEntry struct {
	Name   string            `json:"name"`
	Status AvailabilityState `json:"status"`
	Reason string            `json:"reason,omitempty"`
}

// BluetoothAdapter defines the native OS adapter contract for BLE GATT bootstrap
// and Bluetooth Classic RFCOMM stream connections across Windows, Linux, and Android.
type BluetoothAdapter interface {
	Capabilities() []CapabilityEntry
	DialRFCOMM(btAddr string, serviceUUID string, timeout time.Duration) (net.Conn, error)
	ListenRFCOMM(serviceUUID string) (net.Listener, error)
}

const (
	// ServiceUUIDBLEBootstrap is the dedicated 128-bit UUID for BLE advertisement & GATT bootstrap.
	ServiceUUIDBLEBootstrap = "c0de0001-7b4a-48f9-9c2d-8f0a4b1e0101"
	// ServiceUUIDClassicRFCOMM is the dedicated 128-bit UUID for Bluetooth Classic RFCOMM file stream.
	ServiceUUIDClassicRFCOMM = "c0de0002-7b4a-48f9-9c2d-8f0a4b1e0102"
)

var (
	adapterMu sync.RWMutex
	activeBT  BluetoothAdapter = &defaultBluetoothStub{}
)

// RegisterBluetoothAdapter allows platform native code or test harnesses to register an RFCOMM/BLE provider.
func RegisterBluetoothAdapter(adapter BluetoothAdapter) {
	adapterMu.Lock()
	defer adapterMu.Unlock()
	if adapter != nil {
		activeBT = adapter
	}
}

// CurrentBluetoothAdapter returns the registered native Bluetooth adapter.
func CurrentBluetoothAdapter() BluetoothAdapter {
	adapterMu.RLock()
	defer adapterMu.RUnlock()
	return activeBT
}

// RuntimeCapabilities returns the complete capability matrix defined in Section 9.4.
func RuntimeCapabilities(offlineOnly bool) []CapabilityEntry {
	btCaps := CurrentBluetoothAdapter().Capabilities()
	relayStatus := AvailAvailable
	relayReason := ""
	if offlineOnly {
		relayStatus = AvailUnsupported
		relayReason = "offline_only enabled"
	}

	base := []CapabilityEntry{
		{Name: "udp_discovery", Status: AvailAvailable},
		{Name: "file_send", Status: AvailAvailable},
		{Name: "file_receive", Status: AvailAvailable},
		{Name: "croc_relay", Status: relayStatus, Reason: relayReason},
	}
	return append(base, btCaps...)
}

type defaultBluetoothStub struct{}

func (d *defaultBluetoothStub) Capabilities() []CapabilityEntry {
	return []CapabilityEntry{
		{Name: "ble_scan", Status: AvailServiceMissing, Reason: "native BLE bridge not attached"},
		{Name: "ble_advertise", Status: AvailServiceMissing, Reason: "native BLE bridge not attached"},
		{Name: "ble_gatt_client", Status: AvailServiceMissing, Reason: "native BLE bridge not attached"},
		{Name: "ble_gatt_server", Status: AvailServiceMissing, Reason: "native BLE bridge not attached"},
		{Name: "classic_client", Status: AvailServiceMissing, Reason: "native RFCOMM bridge not attached"},
		{Name: "classic_server", Status: AvailServiceMissing, Reason: "native RFCOMM bridge not attached"},
	}
}

func (d *defaultBluetoothStub) DialRFCOMM(btAddr string, serviceUUID string, timeout time.Duration) (net.Conn, error) {
	return nil, errors.New("unsupported_capability: native RFCOMM bridge not attached")
}

func (d *defaultBluetoothStub) ListenRFCOMM(serviceUUID string) (net.Listener, error) {
	return nil, errors.New("unsupported_capability: native RFCOMM bridge not attached")
}
