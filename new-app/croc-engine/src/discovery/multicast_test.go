package discovery

import (
	"context"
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
		rejectIPs = nil
	} else {
		iface = testLoopback(t)
		senderIP = net.IPv4(127, 0, 0, 2)
		rejectIPs = []net.IP{net.IPv4(127, 255, 255, 255)}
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
	// A wildcard bind must not accept broadcast discovery.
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
	// A directed response must refresh the same candidate even when incoming
	// multicast is filtered by the Wi-Fi network.
	directed, _ := json.Marshal(Announcement{ProtocolVersion: DiscoveryProtocolVer, DiscoveryToken: "remote-token", DisplayName: "direct", ControlPort: 23456, Capabilities: CapFileSend})
	if _, err := sender.WriteToUDP(directed, &net.UDPAddr{IP: net.ParseIP(iface.Address), Port: s.udpPort}); err != nil {
		t.Fatal(err)
	}
	await("direct", net.JoinHostPort(senderIP.String(), "23456"))
	time.Sleep(350 * time.Millisecond)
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

func TestDiscoveryRepliesAreBoundedAndSkipSelf(t *testing.T) {
	transport := &multicastTransport{joined: map[int]NetworkInterface{1: {Address: "192.168.1.2"}}, replies: make(map[string]time.Time)}
	now := time.Now()
	for _, ip := range []string{"192.168.1.2", "0.0.0.0", "239.255.255.250", "255.255.255.255"} {
		if transport.allowReply(net.ParseIP(ip), now) {
			t.Fatalf("replied to %s", ip)
		}
	}
	peer := net.ParseIP("192.168.1.3")
	if !transport.allowReply(peer, now) || transport.allowReply(peer, now.Add(time.Millisecond)) {
		t.Fatal("per-peer rate limit failed")
	}
	if !transport.allowReply(peer, now.Add(AnnounceBaseInterval)) {
		t.Fatal("reply did not resume")
	}
	transport.replies = make(map[string]time.Time)
	for i := 0; i < maxRateSources; i++ {
		transport.replies[net.IPv4(10, 0, byte(i/256), byte(i%256)).String()] = now
	}
	if transport.allowReply(peer, now) {
		t.Fatal("reply table exceeded bound")
	}
	if !transport.allowReply(peer, now.Add(AnnounceBaseInterval)) {
		t.Fatal("expired entries retained")
	}
}

func TestMulticastRequestGetsDirectedReplyWithoutReplyLoop(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("loopback interface fixture requires Unix")
	}
	iface := testLoopback(t)
	transport, err := openMulticast(unusedPort(t), func() ([]NetworkInterface, error) { return []NetworkInterface{iface}, nil })
	if err != nil {
		t.Fatal(err)
	}
	defer transport.close()
	if err = transport.refresh(); err != nil {
		t.Fatal(err)
	}
	peer, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 2)})
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	// Route replies to this simulated peer's socket; requests still go to the
	// transport's actual receive port. No multicast return path is needed.
	transport.group.Port = peer.LocalAddr().(*net.UDPAddr).Port
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	observed := make(chan string, 4)
	response := []byte(`{"v":1,"name":"linux"}`)
	go func() {
		done <- transport.run(ctx, func() []byte { return response }, func(_ net.IP, b []byte, _ string) { observed <- string(b) }, func(error) {})
	}()
	defer func() { cancel(); transport.close(); <-done }()
	request := []byte(`{"v":1,"name":"android"}`)
	packet := ipv4.NewPacketConn(peer)
	if err = packet.SetMulticastLoopback(true); err != nil {
		t.Fatal(err)
	}
	dst := &net.UDPAddr{IP: net.ParseIP(MulticastAddress), Port: transport.conn.LocalAddr().(*net.UDPAddr).Port}
	if _, err = packet.WriteTo(request, &ipv4.ControlMessage{IfIndex: iface.Index, Src: net.IPv4(127, 0, 0, 2)}, dst); err != nil {
		t.Fatal(err)
	}
	peer.SetReadDeadline(time.Now().Add(time.Second))
	buffer := make([]byte, 512)
	n, src, err := peer.ReadFromUDP(buffer)
	if err != nil {
		t.Fatalf("no directed response: %v", err)
	}
	if string(buffer[:n]) != string(response) || !src.IP.Equal(net.ParseIP(iface.Address)) {
		t.Fatalf("wrong response: %s from %s", buffer[:n], src)
	}
	// Deliver a unicast response back. It is observed, but cannot start a
	// response ping-pong between the two devices.
	dst.IP = net.ParseIP(iface.Address)
	if _, err = peer.WriteToUDP(response, dst); err != nil {
		t.Fatal(err)
	}
	deadline := time.After(time.Second)
	for {
		select {
		case got := <-observed:
			if got == string(response) {
				goto received
			}
		case <-deadline:
			t.Fatal("unicast response was not observed")
		}
	}
received:
	peer.SetReadDeadline(time.Now().Add(150 * time.Millisecond))
	if _, _, err = peer.ReadFromUDP(buffer); err == nil {
		t.Fatal("unicast response triggered another reply")
	}
}
