package discovery

import (
	"encoding/json"
	"net"
	"testing"
	"time"
)

func TestBLETokenRotationPreservesIndependentLANObservation(t *testing.T) {
	service := NewService("Local", 0, CapFileReceive)
	packet, err := json.Marshal(Announcement{
		ProtocolVersion: DiscoveryProtocolVer, DiscoveryToken: "old",
		ControlPort: 43128, Capabilities: CapFileReceive,
	})
	if err != nil {
		t.Fatal(err)
	}
	service.handlePacket(net.IPv4(192, 168, 1, 2), packet)
	service.UpsertBLECandidate("old", "Remote", "/peer", CapBLEBootstrap)
	peers := service.Peers()
	if len(peers) != 1 || len(peers[0].Sources) != 2 {
		t.Fatalf("expected one merged candidate, got %+v", peers)
	}
	service.UpsertBLECandidate("new", "Remote", "/peer", CapBLEBootstrap)
	peers = service.Peers()
	if len(peers) != 2 {
		t.Fatalf("expected independent live observations, got %+v", peers)
	}
	for _, peer := range peers {
		if peer.DiscoveryToken == "old" && (peer.BLEAddress != "" || peer.Capabilities != CapFileReceive) {
			t.Fatalf("old token kept BLE endpoint or capabilities: %+v", peer)
		}
		if peer.DiscoveryToken == "new" && (peer.LANAddr != "" || peer.Capabilities != CapBLEBootstrap) {
			t.Fatalf("new token acquired unobserved LAN capabilities: %+v", peer)
		}
	}
	service.peers["old"].LastSeen = time.Now().Add(-2 * PeerExpiryTimeout)
	service.peers["old"].udpSeen = service.peers["old"].LastSeen
	peers = service.Peers()
	if len(peers) != 1 || peers[0].DiscoveryToken != "new" {
		t.Fatalf("expired token survived: %+v", peers)
	}
}

func TestBLEPresenceUsesRadioExpiryWithoutExtendingLAN(t *testing.T) {
	s := NewService("local", 0, CapFileSend)
	s.UpsertBLECandidate("0011223344556677", "phone", "radio", CapWiFiDirect)
	p := s.peers["0011223344556677"]
	p.udpSeen = time.Now().Add(-15 * time.Second)
	p.bleSeen = p.udpSeen
	p.LastSeen = p.udpSeen
	p.LANAddr = "192.0.2.1:1"
	peers := s.Peers()
	if len(peers) != 1 || len(peers[0].Sources) != 1 || peers[0].Sources[0] != "ble" || peers[0].LANAddr != "" {
		t.Fatalf("BLE grace incorrectly changed LAN presence: %+v", peers)
	}
	p.bleSeen = time.Now().Add(-BLEPeerExpiryTimeout - time.Second)
	if len(s.Peers()) != 0 {
		t.Fatal("departed BLE peer did not expire")
	}
}
