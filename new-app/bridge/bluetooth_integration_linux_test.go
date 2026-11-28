//go:build linux && !android

package main

import (
	"context"
	"github.com/tuanngthuet/croc-nearby-design/new-app/native/bluez"
	"os"
	"testing"
)

func findBluetoothTestPeer(t *testing.T, ctx context.Context, provider bluez.Provider, name string) bluez.Observation {
	t.Helper()
	if override := os.Getenv("CROC_TEST_BLE_NAME"); override != "" {
		name = override
	}
	found := make(chan bluez.Observation, 1)
	scanner, err := provider.StartScan(ctx, func(peer bluez.Observation) {
		if peer.Metadata.Name == name || (peer.Metadata.Name == "" && os.Getenv("CROC_TEST_BLE_ALLOW_UNNAMED") == "1") {
			select {
			case found <- peer:
			default:
			}
		}
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer scanner.Close()
	t.Logf("looking for BLE peer %s", name)
	select {
	case peer := <-found:
		return peer
	case <-ctx.Done():
		t.Fatal("BLE peer discovery timed out")
		return bluez.Observation{}
	}
}
