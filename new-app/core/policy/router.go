package policy

import (
	"context"
	"errors"
	"net"
	"strings"
	"time"

	"github.com/croc-nearby/core/platformio"
	"github.com/croc-nearby/core/session"
)

const (
	RouteLANDirect        = "lan_direct"
	RouteCrocRelay        = "croc_relay"
	RouteBluetoothClassic = "bluetooth_classic"

	DefaultLANTimeout     = 3 * time.Second
	DefaultRelayTimeout   = 15 * time.Second
	DefaultClassicTimeout = 60 * time.Second
)

// RouteCandidate holds the authenticated endpoints known for a target peer.
type RouteCandidate struct {
	PeerID      string
	LANDataAddr string
	ClassicAddr string
	OfflineOnly bool
}

// PlannedRoutes returns the ordered route sequence per Section 7.1:
// - Default Nearby: LAN direct -> croc relay -> Bluetooth Classic
// - Offline-only Nearby: LAN direct -> Bluetooth Classic
func PlannedRoutes(c RouteCandidate) []string {
	routes := []string{RouteLANDirect}
	if !c.OfflineOnly {
		routes = append(routes, RouteCrocRelay)
	}
	routes = append(routes, RouteBluetoothClassic)
	return routes
}

// ShouldFallback determines whether a route setup error allows trying the next transport per Section 7.3.
// Non-fallback errors: authentication_failed, request_rejected, cancelled, checksum_mismatch, disk_full, path_invalid, source_changed.
func ShouldFallback(errCode session.ErrorCode) bool {
	switch errCode {
	case session.ErrAuthFailed,
		session.ErrRequestRejected,
		session.ErrCancelled,
		session.ErrChecksumMismatch,
		session.ErrDiskFull,
		session.ErrPathInvalid,
		session.ErrSourceChanged:
		return false
	default:
		return true
	}
}

// DialLANStream attempts a direct LAN TCP connection within the 3-second deadline.
func DialLANStream(ctx context.Context, addr string, timeout time.Duration) (net.Conn, error) {
	if strings.TrimSpace(addr) == "" {
		return nil, errors.New("route_timeout: empty LAN endpoint")
	}
	if timeout <= 0 {
		timeout = DefaultLANTimeout
	}
	d := net.Dialer{Timeout: timeout}
	return d.DialContext(ctx, "tcp", addr)
}

// DialClassicStream attempts a Bluetooth Classic RFCOMM connection within the 60-second deadline.
func DialClassicStream(btAddr string, timeout time.Duration) (net.Conn, error) {
	if strings.TrimSpace(btAddr) == "" {
		return nil, errors.New("unsupported_capability: no Bluetooth Classic address resolved")
	}
	if timeout <= 0 {
		timeout = DefaultClassicTimeout
	}
	return platformio.CurrentBluetoothAdapter().DialRFCOMM(
		btAddr,
		platformio.ServiceUUIDClassicRFCOMM,
		timeout,
	)
}
