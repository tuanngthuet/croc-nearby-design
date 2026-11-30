//go:build linux && !android

package main

import (
	"context"
	"time"

	"github.com/godbus/dbus/v5"
)

const p2pNameService = "io.github.tuanngthuet.Croc.P2PName"

func p2pNameStatus(ensure bool) string {
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	bus, err := dbus.ConnectSystemBus()
	if err != nil {
		return "unavailable"
	}
	defer bus.Close()
	method := "GetStatus"
	if ensure {
		method = "EnsureName"
	}
	var result map[string]string
	err = bus.Object(p2pNameService, "/io/github/tuanngthuet/Croc/P2PName").CallWithContext(ctx, p2pNameService+"."+method, 0).Store(&result)
	if err != nil {
		return "helper_missing"
	}
	switch result["state"] {
	case "available", "missing_name":
		return result["state"]
	default:
		return "unavailable"
	}
}

func wifiDirectNameStatus() string {
	// Joining an Android-owned WPA2 group does not use a local WPS/P2P name.
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if bus, err := dbus.ConnectSystemBus(); err == nil {
		defer bus.Close()
		if _, err = nmStationDevice(ctx, bus); err == nil {
			return "available"
		}
	}
	return p2pNameStatus(false)
}
