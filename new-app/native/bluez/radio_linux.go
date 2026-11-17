package bluez

import (
	"context"

	"github.com/godbus/dbus/v5"
)

func radioSignals(ctx context.Context, bus *dbus.Conn, owner string, adapter dbus.ObjectPath) (<-chan *dbus.Signal, error) {
	signals := make(chan *dbus.Signal, 8)
	bus.Signal(signals)
	for _, options := range [][]dbus.MatchOption{
		{dbus.WithMatchSender("org.freedesktop.DBus"), dbus.WithMatchInterface("org.freedesktop.DBus"), dbus.WithMatchMember("NameOwnerChanged"), dbus.WithMatchArg(0, daemon)},
		{dbus.WithMatchSender(owner), dbus.WithMatchObjectPath(adapter), dbus.WithMatchInterface("org.freedesktop.DBus.Properties"), dbus.WithMatchMember("PropertiesChanged"), dbus.WithMatchArg(0, adapterInterface)},
		{dbus.WithMatchSender(owner), dbus.WithMatchInterface("org.freedesktop.DBus.ObjectManager"), dbus.WithMatchMember("InterfacesRemoved")},
	} {
		if err := bus.AddMatchSignalContext(ctx, options...); err != nil {
			return nil, err
		}
	}
	return signals, nil
}

func watchRadio(ctx context.Context, bus *dbus.Conn, signals <-chan *dbus.Signal, owner string, adapter dbus.ObjectPath, stopped <-chan struct{}, closeResource func()) {
	defer closeResource()
	for {
		select {
		case <-ctx.Done():
			return
		case <-bus.Context().Done():
			return
		case <-stopped:
			return
		case signal, open := <-signals:
			if !open || radioLost(signal, owner, adapter) {
				return
			}
		}
	}
}

func radioLost(signal *dbus.Signal, owner string, adapter dbus.ObjectPath) bool {
	if signal == nil {
		return false
	}
	switch signal.Name {
	case "org.freedesktop.DBus.NameOwnerChanged":
		return signal.Sender == "org.freedesktop.DBus" && len(signal.Body) == 3 &&
			signal.Body[0] == daemon && signal.Body[1] == owner
	case "org.freedesktop.DBus.Properties.PropertiesChanged":
		if signal.Sender != owner || signal.Path != adapter || len(signal.Body) < 2 ||
			signal.Body[0] != adapterInterface {
			return false
		}
		props, _ := signal.Body[1].(map[string]dbus.Variant)
		powered, present := props["Powered"].Value().(bool)
		return present && !powered
	case "org.freedesktop.DBus.ObjectManager.InterfacesRemoved":
		if signal.Sender != owner || len(signal.Body) != 2 || signal.Body[0] != adapter {
			return false
		}
		interfaces, _ := signal.Body[1].([]string)
		for _, name := range interfaces {
			if name == adapterInterface {
				return true
			}
		}
	}
	return false
}
