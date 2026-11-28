package main

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/tuanngthuet/croc-nearby-design/new-app/native/bluez"
)

func TestBluetoothStatusTracksResourceClosure(t *testing.T) {
	if os.Getenv("CROC_TEST_BLUEZ") != "1" {
		t.Skip("enable CROC_TEST_BLUEZ=1 on Linux with BlueZ")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	provider := bluez.Provider{}
	server, err := provider.StartGATT(ctx, bluez.Metadata{Token: "status-test", Name: "Croc status test"})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	scanner, err := provider.StartScan(ctx, func(bluez.Observation) {}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer scanner.Close()
	session := &linuxBluetoothNearby{server: server, scanner: scanner}
	if status := session.Status(); status != "available" {
		t.Fatalf("unexpected initial status: %s", status)
	}
	server.Close()
	if status := session.Status(); status != "scan_only" {
		t.Fatalf("closed GATT server was still advertised as available: %s", status)
	}
	scanner.Close()
	if status := session.Status(); status != "unavailable" {
		t.Fatalf("closed Bluetooth resources were still available: %s", status)
	}
}
