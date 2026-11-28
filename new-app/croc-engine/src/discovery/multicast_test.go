package discovery

import (
	"encoding/json"
	"net"
	"testing"
	"time"

	"golang.org/x/net/ipv4"
)

// Exercise the full socket path with real multicast, including metadata
// refreshes; calling handlePacket alone cannot detect transport regressions.
func TestCrocReceivesMulticastAndRefreshesPeer(t *testing.T) {
	probe, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero})
	if err != nil {
		t.Fatal(err)
	}
	port := probe.LocalAddr().(*net.UDPAddr).Port
	probe.Close()
	s := NewService("local", 12345, CapFileReceive)
	s.udpPort = port
	loopback, err := net.InterfaceByName("lo")
	if err != nil {
		t.Fatal(err)
	}
	s.SetInterfaceProvider(func() ([]NetworkInterface, error) {
		return []NetworkInterface{{Index: loopback.Index, Name: loopback.Name, Address: "127.0.0.1"}}, nil
	})
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	defer s.Stop()
	sender, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 2)})
	if err != nil {
		t.Fatal(err)
	}
	defer sender.Close()
	packet := ipv4.NewPacketConn(sender)
	if err := packet.SetMulticastLoopback(true); err != nil {
		t.Fatal(err)
	}
	send := func(name string, port int) {
		t.Helper()
		raw, err := json.Marshal(Announcement{ProtocolVersion: DiscoveryProtocolVer, DiscoveryToken: "remote-token", DisplayName: name, ControlPort: port, Capabilities: CapFileSend})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := packet.WriteTo(raw, &ipv4.ControlMessage{IfIndex: loopback.Index, Src: net.IPv4(127, 0, 0, 2)}, &net.UDPAddr{IP: net.ParseIP(MulticastAddress), Port: s.udpPort}); err != nil {
			t.Fatal(err)
		}
	}
	await := func(name, endpoint string) time.Time {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			peers := s.Peers()
			if len(peers) == 1 && peers[0].DiscoveryToken == "remote-token" && peers[0].DisplayName == name && peers[0].LANAddr == endpoint && peers[0].InterfaceName == loopback.Name && len(peers[0].Sources) == 1 && peers[0].Sources[0] == "udp" {
				return peers[0].LastSeen
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("multicast not received: %+v", s.Peers())
		return time.Time{}
	}
	// A wildcard bind must not turn discovery back into unicast/broadcast.
	forbidden, err := json.Marshal(Announcement{ProtocolVersion: DiscoveryProtocolVer, DiscoveryToken: "wrong-destination", ControlPort: 1234})
	if err != nil {
		t.Fatal(err)
	}
	for _, destination := range []net.IP{net.IPv4(127, 0, 0, 1), net.IPv4(127, 255, 255, 255)} {
		if _, err := sender.WriteToUDP(forbidden, &net.UDPAddr{IP: destination, Port: s.udpPort}); err != nil {
			t.Fatal(err)
		}
	}
	send("remote", 23456)
	first := await("remote", "127.0.0.2:23456")
	time.Sleep(350 * time.Millisecond) // allow the per-source anti-flood window
	send("renamed", 34567)
	if !await("renamed", "127.0.0.2:34567").After(first) {
		t.Fatal("presence did not refresh")
	}
}

func TestCrocMulticastStartReportsOccupiedPort(t *testing.T) {
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	s := NewService("local", 12345, CapFileReceive)
	s.udpPort = conn.LocalAddr().(*net.UDPAddr).Port
	if err := s.Start(); err == nil {
		s.Stop()
		t.Fatal("occupied port accepted")
	}
	s.Stop()
}
