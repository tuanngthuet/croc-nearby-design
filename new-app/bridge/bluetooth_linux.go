//go:build linux && !android

package main

import (
	"context"
	"errors"
	"net"
	"time"

	"github.com/schollz/croc/v11/src/engine"
	"github.com/schollz/croc/v11/src/discovery"
	"github.com/tuanngthuet/croc-nearby-design/new-app/native/bluez"
)

func bluetoothRadioStatus() string {
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	_, err := (bluez.Provider{}).Probe(ctx)
	switch {
	case err == nil:
		return "available"
	case errors.Is(err, bluez.ErrRadioOff):
		return "radio_off"
	case errors.Is(err, bluez.ErrPermissionDenied):
		return "permission_denied"
	case errors.Is(err, bluez.ErrNoAdapter):
		return "unsupported"
	default:
		return "unavailable"
	}
}

func startBluetoothNearby(e *engine.Engine, service *discovery.Service, name string) (bluetoothNearby, string) {
	p2pNameStatus(true)
	provider := bluez.Provider{}
	ctx := context.Background()
	server, err := provider.StartGATT(ctx, bluez.Metadata{Token: service.DiscoveryToken(), Name: name, WiFiDirect: supportsWiFiDirect(wifiDirectStatus())})
	advertising := false
	if err == nil {
		if err := e.AttachNearbyControl(server); err == nil {
			advertising = true
		} else {
			server.Close()
		}
	}
	scanner, scanErr := provider.StartScan(ctx, func(peer bluez.Observation) {
		caps := discovery.CapFileSend | discovery.CapFileReceive | discovery.CapBLEBootstrap
		if peer.Metadata.WiFiDirect {
			caps |= discovery.CapWiFiDirect
		}
		service.UpsertBLECandidate(peer.Metadata.Token, peer.Metadata.Name, peer.Endpoint,
			caps)
	}, e.PlatformActive)
	session := &linuxBluetoothNearby{server: server, scanner: scanner}
	switch {
	case advertising && scanErr == nil:
		return session, "available"
	case advertising:
		return session, "advertise_only"
	case scanErr == nil:
		return session, "scan_only"
	case errors.Is(err, bluez.ErrRadioOff) || errors.Is(scanErr, bluez.ErrRadioOff):
		return nil, "radio_off"
	case errors.Is(err, bluez.ErrPermissionDenied) || errors.Is(scanErr, bluez.ErrPermissionDenied):
		return nil, "permission_denied"
	default:
		return nil, "unavailable"
	}
}

type linuxBluetoothNearby struct {
	server  *bluez.GATTServer
	scanner *bluez.Scanner
}

func (s *linuxBluetoothNearby) Status() string {
	advertising := false
	scanning := false
	if s.server != nil {
		select {
		case <-s.server.Done():
		default:
			advertising = s.server.Advertising()
		}
	}
	if s.scanner != nil {
		select {
		case <-s.scanner.Done():
		default:
			scanning = true
		}
	}
	switch {
	case advertising && scanning:
		return "available"
	case advertising:
		return "advertise_only"
	case scanning:
		return "scan_only"
	default:
		return "unavailable"
	}
}

func (s *linuxBluetoothNearby) Close() error {
	if s.scanner != nil {
		_ = s.scanner.Close()
	}
	if s.server != nil {
		_ = s.server.Close()
	}
	return nil
}

func dialBluetoothControl(endpoint string) func(context.Context) (net.Conn, error) {
	if endpoint == "" {
		return nil
	}
	return func(ctx context.Context) (net.Conn, error) {
		return (bluez.Provider{}).DialGATT(ctx, endpoint)
	}
}
