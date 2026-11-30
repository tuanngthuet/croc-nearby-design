package discovery

import (
	"net"
	"testing"
	"time"
)

func TestStableDeviceUUIDMergesReloadedLANAndBLE(t *testing.T) {
	const id = "12345678-1234-4234-8234-123456789abc"
	receiver := NewService("receiver", 1234, CapFileReceive)
	original := NewService("Laptop", 2001, CapFileSend)
	reloaded := NewService("Renamed laptop", 2002, CapFileSend)
	for _, s := range []*Service{original, reloaded} {
		if err := s.SetDeviceID(id); err != nil {
			t.Fatal(err)
		}
	}
	if original.DiscoveryToken() != reloaded.DiscoveryToken() {
		t.Fatal("reload changed the BLE/LAN correlation marker")
	}
	receiver.UpsertBLECandidate(original.DiscoveryToken(), "Laptop", "old-radio", CapBLEBootstrap)
	ip := net.IPv4(192, 168, 1, 2)
	receiver.handlePacket(ip, original.announcement(), "wifi")
	receiver.rateLimit[ip.String()] = time.Now().Add(-time.Second)
	receiver.handlePacket(ip, reloaded.announcement(), "wifi")
	receiver.UpsertBLECandidate(reloaded.DiscoveryToken(), "Renamed laptop", "new-radio", CapBLEBootstrap)
	peers := receiver.Peers()
	if len(peers) != 1 {
		t.Fatalf("reload created %d devices", len(peers))
	}
	peer := peers[0]
	if peer.DeviceID != id || peer.DisplayName != "Renamed laptop" || peer.LANAddr != "192.168.1.2:2002" || peer.BLEAddress != "new-radio" || len(peer.Sources) != 2 {
		t.Fatalf("stale or unmerged device: %+v", peer)
	}
	if data, err := EncodeBLEAdvertisement(reloaded.DiscoveryToken(), true); err != nil || len(data) != 10 {
		t.Fatalf("UUID marker exceeds legacy BLE budget: %x %v", data, err)
	}
}

func TestSameNameDevicesKeepDifferentUUIDs(t *testing.T) {
	receiver := NewService("receiver", 1234, CapFileReceive)
	for i, id := range []string{"12345678-1234-4234-8234-123456789abc", "12345678-1234-4234-8234-123456789abd"} {
		sender := NewService("Same name", 2001, CapFileSend)
		if err := sender.SetDeviceID(id); err != nil {
			t.Fatal(err)
		}
		receiver.handlePacket(net.IPv4(192, 168, 1, byte(i+2)), sender.announcement())
	}
	if len(receiver.Peers()) != 2 {
		t.Fatal("merged different devices by display name")
	}
}

func TestDeviceUUIDValidationAndTokenBinding(t *testing.T) {
	s := NewService("receiver", 1234, CapFileReceive)
	for _, bad := range []string{"", "arbitrary", "12345678-1234-4234-8234-123456789abz", "12345678-1234-4234-8234-123456789ABC"} {
		if err := s.SetDeviceID(bad); err == nil {
			t.Fatalf("accepted invalid UUID %q", bad)
		}
	}
	raw := []byte(`{"v":1,"device_id":"12345678-1234-4234-8234-123456789abc","token":"different-token","port":2001}`)
	s.handlePacket(net.IPv4(192, 168, 1, 2), raw)
	if len(s.Peers()) != 0 {
		t.Fatal("accepted mismatched UUID/token")
	}
	// Legacy advertisements remain discoverable without claiming a stable UUID.
	s.handlePacket(net.IPv4(192, 168, 1, 3), []byte(`{"v":1,"token":"legacy","port":2001}`))
	if len(s.Peers()) != 1 {
		t.Fatal("legacy discovery was broken")
	}
}
