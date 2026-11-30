//go:build !linux && !android && !windows

package main

import (
	"context"
	"net"

	"github.com/schollz/croc/v11/src/engine"
	"github.com/schollz/croc/v11/src/discovery"
)

func startBluetoothNearby(*engine.Engine, *discovery.Service, string) (bluetoothNearby, string) {
	return nil, "unavailable"
}

func dialBluetoothControl(string) func(context.Context) (net.Conn, error) { return nil }
func bluetoothRadioStatus() string                                        { return "unavailable" }
