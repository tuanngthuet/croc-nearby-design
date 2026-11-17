package discovery

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math/big"
	"net"
	"strings"
	"sync"
	"time"
)

const (
	DefaultUDPPort        = 43127
	MaxAnnouncementBytes  = 512
	AnnounceBaseInterval  = 2 * time.Second
	PeerExpiryTimeout     = 10 * time.Second
	DiscoveryProtocolVer  = 1
)

// CapabilityBits represents advertised capabilities in discovery packets.
type CapabilityBits uint32

const (
	CapFileSend       CapabilityBits = 1 << 0
	CapFileReceive    CapabilityBits = 1 << 1
	CapCrocRelay      CapabilityBits = 1 << 2
	CapBLEBootstrap   CapabilityBits = 1 << 3
	CapClassicRFCOMM  CapabilityBits = 1 << 4
	CapScreenStreamV2 CapabilityBits = 1 << 5
)

// Announcement is the wire payload broadcasted on UDP (<= 512 bytes).
// It intentionally never contains share codes, session keys, or file names.
type Announcement struct {
	ProtocolVersion int            `json:"v"`
	DiscoveryToken  string         `json:"token"`
	ControlPort     int            `json:"port"`
	Capabilities    CapabilityBits `json:"caps"`
	DisplayName     string         `json:"name,omitempty"`
}

// PeerCandidate represents a discovered nearby device merged across UDP and BLE.
type PeerCandidate struct {
	DiscoveryToken string         `json:"discovery_token"`
	PeerID         string         `json:"peer_id,omitempty"` // Populated only after TLS/SAS verification
	Verified       bool           `json:"verified"`
	Trusted        bool           `json:"trusted"`
	DisplayName    string         `json:"display_name"`
	LANAddr        string         `json:"lan_addr,omitempty"`
	InterfaceName  string         `json:"interface_name,omitempty"`
	BLEAddress     string         `json:"ble_address,omitempty"`
	Capabilities   CapabilityBits `json:"capabilities"`
	Sources        []string       `json:"sources"` // e.g. ["udp", "ble"]
	LastSeen       time.Time      `json:"last_seen"`
}

// Service manages UDP broadcast discovery and BLE candidate merging.
type Service struct {
	mu             sync.Mutex
	discoveryToken string
	displayName    string
	controlPort    int
	udpPort        int
	caps           CapabilityBits
	peers          map[string]*PeerCandidate // keyed by DiscoveryToken
	rateLimit      map[string]time.Time      // source IP -> last packet time

	cancel context.CancelFunc
	wg     sync.WaitGroup
}

// NewService creates a discovery service with a fresh random discovery_token.
func NewService(displayName string, controlPort int, caps CapabilityBits) *Service {
	if controlPort <= 0 {
		controlPort = DefaultUDPPort + 1
	}
	return &Service{
		discoveryToken: randomToken(16),
		displayName:    truncateUTF8(displayName, 48),
		controlPort:    controlPort,
		udpPort:        DefaultUDPPort,
		caps:           caps,
		peers:          make(map[string]*PeerCandidate),
		rateLimit:      make(map[string]time.Time),
	}
}

func (s *Service) DiscoveryToken() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.discoveryToken
}

func (s *Service) SetDisplayName(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.displayName = truncateUTF8(name, 48)
}

// Start begins UDP broadcast listening, announcing, and peer expiration.
func (s *Service) Start() error {
	s.mu.Lock()
	if s.cancel != nil {
		s.mu.Unlock()
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	udpPort := s.udpPort
	s.mu.Unlock()

	conn, err := net.ListenPacket("udp4", &net.UDPAddr{IP: net.IPv4zero, Port: udpPort}.String())
	if err != nil {
		s.mu.Lock()
		s.cancel = nil
		s.mu.Unlock()
		return err
	}

	s.wg.Add(3)
	go s.readLoop(ctx, conn)
	go s.announceLoop(ctx, conn)
	go s.expiryLoop(ctx, conn)
	return nil
}

// Stop halts discovery announcements and closes the UDP socket.
func (s *Service) Stop() {
	s.mu.Lock()
	cancel := s.cancel
	s.cancel = nil
	s.mu.Unlock()

	if cancel != nil {
		cancel()
		s.wg.Wait()
	}
}

// UpsertBLECandidate merges a BLE discovery observation by DiscoveryToken.
func (s *Service) UpsertBLECandidate(token, displayName, bleAddr string, caps CapabilityBits) {
	if token == "" || token == s.DiscoveryToken() {
		return
	}
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()

	p, ok := s.peers[token]
	if !ok {
		p = &PeerCandidate{
			DiscoveryToken: token,
			DisplayName:    truncateUTF8(displayName, 48),
			BLEAddress:     bleAddr,
			Capabilities:   caps,
			Sources:        []string{"ble"},
			LastSeen:       now,
		}
		s.peers[token] = p
		return
	}
	if displayName != "" {
		p.DisplayName = truncateUTF8(displayName, 48)
	}
	p.BLEAddress = bleAddr
	p.Capabilities |= caps
	p.LastSeen = now
	addSource(p, "ble")
}

// MarkPeerVerified binds an authenticated PeerID (public key fingerprint) to a candidate.
func (s *Service) MarkPeerVerified(token, peerID string, trusted bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p, ok := s.peers[token]; ok {
		p.PeerID = peerID
		p.Verified = true
		p.Trusted = trusted
	}
}

// Peers returns active, non-expired peer candidates.
func (s *Service) Peers() []PeerCandidate {
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()

	out := make([]PeerCandidate, 0, len(s.peers))
	for token, p := range s.peers {
		if now.Sub(p.LastSeen) > PeerExpiryTimeout {
			delete(s.peers, token)
			continue
		}
		out = append(out, *p)
	}
	return out
}

func (s *Service) announceLoop(ctx context.Context, conn net.PacketConn) {
	defer s.wg.Done()
	for {
		s.sendBroadcasts(conn)
		jitter := randomDuration(400 * time.Millisecond)
		select {
		case <-ctx.Done():
			return
		case <-time.After(AnnounceBaseInterval + jitter):
		}
	}
}

func (s *Service) sendBroadcasts(conn net.PacketConn) {
	s.mu.Lock()
	ann := Announcement{
		ProtocolVersion: DiscoveryProtocolVer,
		DiscoveryToken:  s.discoveryToken,
		ControlPort:     s.controlPort,
		Capabilities:    s.caps,
		DisplayName:     s.displayName,
	}
	udpPort := s.udpPort
	s.mu.Unlock()

	payload, err := json.Marshal(ann)
	if err != nil || len(payload) > MaxAnnouncementBytes {
		return
	}

	for _, bcastIP := range subnetBroadcastIPs() {
		_, _ = conn.WriteTo(payload, &net.UDPAddr{IP: bcastIP, Port: udpPort})
	}
}

func (s *Service) readLoop(ctx context.Context, conn net.PacketConn) {
	defer s.wg.Done()
	buf := make([]byte, MaxAnnouncementBytes+64)
	for {
		_ = conn.SetReadDeadline(time.Now().Add(1 * time.Second))
		n, addr, err := conn.ReadFrom(buf)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			var netErr net.Error
			if errors.As(err, &netErr) && netErr.Timeout() {
				continue
			}
			continue
		}
		if n <= 0 || n > MaxAnnouncementBytes {
			continue
		}
		udpAddr, ok := addr.(*net.UDPAddr)
		if !ok || udpAddr.IP == nil || udpAddr.IP.To4() == nil {
			continue
		}
		s.handlePacket(udpAddr.IP.To4(), buf[:n])
	}
}

func (s *Service) handlePacket(srcIP net.IP, raw []byte) {
	now := time.Now()
	ipStr := srcIP.String()

	s.mu.Lock()
	defer s.mu.Unlock()

	// Rate limit per source IP (at most 1 packet per 300ms).
	if last, ok := s.rateLimit[ipStr]; ok && now.Sub(last) < 300*time.Millisecond {
		return
	}
	s.rateLimit[ipStr] = now

	var ann Announcement
	if err := json.Unmarshal(raw, &ann); err != nil {
		return
	}
	if ann.ProtocolVersion != DiscoveryProtocolVer ||
		ann.DiscoveryToken == "" ||
		ann.DiscoveryToken == s.discoveryToken ||
		ann.ControlPort <= 0 || ann.ControlPort > 65535 {
		return
	}

	// Never trust an IP advertised inside the packet body; bind to the actual source IP.
	lanEndpoint := net.JoinHostPort(ipStr, itoa(ann.ControlPort))
	p, exists := s.peers[ann.DiscoveryToken]
	if !exists {
		p = &PeerCandidate{
			DiscoveryToken: ann.DiscoveryToken,
			DisplayName:    truncateUTF8(ann.DisplayName, 48),
			LANAddr:        lanEndpoint,
			Capabilities:   ann.Capabilities,
			Sources:        []string{"udp"},
			LastSeen:       now,
		}
		s.peers[ann.DiscoveryToken] = p
		return
	}

	p.DisplayName = truncateUTF8(ann.DisplayName, 48)
	p.LANAddr = lanEndpoint
	p.Capabilities |= ann.Capabilities
	p.LastSeen = now
	addSource(p, "udp")
}

func (s *Service) expiryLoop(ctx context.Context, conn net.PacketConn) {
	defer s.wg.Done()
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			_ = conn.Close()
			return
		case now := <-ticker.C:
			s.mu.Lock()
			for token, p := range s.peers {
				if now.Sub(p.LastSeen) > PeerExpiryTimeout {
					delete(s.peers, token)
				}
			}
			for ip, t := range s.rateLimit {
				if now.Sub(t) > PeerExpiryTimeout {
					delete(s.rateLimit, ip)
				}
			}
			s.mu.Unlock()
		}
	}
}

func subnetBroadcastIPs() []net.IP {
	ifaces, err := net.Interfaces()
	if err != nil {
		return []net.IP{net.IPv4bcast}
	}
	var out []net.IP
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		lowerName := strings.ToLower(iface.Name)
		if strings.Contains(lowerName, "tun") ||
			strings.Contains(lowerName, "tap") ||
			strings.Contains(lowerName, "wg") ||
			strings.Contains(lowerName, "tailscale") ||
			strings.Contains(lowerName, "docker") ||
			strings.Contains(lowerName, "veth") {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ipNet, ok := a.(*net.IPNet)
			if !ok || ipNet.IP == nil {
				continue
			}
			ip4 := ipNet.IP.To4()
			if ip4 == nil || len(ipNet.Mask) != 4 {
				continue
			}
			bcast := make(net.IP, 4)
			for i := 0; i < 4; i++ {
				bcast[i] = ip4[i] | ^ipNet.Mask[i]
			}
			out = append(out, bcast)
		}
	}
	if len(out) == 0 {
		out = append(out, net.IPv4bcast)
	}
	return out
}

func addSource(p *PeerCandidate, src string) {
	for _, existing := range p.Sources {
		if existing == src {
			return
		}
	}
	p.Sources = append(p.Sources, src)
}

func randomToken(numBytes int) string {
	b := make([]byte, numBytes)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func randomDuration(max time.Duration) time.Duration {
	if max <= 0 {
		return 0
	}
	n, err := rand.Int(rand.Reader, big.NewInt(int64(max)))
	if err != nil {
		return 0
	}
	return time.Duration(n.Int64())
}

func truncateUTF8(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	return strings.ToValidUTF8(s[:maxBytes], "")
}

func itoa(v int) string {
	if v == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	return string(buf[i:])
}
