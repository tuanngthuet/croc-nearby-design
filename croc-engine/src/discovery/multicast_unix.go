//go:build !windows

package discovery

import (
	"net"
	"time"

	"golang.org/x/net/ipv4"
)

type platformMulticastState struct{}

func initPlatformMulticast(conn *net.UDPConn, packet *ipv4.PacketConn) (platformMulticastState, error) {
	return platformMulticastState{}, packet.SetControlMessage(ipv4.FlagInterface|ipv4.FlagDst, true)
}

func (t *multicastTransport) closePlatform() {}

func (t *multicastTransport) sendOnInterface(index int, iface NetworkInterface, payload []byte) error {
	_, err := t.packet.WriteTo(payload, &ipv4.ControlMessage{IfIndex: index, Src: net.ParseIP(iface.Address)}, t.group)
	return err
}

func (t *multicastTransport) readPacket(deadline time.Time, buffer []byte) (n int, dst net.IP, ifIndex int, src net.IP, timeout bool, err error) {
	if err = t.conn.SetReadDeadline(deadline); err != nil {
		return 0, nil, 0, nil, false, err
	}
	n, control, addr, err := t.packet.ReadFrom(buffer)
	if err != nil {
		if e, ok := err.(net.Error); ok && e.Timeout() {
			return 0, nil, 0, nil, true, nil
		}
		return 0, nil, 0, nil, false, err
	}
	if control != nil {
		dst = control.Dst
		ifIndex = control.IfIndex
	}
	if udpAddr, ok := addr.(*net.UDPAddr); ok {
		src = udpAddr.IP
	}
	return n, dst, ifIndex, src, false, nil
}
