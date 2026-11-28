//go:build windows

package discovery

import (
	"net"
	"testing"
	"time"

	"golang.org/x/net/ipv4"
)

func TestWindowsMulticastReadPacketDirect(t *testing.T) {
	ifaces, err := systemInterfaces()
	if err != nil {
		t.Fatalf("systemInterfaces: %v", err)
	}
	if len(ifaces) == 0 {
		t.Skip("no active non-loopback IPv4 multicast interface")
	}
	iface := ifaces[0]
	port := unusedPort(t)
	tr, err := openMulticast(port, func() ([]NetworkInterface, error) {
		return []NetworkInterface{iface}, nil
	})
	if err != nil {
		t.Fatalf("openMulticast: %v", err)
	}
	defer tr.close()
	if err := tr.refresh(); err != nil {
		t.Fatalf("refresh: %v", err)
	}

	sender, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.ParseIP(iface.Address)})
	if err != nil {
		t.Fatalf("sender ListenUDP: %v", err)
	}
	defer sender.Close()
	pkt := ipv4.NewPacketConn(sender)
	if err := pkt.SetMulticastLoopback(true); err != nil {
		t.Fatalf("SetMulticastLoopback: %v", err)
	}
	if err := pkt.SetMulticastInterface(&net.Interface{Index: iface.Index, Name: iface.Name}); err != nil {
		t.Fatalf("SetMulticastInterface: %v", err)
	}
	if _, err := pkt.WriteTo([]byte("hello-multicast"), nil, &net.UDPAddr{IP: net.ParseIP(MulticastAddress), Port: port}); err != nil {
		t.Fatalf("WriteTo multicast: %v", err)
	}

	buf := make([]byte, 512)
	n, dst, ifIndex, src, timedOut, err := tr.readPacket(time.Now().Add(2*time.Second), buf)
	t.Logf("iface=%+v n=%d dst=%v ifIndex=%d src=%v timedOut=%v err=%v data=%q", iface, n, dst, ifIndex, src, timedOut, err, string(buf[:n]))
	if err != nil || timedOut {
		t.Fatalf("readPacket failed: timedOut=%v err=%v", timedOut, err)
	}
	if !dst.Equal(net.ParseIP(MulticastAddress)) {
		t.Fatalf("unexpected dst=%v want %s", dst, MulticastAddress)
	}
	if ifIndex != iface.Index {
		t.Fatalf("unexpected ifIndex=%d want %d", ifIndex, iface.Index)
	}
	if string(buf[:n]) != "hello-multicast" {
		t.Fatalf("unexpected payload %q", string(buf[:n]))
	}
}
