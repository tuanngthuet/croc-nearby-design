package discovery

import (
	"context"
	"errors"
	"fmt"
	"net"
	"time"

	"golang.org/x/net/ipv4"
)

const MulticastAddress = "239.255.255.250"

// RunMulticast shares the CrocDrop socket/membership implementation with other
// engine-owned discovery protocols. Each protocol uses a separate UDP port.
func RunMulticast(ctx context.Context, port int, provider InterfaceProvider, payload func() []byte, observe func(net.IP, []byte, string), report func(error)) error {
	t, err := openMulticast(port, provider)
	if err != nil {
		return err
	}
	defer t.close()
	stop := context.AfterFunc(ctx, t.close)
	defer stop()
	if err = t.refresh(); err != nil {
		report(err)
	}
	if err = t.announce(payload()); err != nil {
		report(err)
	}
	return t.run(ctx, payload, observe, report)
}

// NetworkInterface contains only the metadata needed to join a multicast group.
// Android obtains it using platform APIs; other hosts use the default provider.
type NetworkInterface struct {
	Index   int    `json:"index"`
	Name    string `json:"name"`
	Address string `json:"address"`
}
type InterfaceProvider func() ([]NetworkInterface, error)

func systemInterfaces() ([]NetworkInterface, error) {
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	var result []NetworkInterface
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagRunning == 0 || iface.Flags&net.FlagMulticast == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addresses, err := iface.Addrs()
		if err != nil {
			return nil, err
		}
		for _, address := range addresses {
			ip, _, err := net.ParseCIDR(address.String())
			if err == nil && ip.To4() != nil {
				result = append(result, NetworkInterface{iface.Index, iface.Name, ip.String()})
				break
			}
		}
	}
	return result, nil
}

type multicastTransport struct {
	conn     *net.UDPConn
	packet   *ipv4.PacketConn
	group    *net.UDPAddr
	provider InterfaceProvider
	joined   map[int]NetworkInterface
}

func openMulticast(port int, provider InterfaceProvider) (*multicastTransport, error) {
	if port < 1 || port > 65535 {
		return nil, fmt.Errorf("invalid discovery port %d", port)
	}
	// One socket per app instance. Presence uses its own port, separate from
	// native Croc relay discovery, so it cannot steal a transfer's announcements.
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{Port: port})
	if err != nil {
		return nil, err
	}
	packet := ipv4.NewPacketConn(conn)
	for _, configure := range []func() error{
		func() error { return packet.SetMulticastTTL(1) },
		func() error { return packet.SetMulticastLoopback(true) },
		func() error { return packet.SetControlMessage(ipv4.FlagInterface|ipv4.FlagDst, true) },
	} {
		if err := configure(); err != nil {
			conn.Close()
			return nil, err
		}
	}
	if provider == nil {
		provider = systemInterfaces
	}
	return &multicastTransport{conn: conn, packet: packet, group: &net.UDPAddr{IP: net.ParseIP(MulticastAddress), Port: port}, provider: provider, joined: make(map[int]NetworkInterface)}, nil
}
func (t *multicastTransport) close() { _ = t.conn.Close() }

func (t *multicastTransport) refresh() error {
	interfaces, err := t.provider()
	if err != nil {
		return fmt.Errorf("multicast interfaces: %w", err)
	}
	wanted := make(map[int]NetworkInterface)
	for _, iface := range interfaces {
		ip := net.ParseIP(iface.Address)
		if iface.Index <= 0 || ip == nil || ip.To4() == nil || ip.IsUnspecified() || ip.IsMulticast() {
			return fmt.Errorf("invalid multicast interface: %+v", iface)
		}
		wanted[iface.Index] = iface
	}
	var failures []error
	for index, iface := range t.joined {
		next, ok := wanted[index]
		if ok && next == iface {
			continue
		}
		if err := t.packet.LeaveGroup(&net.Interface{Index: index, Name: iface.Name}, t.group); err != nil {
			failures = append(failures, fmt.Errorf("leave multicast %s: %w", iface.Name, err))
		}
		delete(t.joined, index)
	}
	for index, iface := range wanted {
		if _, ok := t.joined[index]; ok {
			continue
		}
		// Supplying the index avoids net.InterfaceByName/Addrs and restricted
		// Netlink calls on Android. The platform never opens a second UDP socket.
		if err := t.packet.JoinGroup(&net.Interface{Index: index, Name: iface.Name}, t.group); err != nil {
			failures = append(failures, fmt.Errorf("join multicast %s: %w", iface.Name, err))
			continue
		}
		t.joined[index] = iface
	}
	return errors.Join(failures...)
}
func (t *multicastTransport) announce(payload []byte) error {
	if len(payload) == 0 || len(payload) > MaxAnnouncementBytes {
		return errors.New("invalid multicast announcement size")
	}
	var failures []error
	for index, iface := range t.joined {
		_, err := t.packet.WriteTo(payload, &ipv4.ControlMessage{IfIndex: index, Src: net.ParseIP(iface.Address)}, t.group)
		if err != nil {
			failures = append(failures, fmt.Errorf("multicast send %s: %w", iface.Name, err))
		}
	}
	return errors.Join(failures...)
}
func (t *multicastTransport) run(ctx context.Context, payload func() []byte, observe func(net.IP, []byte, string), report func(error)) error {
	next := time.Now().Add(AnnounceBaseInterval)
	buffer := make([]byte, MaxAnnouncementBytes+1)
	for ctx.Err() == nil {
		if !time.Now().Before(next) {
			refreshErr := t.refresh()
			sendErr := t.announce(payload())
			report(errors.Join(refreshErr, sendErr))
			next = time.Now().Add(AnnounceBaseInterval)
		}
		if err := t.conn.SetReadDeadline(next); err != nil {
			return err
		}
		n, control, src, err := t.packet.ReadFrom(buffer)
		if err != nil {
			if e, ok := err.(net.Error); ok && e.Timeout() {
				continue
			}
			return err
		}
		if n > MaxAnnouncementBytes || control == nil || !control.Dst.Equal(t.group.IP) {
			continue
		}
		iface, ok := t.joined[control.IfIndex]
		if !ok {
			continue
		}
		address, ok := src.(*net.UDPAddr)
		if ok {
			observe(address.IP, buffer[:n], iface.Name)
		}
	}
	return nil
}
