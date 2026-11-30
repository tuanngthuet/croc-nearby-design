package nearby

import (
	"context"
	"errors"
	"log"
	"net"
	"strconv"
	"time"
)

// WiFiDirectProvider creates an OS managed P2P group or joins the selected
// peer's group. Native code owns the radio; Croc owns routing and files.
type WiFiDirectProvider interface {
	CanHost() bool
	Host(context.Context) (WiFiDirectNetwork, error)
	Join(context.Context, string) (WiFiDirectNetwork, error)
}

type WiFiDirectNetwork interface {
	DeviceAddress() string
	LocalIP() net.IP
	Close() error
}

// Version 10 requires Android peers to use configured, nonempty group
// credentials, eliminating the dependency on OS device names. It also supports authenticated SSID/passphrase offers, allowing a Linux
// station to join an Android autonomous group without P2P peer discovery.
const wifiDirectSetupVersion = 10

var ErrWiFiDirectUnavailable = errors.New("Wi-Fi Direct is unavailable")
var ErrWiFiDirectNegotiation = errors.New("Wi-Fi Direct negotiation failed")

type directCapability struct {
	Available, Host, PreferHost bool
	Hint                        string
}
type directEndpoint struct {
	Device string `json:"device,omitempty"`
	IP     string `json:"ip,omitempty"`
	Port   int    `json:"port,omitempty"`
}

func directIP(value string) net.IP {
	ip := net.ParseIP(value)
	if ip == nil || ip.To4() == nil || !(ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast()) {
		return nil
	}
	return ip.To4()
}

// OpenWiFiDirect exchanges group information after app consent. Native Croc
// uses plain setup and encrypts payloads itself. Streaming/legacy sessions
// retain TLS pinning. Both modes bind the P2P socket to this control session.
func (s *Session) OpenWiFiDirect(ctx context.Context, identity Identity, provider WiFiDirectProvider, client bool) (*Session, error) {
	for attempt := 0; ; attempt++ {
		data, err := s.openWiFiDirectAttempt(ctx, identity, provider, client)
		if attempt >= 1 || !errors.Is(err, ErrWiFiDirectUnavailable) || ctx.Err() != nil {
			return data, err
		}
		// Both sides have exchanged the unavailable result before returning.
		// Close owned OS resources before retrying a stale persistent invitation.
		// Authentication failures and broken control streams are never retried.
		timer := time.NewTimer(2 * time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
}

func (s *Session) openWiFiDirectAttempt(ctx context.Context, identity Identity, provider WiFiDirectProvider, client bool) (_ *Session, resultErr error) {
	stage := "capability"
	defer func() {
		if resultErr != nil {
			log.Printf("Nearby Wi-Fi Direct %s failed: %v", stage, resultErr)
		}
	}()
	if !s.WiFiDirect {
		return nil, ErrWiFiDirectUnavailable
	}
	setup, cancel := context.WithTimeout(ctx, 120*time.Second)
	defer cancel()
	if err := s.deadline(125 * time.Second); err != nil {
		return nil, err
	}
	local := directCapability{Available: provider != nil}
	if provider != nil {
		local.Host = provider.CanHost()
		if preference, ok := provider.(interface{ PreferHost() bool }); ok {
			local.PreferHost = local.Host && preference.PreferHost()
		}
		if hint, ok := provider.(interface {
			WiFiDirectHint(context.Context) (string, error)
		}); ok {
			value, err := hint.WiFiDirectHint(setup)
			if err != nil || len(value) > 512 {
				local.Available = false
			} else {
				local.Hint = value
			}
		}
	}
	var remote directCapability
	if err := s.exchange(client, "wifi_direct_capability", local, &remote); err != nil {
		return nil, err
	}
	if !local.Available || !remote.Available || (!local.Host && !remote.Host) {
		return nil, ErrWiFiDirectUnavailable
	}
	// Prefer the provider that needs to control its radio channel. Equal
	// preferences retain the receiver tie-break, including Linux↔Linux.
	owner := local.Host && (!remote.Host || local.PreferHost && !remote.PreferHost || local.PreferHost == remote.PreferHost && !client)
	var network WiFiDirectNetwork
	var platformErr error
	var peer directEndpoint
	if len(remote.Hint) > 512 {
		return nil, ErrAuthentication
	}
	stage = "group offer"
	if owner {
		if prepared, ok := provider.(interface {
			HostForPeer(context.Context, string) (WiFiDirectNetwork, error)
		}); ok {
			network, platformErr = prepared.HostForPeer(setup, remote.Hint)
		} else {
			network, platformErr = provider.Host(setup)
		}
		offer := directEndpoint{}
		if platformErr == nil && network != nil {
			offer.Device = network.DeviceAddress()
		}
		if err := s.Send("wifi_direct_group", routeRequest, offer); err != nil {
			if network != nil {
				network.Close()
			}
			return nil, err
		}
	} else {
		if err := s.Read("wifi_direct_group", routeRequest, &peer); err != nil {
			return nil, err
		}
		if peer.Device != "" && len(peer.Device) <= 512 {
			network, platformErr = provider.Join(setup, peer.Device)
		}
	}
	keep := false
	defer func() {
		if !keep && network != nil {
			network.Close()
		}
	}()
	stage = "preparation"
	prepared := platformErr == nil && network != nil
	if prepared {
		if pending, ok := network.(interface{ Prepare(context.Context) error }); ok {
			// Both providers must leave time to exchange preparation failure
			// before the overall setup/socket deadline expires.
			preparation, finishPreparation := context.WithTimeout(setup, 50*time.Second)
			platformErr = pending.Prepare(preparation)
			finishPreparation()
			prepared = platformErr == nil
		}
	}
	var remotePrepared bool
	if err := s.exchange(client, "wifi_direct_prepared", prepared, &remotePrepared); err != nil {
		return nil, err
	}
	if !prepared || !remotePrepared {
		return nil, errors.Join(ErrWiFiDirectUnavailable, ErrWiFiDirectNegotiation, platformErr)
	}
	// Both native providers issue their OS request in Activate before waiting
	// for this acknowledgement. Waiting until Ready to issue Linux Connect
	// spends its negotiation window transporting an extra BLE round trip.
	// Group formation and IPv4 are awaited only after both requests started.
	stage = "activation"
	activated := true
	if pending, ok := network.(interface{ Activate(context.Context) error }); ok {
		platformErr = pending.Activate(setup)
		activated = platformErr == nil
	}
	var remoteActivated bool
	if err := s.exchange(client, "wifi_direct_activated", activated, &remoteActivated); err != nil {
		return nil, err
	}
	if !activated || !remoteActivated {
		return nil, errors.Join(ErrWiFiDirectUnavailable, ErrWiFiDirectNegotiation, platformErr)
	}
	stage = "IP readiness"
	if platformErr == nil && network != nil {
		if pending, ok := network.(interface{ Ready(context.Context) error }); ok {
			platformErr = pending.Ready(setup)
		}
	}
	stage = "address exchange"
	localAddress := directEndpoint{}
	if platformErr == nil && network != nil && directIP(network.LocalIP().String()) != nil {
		localAddress.IP = network.LocalIP().String()
	}
	if err := s.exchange(client, "wifi_direct_address", localAddress, &peer); err != nil {
		return nil, err
	}
	if localAddress.IP == "" || directIP(peer.IP) == nil {
		return nil, errors.Join(ErrWiFiDirectUnavailable, ErrWiFiDirectNegotiation, platformErr)
	}
	stage = "TCP handover"
	var listener net.Listener
	endpoint := directEndpoint{}
	if !client {
		listener, platformErr = (&net.ListenConfig{}).Listen(setup, "tcp4", net.JoinHostPort(network.LocalIP().String(), "0"))
		if listener != nil {
			defer listener.Close()
			endpoint.Port = listener.Addr().(*net.TCPAddr).Port
		}
		if err := s.Send("wifi_direct_data", routeRequest, endpoint); err != nil {
			return nil, err
		}
	} else if err := s.Read("wifi_direct_data", routeRequest, &endpoint); err != nil {
		return nil, err
	}
	var raw net.Conn
	if client && endpoint.Port > 0 && endpoint.Port <= 65535 {
		dialer := net.Dialer{LocalAddr: &net.TCPAddr{IP: network.LocalIP()}}
		raw, platformErr = dialer.DialContext(setup, "tcp4", net.JoinHostPort(peer.IP, strconv.Itoa(endpoint.Port)))
	} else if listener != nil {
		stop := context.AfterFunc(setup, func() { listener.Close() })
		defer stop()
		raw, platformErr = listener.Accept()
	}
	var data *Session
	if raw != nil {
		data, platformErr = s.bindData(ctx, setup, raw, identity, client, "wifi_direct")
	}
	state := "unavailable"
	if data != nil {
		state = "ready"
	} else if errors.Is(platformErr, ErrAuthentication) {
		state = "invalid"
	}
	var other string
	if err := s.exchange(client, "wifi_direct_result", state, &other); err != nil {
		if data != nil {
			data.Close()
		}
		return nil, err
	}
	if state != "ready" || other != "ready" {
		if data != nil {
			data.Close()
		}
		if state == "invalid" || other == "invalid" || (other != "ready" && other != "unavailable") {
			return nil, ErrAuthentication
		}
		return nil, errors.Join(ErrWiFiDirectUnavailable, ErrWiFiDirectNegotiation, platformErr)
	}
	data.cleanup = func() { network.Close() }
	keep = true
	return data, nil
}

// ConfirmWiFiDirectPayload runs on the original control channel, which stays
// alive while P2P is closed. The receiver must not remove the P2P interface
// until the sender has actually read transfer_complete from the data socket.
func (s *Session) ConfirmWiFiDirectPayload(client bool) error {
	if err := s.deadline(30 * time.Second); err != nil {
		return err
	}
	var remoteDone bool
	if err := s.exchange(client, "wifi_direct_payload_done", true, &remoteDone); err != nil {
		return err
	}
	if !remoteDone {
		return errors.New("Wi-Fi Direct peer did not finish payload")
	}
	return nil
}
