package discovery

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net"
	"strings"
	"sync"
	"time"
)

const (
	DefaultUDPPort       = 43127
	MaxAnnouncementBytes = 512
	AnnounceBaseInterval = 2 * time.Second
	PeerExpiryTimeout    = 10 * time.Second
	// BLE duty cycles and controller duplicate suppression can exceed a LAN interval.
	BLEPeerExpiryTimeout = 30 * time.Second
	DiscoveryProtocolVer = 1
)

// CapabilityBits represents advertised capabilities in discovery packets.
type CapabilityBits uint32

const maxPeers = 256
const maxRateSources = 1024

const (
	CapFileSend     CapabilityBits = 1 << 0
	CapFileReceive  CapabilityBits = 1 << 1
	CapCrocRelay    CapabilityBits = 1 << 2
	CapBLEBootstrap CapabilityBits = 1 << 3
	// Bit 4 was retired with the RFCOMM transport; never reuse it.
	CapWiFiDirect     CapabilityBits = 1 << 6
	CapScreenStreamV2 CapabilityBits = 1 << 5
)

// Announcement is the device-list metadata carried by Croc LAN multicast (<= 512 bytes).
// It intentionally never contains share codes, session keys, or file names.
type Announcement struct {
	DeviceID        string         `json:"device_id,omitempty"`
	ProtocolVersion int            `json:"v"`
	DiscoveryToken  string         `json:"token"`
	ControlPort     int            `json:"port"`
	Capabilities    CapabilityBits `json:"caps"`
	DisplayName     string         `json:"name,omitempty"`
}

// PeerCandidate represents a discovered nearby device merged across UDP and BLE.
type PeerCandidate struct {
	DeviceID       string         `json:"device_id,omitempty"`
	DiscoveryToken string         `json:"discovery_token"`
	DisplayName    string         `json:"display_name"`
	LANAddr        string         `json:"lan_addr,omitempty"`
	InterfaceName  string         `json:"interface_name,omitempty"`
	BLEAddress     string         `json:"ble_address,omitempty"`
	Capabilities   CapabilityBits `json:"capabilities"`
	Sources        []string       `json:"sources"` // e.g. ["udp", "ble"]
	LastSeen       time.Time      `json:"last_seen"`
	udpSeen        time.Time
	bleSeen        time.Time
	udpCaps        CapabilityBits
	bleCaps        CapabilityBits
}

// Service merges Croc UDP multicast discovery with BLE candidates.
type Service struct {
	mu             sync.Mutex
	discoveryToken string
	deviceID       string
	displayName    string
	controlPort    int
	udpPort        int
	caps           CapabilityBits
	peers          map[string]*PeerCandidate // keyed by DiscoveryToken
	rateLimit      map[string]time.Time      // source IP -> last packet time

	lifecycleMu  sync.Mutex
	cancel       context.CancelFunc
	wg           sync.WaitGroup
	interfaces   InterfaceProvider
	networkError error
}

// NewService creates a discovery service with a fresh random discovery_token.
func NewService(displayName string, controlPort int, caps CapabilityBits) *Service {
	if controlPort <= 0 {
		controlPort = DefaultUDPPort + 1
	}
	return &Service{
		discoveryToken: randomToken(8),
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

func (s *Service) SetControlPort(port int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.controlPort = port
}

// SetInterfaceProvider supplies platform network metadata without giving the
// platform ownership of the discovery socket or protocol. Call before Start.
func (s *Service) SetInterfaceProvider(provider InterfaceProvider) {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	s.interfaces = provider
}

// NetworkError reports a failed membership refresh/send, rather than silently
// presenting multicast as ready. An empty network list is allowed for BLE-only use.
func (s *Service) NetworkError() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.networkError != nil {
		return s.networkError.Error()
	}
	return ""
}

func (s *Service) Start() error {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	if s.cancel != nil {
		return nil
	}
	transport, err := openMulticast(s.udpPort, s.interfaces)
	if err != nil {
		return err
	}
	if err = transport.refresh(); err != nil {
		transport.close()
		return err
	}
	if err = transport.announce(s.announcement()); err != nil {
		transport.close()
		return err
	}
	s.recordNetworkError(nil)
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	s.wg.Add(3)
	go func() { defer s.wg.Done(); <-ctx.Done(); transport.close() }()
	go func() {
		defer s.wg.Done()
		defer cancel()
		err := transport.run(ctx, s.announcement, s.handleObservation, s.recordNetworkError)
		if ctx.Err() == nil {
			s.recordNetworkError(err)
		}
	}()
	go s.expiryLoop(ctx)
	return nil
}

func (s *Service) recordNetworkError(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.networkError = err
}

func (s *Service) handleObservation(ip net.IP, raw []byte, iface string) {
	s.handlePacket(ip, raw, iface)
}

// Stop halts discovery announcements and closes the UDP socket.
func (s *Service) Stop() {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	if s.cancel != nil {
		s.cancel()
		s.wg.Wait()
		s.cancel = nil
	}
}

// UpsertBLECandidate merges a BLE discovery observation by DiscoveryToken.
func (s *Service) UpsertBLECandidate(token, displayName, bleAddr string, caps CapabilityBits) {
	if token == "" || len(token) > 128 || bleAddr == "" || len(bleAddr) > 512 || token == s.DiscoveryToken() {
		return
	}
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()

	for oldToken, old := range s.peers {
		if oldToken == token || old.BLEAddress != bleAddr {
			continue
		}
		old.BLEAddress = ""
		old.bleSeen = time.Time{}
		old.bleCaps = 0
		old.LastSeen = old.udpSeen
		if now.Sub(old.LastSeen) > PeerExpiryTimeout {
			delete(s.peers, oldToken)
		}
	}
	p, ok := s.peers[token]
	if !ok {
		if len(s.peers) >= maxPeers {
			return
		}
		p = &PeerCandidate{
			DiscoveryToken: token,
			DisplayName:    truncateUTF8(displayName, 48),
			BLEAddress:     bleAddr,
			bleCaps:        caps,
			LastSeen:       now,
			bleSeen:        now,
		}
		s.peers[token] = p
		return
	}
	if displayName != "" {
		p.DisplayName = truncateUTF8(displayName, 48)
	}
	p.BLEAddress = bleAddr
	p.bleCaps = caps
	p.LastSeen = now
	p.bleSeen = now
}

// Peers returns active, non-expired peer candidates.
func (s *Service) Peers() []PeerCandidate {
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()

	out := make([]PeerCandidate, 0, len(s.peers))
	for token, p := range s.peers {
		if now.Sub(p.udpSeen) > PeerExpiryTimeout && now.Sub(p.bleSeen) > BLEPeerExpiryTimeout {
			delete(s.peers, token)
			continue
		}
		candidate := *p
		candidate.Sources = nil
		if now.Sub(p.udpSeen) <= PeerExpiryTimeout {
			candidate.Sources = append(candidate.Sources, "udp")
			candidate.Capabilities |= p.udpCaps
		} else {
			candidate.LANAddr = ""
			candidate.InterfaceName = ""
		}
		if now.Sub(p.bleSeen) <= BLEPeerExpiryTimeout {
			candidate.Sources = append(candidate.Sources, "ble")
			candidate.Capabilities |= p.bleCaps
		} else {
			candidate.BLEAddress = ""
		}
		out = append(out, candidate)
	}
	return out
}

func (s *Service) announcement() []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	payload, _ := json.Marshal(Announcement{ProtocolVersion: DiscoveryProtocolVer,
		DeviceID: s.deviceID, DiscoveryToken: s.discoveryToken, ControlPort: s.controlPort, Capabilities: s.caps, DisplayName: s.displayName})
	if len(payload) > MaxAnnouncementBytes {
		return nil
	}
	return payload
}

func (s *Service) handlePacket(srcIP net.IP, raw []byte, interfaces ...string) {
	if srcIP == nil || len(raw) > 512 {
		return
	}
	now := time.Now()
	ipStr := srcIP.String()

	s.mu.Lock()
	defer s.mu.Unlock()

	var ann Announcement
	if err := json.Unmarshal(raw, &ann); err != nil {
		return
	}
	if ann.ProtocolVersion != DiscoveryProtocolVer ||
		ann.DiscoveryToken == "" || len(ann.DiscoveryToken) > 128 ||
		ann.DiscoveryToken == s.discoveryToken ||
		ann.ControlPort <= 0 || ann.ControlPort > 65535 ||
		(ann.DeviceID != "" && (!validDeviceID(ann.DeviceID) || ann.DiscoveryToken != deviceToken(ann.DeviceID))) {
		return
	}

	// Rate limit per source IP (at most 1 packet per 300ms).
	if last, ok := s.rateLimit[ipStr]; ok && now.Sub(last) < 300*time.Millisecond {
		return
	}
	if _, exists := s.rateLimit[ipStr]; !exists && len(s.rateLimit) >= maxRateSources {
		return
	}
	s.rateLimit[ipStr] = now

	iface := ""
	if len(interfaces) > 0 {
		iface = interfaces[0]
	}

	// Never trust an IP advertised inside the packet body; bind to the actual source IP.
	lanEndpoint := net.JoinHostPort(ipStr, itoa(ann.ControlPort))
	p, exists := s.peers[ann.DiscoveryToken]
	if !exists {
		if len(s.peers) >= maxPeers {
			return
		}
		p = &PeerCandidate{
			DeviceID:       ann.DeviceID,
			DiscoveryToken: ann.DiscoveryToken,
			DisplayName:    truncateUTF8(ann.DisplayName, 48),
			LANAddr:        lanEndpoint,
			InterfaceName:  iface,
			udpCaps:        ann.Capabilities,
			LastSeen:       now,
			udpSeen:        now,
		}
		s.peers[ann.DiscoveryToken] = p
		return
	}

	if ann.DeviceID != "" {
		p.DeviceID = ann.DeviceID
	}
	p.DisplayName = truncateUTF8(ann.DisplayName, 48)
	p.LANAddr = lanEndpoint
	p.InterfaceName = iface
	p.udpCaps = ann.Capabilities
	p.LastSeen = now
	p.udpSeen = now
}

func (s *Service) expiryLoop(ctx context.Context) {
	defer s.wg.Done()
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			s.mu.Lock()
			for token, p := range s.peers {
				if now.Sub(p.udpSeen) > PeerExpiryTimeout && now.Sub(p.bleSeen) > BLEPeerExpiryTimeout {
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

func randomToken(numBytes int) string {
	b := make([]byte, numBytes)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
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
