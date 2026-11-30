package bluez

import (
	"testing"

	"github.com/godbus/dbus/v5"
)

func TestRadioLossMatchesOnlyTheSelectedAdapterAndDaemon(t *testing.T) {
	adapter := dbus.ObjectPath("/org/bluez/hci0")
	other := dbus.ObjectPath("/org/bluez/hci1")
	const owner = ":1.20"
	for _, test := range []struct {
		name   string
		signal *dbus.Signal
		lost   bool
	}{
		{name: "no signal"},
		{name: "daemon restart", signal: &dbus.Signal{
			Sender: "org.freedesktop.DBus", Name: "org.freedesktop.DBus.NameOwnerChanged",
			Body: []any{daemon, owner, ":1.21"},
		}, lost: true},
		{name: "unrelated daemon", signal: &dbus.Signal{
			Sender: "org.freedesktop.DBus", Name: "org.freedesktop.DBus.NameOwnerChanged",
			Body: []any{"org.example.Service", owner, ":1.21"},
		}},
		{name: "untrusted sender", signal: &dbus.Signal{
			Sender: ":1.30", Name: "org.freedesktop.DBus.NameOwnerChanged",
			Body: []any{daemon, owner, ":1.21"},
		}},
		{name: "selected radio off", signal: &dbus.Signal{
			Sender: owner, Path: adapter, Name: propertyInterface + ".PropertiesChanged",
			Body: []any{adapterInterface, map[string]dbus.Variant{"Powered": dbus.MakeVariant(false)}},
		}, lost: true},
		{name: "other radio off", signal: &dbus.Signal{
			Sender: owner, Path: other, Name: propertyInterface + ".PropertiesChanged",
			Body: []any{adapterInterface, map[string]dbus.Variant{"Powered": dbus.MakeVariant(false)}},
		}},
		{name: "selected radio on", signal: &dbus.Signal{
			Sender: owner, Path: adapter, Name: propertyInterface + ".PropertiesChanged",
			Body: []any{adapterInterface, map[string]dbus.Variant{"Powered": dbus.MakeVariant(true)}},
		}},
		{name: "selected adapter removed", signal: &dbus.Signal{
			Sender: owner, Name: managerInterface + ".InterfacesRemoved",
			Body: []any{adapter, []string{adapterInterface}},
		}, lost: true},
		{name: "device removed", signal: &dbus.Signal{
			Sender: owner, Name: managerInterface + ".InterfacesRemoved",
			Body: []any{adapter, []string{deviceInterface}},
		}},
		{name: "malformed signal", signal: &dbus.Signal{
			Sender: owner, Name: managerInterface + ".InterfacesRemoved",
			Body: []any{adapter},
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			if lost := radioLost(test.signal, owner, adapter); lost != test.lost {
				t.Fatalf("radio loss = %v, want %v", lost, test.lost)
			}
		})
	}
}
