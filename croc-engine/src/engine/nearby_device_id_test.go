package engine

import (
	"path/filepath"
	"testing"
)

func TestNearbyDeviceUUIDSurvivesRestart(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "profile")
	first, err := OpenWithNearbyStore(directory, nil)
	if err != nil {
		t.Fatal(err)
	}
	id, err := first.NearbyDeviceID()
	if err != nil {
		t.Fatal(err)
	}
	first.Shutdown()
	second, err := OpenWithNearbyStore(directory, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Shutdown()
	restored, err := second.NearbyDeviceID()
	if err != nil || restored != id {
		t.Fatalf("UUID changed after restart: %q %q %v", id, restored, err)
	}
	other, err := OpenWithNearbyStore(filepath.Join(t.TempDir(), "other"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Shutdown()
	different, err := other.NearbyDeviceID()
	if err != nil || different == id {
		t.Fatal("independent app profiles share a UUID", err)
	}
	if len(id) != 36 || id[14] != '8' {
		t.Fatalf("invalid device UUID: %q", id)
	}
}
