package discovery

import (
	"encoding/json"
	"fmt"
	"net"
	"testing"
)

func TestUntrustedDiscoveryCannotGrowCachesWithoutBound(t *testing.T) {
	s := NewService("local", 1234, CapFileSend)
	for i := 0; i < maxRateSources*2; i++ {
		data, _ := json.Marshal(Announcement{ProtocolVersion: DiscoveryProtocolVer, DiscoveryToken: fmt.Sprint(i), DisplayName: "peer", ControlPort: 1234})
		s.handlePacket(net.IPv4(192, 168, byte(i>>8), byte(i)), data)
		s.UpsertBLECandidate(fmt.Sprint("ble", i), "BLE", fmt.Sprint("/peer/", i), CapBLEBootstrap)
	}
	if len(s.peers) > maxPeers || len(s.rateLimit) > maxRateSources {
		t.Fatalf("unbounded caches: peers=%d sources=%d", len(s.peers), len(s.rateLimit))
	}
}

func FuzzDiscoveryAnnouncement(f *testing.F) {
	f.Add([]byte(`{"v":1,"token":"peer","name":"phone","port":1234,"caps":64}`))
	f.Add([]byte{0, 255})
	f.Fuzz(func(t *testing.T, data []byte) {
		s := NewService("local", 1234, CapFileSend)
		s.handlePacket(net.IPv4(192, 168, 1, 2), data)
		for _, peer := range s.Peers() {
			if peer.DiscoveryToken == "" || len(peer.DisplayName) > 48 || peer.LANAddr == "" {
				t.Fatal("invalid announcement escaped validation")
			}
		}
	})
}
