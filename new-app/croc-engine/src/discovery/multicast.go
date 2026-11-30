package discovery

import (
	"context"
	"encoding/json"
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
	platform platformMulticastState
	replies  map[string]time.Time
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
	} {
		if err := configure(); err != nil {
			conn.Close()
			return nil, err
		}
	}
	platformState, err := initPlatformMulticast(conn, packet)
	if err != nil {
		conn.Close()
		return nil, err
	}
	if provider == nil {
		provider = systemInterfaces
	}
	return &multicastTransport{conn: conn, packet: packet, group: &net.UDPAddr{IP: net.ParseIP(MulticastAddress), Port: port}, provider: provider, joined: make(map[int]NetworkInterface), platform: platformState, replies: make(map[string]time.Time)}, nil
}
func (t *multicastTransport) close() {
	t.closePlatform()
	_ = t.conn.Close()
}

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
		if err := t.sendOnInterface(index, iface, payload); err != nil {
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
		n, dst, ifIndex, srcIP, timedOut, err := t.readPacket(next, buffer)
		if err != nil {
			return err
		}
		if timedOut {
			continue
		}
		if n == 0 || n > MaxAnnouncementBytes || dst == nil {
			continue
		}
		iface, ok := t.joined[ifIndex]
		if !ok {
			continue
		}
		// Some Wi-Fi networks deliver multicast in only one direction. A
		// directed response lets the announcing peer discover us anyway.
		multicast := dst.Equal(t.group.IP)
		if !multicast && !dst.Equal(net.ParseIP(iface.Address)) {
			continue
		}
		if srcIP != nil {
			observe(srcIP, buffer[:n], iface.Name)
			if multicast && json.Valid(buffer[:n]) && t.allowReply(srcIP, time.Now()) {
				response := payload()
				if len(response) > 0 && len(response) <= MaxAnnouncementBytes {
					_, err := t.conn.WriteToUDP(response, &net.UDPAddr{IP: srcIP, Port: t.group.Port})
					if err != nil {
						report(fmt.Errorf("discovery reply: %w", err))
					}
				}
			}
		}
	}
	return nil
}

// Only multicast requests trigger replies; unicast responses never do. Keep
// both the per-source rate and memory bounded, including for spoofed sources.
func (t *multicastTransport) allowReply(src net.IP, now time.Time) bool {
	if src.IsUnspecified() || src.IsMulticast() || src.Equal(net.IPv4bcast) {
		return false
	}
	for _, iface := range t.joined {
		if src.Equal(net.ParseIP(iface.Address)) {
			return false
		}
	}
	key := src.String()
	if last, ok := t.replies[key]; ok && now.Sub(last) < AnnounceBaseInterval {
		return false
	}
	for ip, last := range t.replies {
		if now.Sub(last) >= AnnounceBaseInterval {
			delete(t.replies, ip)
		}
	}
	if len(t.replies) >= maxRateSources {
		return false
	}
	t.replies[key] = now
	return true
}
