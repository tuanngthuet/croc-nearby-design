package engine

import (
	"context"
	"errors"
	"log"
	"net"
	"sync"
	"time"

	"github.com/schollz/croc/v11/internal/enginesession"
	"github.com/schollz/croc/v11/internal/nearby"
)

type NearbyConnection struct {
	ID          string `json:"id"`
	Token       string `json:"peer_token"`
	Name        string `json:"name"`
	Fingerprint string `json:"fingerprint"`
	Route       string `json:"route"`
	RemoteBusy  bool   `json:"remote_busy"`
}

type nearbyConnection struct {
	info     NearbyConnection
	session  *nearby.Session
	cancel   context.CancelFunc
	local    net.IP
	remote   *net.TCPAddr
	mediaKey []byte
	ctx      context.Context
	once     sync.Once
}

type NearbyConnectRequest struct {
	PeerToken        string
	Address          string
	DialControl      func(context.Context) (net.Conn, error)
	PreferWiFiDirect bool
}

func (e *Engine) NearbyConnection() *NearbyConnection {
	e.nearby.mu.Lock()
	defer e.nearby.mu.Unlock()
	if e.nearby.connection == nil {
		return nil
	}
	info := e.nearby.connection.info
	return &info
}

// PlatformActive keeps the radio/Android foreground service alive for a device
// connection, while leaving the transfer manager free for either direction.
func (e *Engine) PlatformActive() bool {
	return e.TransferActive() || e.NearbyConnection() != nil
}

func (e *Engine) connectedPeer(fingerprint string) bool {
	info := e.NearbyConnection()
	return info != nil && info.Fingerprint == fingerprint
}

func (e *Engine) connectedDataRoute(s *nearby.Session) string {
	_, remote := s.SocketIPs()
	e.nearby.mu.Lock()
	defer e.nearby.mu.Unlock()
	c := e.nearby.connection
	if c != nil && c.info.Fingerprint == s.Peer.Fingerprint && c.info.Route == wifiDirectRoute && remote.Equal(c.remote.IP) {
		return wifiDirectRoute
	}
	return lanRoute
}

func (e *Engine) DialNearbyConnection(ctx context.Context, token string) (net.Conn, error) {
	e.nearby.mu.Lock()
	c := e.nearby.connection
	if c == nil || token != c.info.Token {
		e.nearby.mu.Unlock()
		return nil, net.ErrClosed
	}
	local := append(net.IP(nil), c.local...)
	address := c.remote.String()
	e.nearby.mu.Unlock()
	return (&net.Dialer{Timeout: 5 * time.Second, LocalAddr: &net.TCPAddr{IP: local}}).DialContext(ctx, "tcp4", address)
}

func (e *Engine) DisconnectNearbyConnection() {
	e.nearby.mu.Lock()
	c := e.nearby.connection
	e.nearby.mu.Unlock()
	if c != nil {
		e.closeNearbyConnection(c)
	}
}

func (e *Engine) closeNearbyConnection(c *nearbyConnection) {
	c.once.Do(func() {
		// Keep this generation occupied until its sockets and owned P2P
		// group are closed. A new connection must not race their cleanup.
		c.cancel()
		c.session.Close()
		e.nearby.mu.Lock()
		clear(c.mediaKey)
		if e.nearby.connection == c {
			e.nearby.connection = nil
		}
		e.nearby.mu.Unlock()
		e.transfers.Bus().Emit(Event{Type: "connection.disconnected", Payload: map[string]string{"id": c.info.ID}})
	})
}

func (e *Engine) ConnectNearby(req NearbyConnectRequest) (StartedTransfer, *TransferError) {
	if req.PeerToken == "" || len(req.PeerToken) > 128 || (req.Address == "" && req.DialControl == nil) {
		return StartedTransfer{}, invalidArgument("Choose an available device to connect.")
	}
	if e.NearbyConnection() != nil {
		return StartedTransfer{}, invalidArgument("Disconnect the current device first.")
	}
	e.nearby.mu.Lock()
	config := e.nearby.config
	listening := e.nearby.listener != nil
	e.nearby.mu.Unlock()
	if !listening {
		return StartedTransfer{}, invalidArgument("Enable Nearby before connecting.")
	}
	h, err := e.transfers.StartTransfer()
	if err != nil {
		return StartedTransfer{}, err
	}
	e.transfers.Run(h, func(h *enginesession.TransferHandle) {
		lifetime, cancel := context.WithCancel(context.Background())
		stopHandshake := context.AfterFunc(h.Ctx, cancel)
		handedOff := false
		defer func() {
			stopHandshake()
			if !handedOff {
				cancel()
			}
		}()
		nearbyStatus(h, enginesession.StateConnecting)
		var raw net.Conn
		var dialErr error
		if req.Address != "" {
			raw, dialErr = (&net.Dialer{Timeout: 3 * time.Second}).DialContext(lifetime, "tcp4", req.Address)
		}
		if raw == nil && req.DialControl != nil && lifetime.Err() == nil {
			raw, dialErr = req.DialControl(lifetime)
		}
		if dialErr != nil || raw == nil {
			if raw != nil {
				raw.Close()
			}
			if dialErr == nil {
				dialErr = net.ErrClosed
			}
			emitNearbyFailure(h, dialErr)
			return
		}
		identity, openErr := e.nearby.deviceIdentity()
		if openErr != nil {
			raw.Close()
			emitNearbyFailure(h, openErr)
			return
		}
		s, openErr := nearby.Open(lifetime, raw, nearby.Options{PairingRequired: config.PairingRequired, Pairing: func(ctx context.Context, p nearby.Verification, code string) (string, error) {
			return e.pairNearby(ctx, h, p, code)
		}, CrocDirect: config.CrocDirect, Identity: identity, Client: true, Name: config.Name, LocalToken: config.Token, ExpectedToken: req.PeerToken, Purpose: "connect", Trusted: e.isNearbyTrusted,
			Verify: func(ctx context.Context, p nearby.Verification) (bool, error) {
				answer, err := e.verifyNearby(ctx, h, p)
				return answer.accept, err
			}})
		if openErr != nil {
			emitNearbyFailure(h, openErr)
			return
		}
		request := nearby.ConnectionRequest{PreferWiFiDirect: req.PreferWiFiDirect || s.BluetoothControl()}
		nearbyStatus(h, enginesession.StateAwaitingAcceptance)
		if openErr = s.RequestConnection(request); openErr == nil {
			openErr = e.establishNearbyConnection(lifetime, cancel, stopHandshake, h, s, identity, true, request.PreferWiFiDirect)
		}
		if openErr != nil {
			s.Close()
			emitNearbyFailure(h, openErr)
			return
		}
		handedOff = true
	})
	return StartedTransfer{TransferID: h.TransferID, AttemptID: h.AttemptID}, nil
}

func (e *Engine) establishNearbyConnection(ctx context.Context, cancel context.CancelFunc, detach func() bool, h *enginesession.TransferHandle, bootstrap *nearby.Session, identity nearby.Identity, client, direct bool) error {
	peer, token, id := bootstrap.Peer, bootstrap.PeerToken, bootstrap.ID()
	s := bootstrap
	route := lanRoute
	if direct {
		emitNearbyRoute(h, enginesession.StateConnecting, wifiDirectRoute)
		var err error
		s, err = bootstrap.OpenWiFiDirect(ctx, identity, e.nearby.wifiDirectProvider(), client)
		if err != nil {
			return err
		}
		route = wifiDirectRoute
		// Wait for ConnectionEndpoint on the new data channel before retiring
		// BLE. That exchange proves the peer consumed the final upgrade reply;
		// an ATT-backed Write can return before its last fragment reaches it.
		// BlueZ may take seconds to disconnect and resume advertising.
		// Once the TCP endpoint is confirmed, that OS cleanup must not
		// keep the transfer worker busy while the UI offers Send.
		defer func() { go bootstrap.Close() }()
	}
	keep := false
	defer func() {
		if !keep {
			s.Close()
		}
	}()
	e.nearby.mu.Lock()
	listener := e.nearby.listener
	e.nearby.mu.Unlock()
	if listener == nil {
		return net.ErrClosed
	}
	port, err := NearbyPort(listener.Addr().String())
	if err != nil {
		return err
	}
	local, remote, err := s.ConnectionEndpoint(client, port)
	if err != nil {
		return err
	}
	if ctx.Err() != nil || !detach() {
		return context.Canceled
	}
	mediaKey, keyErr := s.ConnectionMediaKey(client)
	if keyErr != nil {
		return keyErr
	}
	c := &nearbyConnection{ctx: ctx, mediaKey: mediaKey, info: NearbyConnection{ID: id, Token: token, Name: peer.DisplayName, Fingerprint: peer.Fingerprint, Route: route}, session: s, cancel: cancel, local: local, remote: remote}
	e.nearby.mu.Lock()
	if e.nearby.closed || e.nearby.listener != listener || e.nearby.connection != nil {
		e.nearby.mu.Unlock()
		return errors.New("device connection changed during confirmation")
	}
	e.nearby.connection = c
	e.nearby.mu.Unlock()
	keep = true
	h.EmitTerminal(Event{Type: "connection.connected", Payload: c.info})
	go func() {
		defer e.closeNearbyConnection(c)
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
			busy, err := s.ConnectionPulse(client, e.TransferActive())
			if err != nil {
				log.Printf("Nearby %s device connection heartbeat ended: %v", route, err)
				return
			}
			e.nearby.mu.Lock()
			changed := c.info.RemoteBusy != busy
			c.info.RemoteBusy = busy
			info := c.info
			e.nearby.mu.Unlock()
			if changed {
				e.transfers.Bus().Emit(Event{Type: "connection.state", Payload: info})
			}
		}
	}()
	return nil
}

func (e *Engine) resolveMediaConnection(id, token, fingerprint string) []byte {
	e.nearby.mu.Lock()
	defer e.nearby.mu.Unlock()
	c := e.nearby.connection
	if c == nil || c.info.ID != id || c.info.Token != token || c.info.Fingerprint != fingerprint {
		return nil
	}
	return append([]byte(nil), c.mediaKey...)
}
func (e *Engine) acceptedMediaConnection(s *nearby.Session) bool {
	return s.BoundConnectionID != "" && len(e.resolveMediaConnection(s.BoundConnectionID, s.PeerToken, s.Peer.Fingerprint)) == 32
}

func (c *nearbyConnection) sessionContext() context.Context { return c.ctx }
func (e *Engine) localNearbyToken() string {
	e.nearby.mu.Lock()
	defer e.nearby.mu.Unlock()
	return e.nearby.config.Token
}
