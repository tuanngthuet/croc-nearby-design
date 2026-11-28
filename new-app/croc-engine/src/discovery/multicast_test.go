package discovery

import (
	"encoding/json"
	"net"
	"runtime"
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
	var (
		iface     NetworkInterface
		senderIP  net.IP
		rejectIPs []net.IP
	)
	if runtime.GOOS == "windows" {
		ifaces, err := systemInterfaces()
		if err != nil {
			t.Fatal(err)
		}
		if len(ifaces) == 0 {
			t.Skip("no active non-loopback IPv4 multicast interface on Windows")
		}
		iface = ifaces[0]
		senderIP = net.ParseIP(iface.Address)
		rejectIPs = []net.IP{senderIP}
	} else {
		iface = testLoopback(t)
		senderIP = net.IPv4(127, 0, 0, 2)
		rejectIPs = []net.IP{net.IPv4(127, 0, 0, 1), net.IPv4(127, 255, 255, 255)}
	}
	s.SetInterfaceProvider(func() ([]NetworkInterface, error) {
		return []NetworkInterface{iface}, nil
	})
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	defer s.Stop()
	sender, err := net.ListenUDP("udp4", &net.UDPAddr{IP: senderIP})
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
		group := &net.UDPAddr{IP: net.ParseIP(MulticastAddress), Port: s.udpPort}
		if runtime.GOOS == "windows" {
			if err := packet.SetMulticastInterface(&net.Interface{Index: iface.Index, Name: iface.Name}); err != nil {
				t.Fatal(err)
			}
			if _, err := packet.WriteTo(raw, nil, group); err != nil {
				t.Fatal(err)
			}
		} else {
			if _, err := packet.WriteTo(raw, &ipv4.ControlMessage{IfIndex: iface.Index, Src: senderIP}, group); err != nil {
				t.Fatal(err)
			}
		}
	}
	await := func(name, endpoint string) time.Time {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			peers := s.Peers()
			if len(peers) == 1 && peers[0].DiscoveryToken == "remote-token" && peers[0].DisplayName == name && peers[0].LANAddr == endpoint && peers[0].InterfaceName == iface.Name && len(peers[0].Sources) == 1 && peers[0].Sources[0] == "udp" {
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
	for _, destination := range rejectIPs {
		if _, err := sender.WriteToUDP(forbidden, &net.UDPAddr{IP: destination, Port: s.udpPort}); err != nil {
			t.Fatal(err)
		}
	}
	send("remote", 23456)
	first := await("remote", net.JoinHostPort(senderIP.String(), "23456"))
	time.Sleep(350 * time.Millisecond) // allow the per-source anti-flood window
	send("renamed", 34567)
	if !await("renamed", net.JoinHostPort(senderIP.String(), "34567")).After(first) {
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
