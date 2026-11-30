package engine

import (
	"context"
	"errors"
	"io"
	"log"
	"net"
	"net/netip"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/schollz/croc/v11/internal/enginesession"
	"github.com/schollz/croc/v11/internal/nearby"
	"github.com/schollz/croc/v11/src/receivefs"
)

const NearbyTransferStarted = "transfer.nearby_started"
const EventSourcesSkipped = "transfer.sources_skipped"
const lanRoute = "lan_direct"
const wifiDirectRoute = "wifi_direct"

type SourcesSkippedPayload struct {
	Count int      `json:"count"`
	Paths []string `json:"paths"`
}

// WiFiDirectProvider is implemented by the platform layer.
type WiFiDirectProvider = nearby.WiFiDirectProvider
type WiFiDirectNetwork = nearby.WiFiDirectNetwork

type NearbyListenerConfig struct {
	PairingRequired        bool         `json:"pairing_required,omitempty"`
	CrocDirect             bool         `json:"croc_direct,omitempty"`
	Address                string       `json:"address"`
	Name                   string       `json:"name"`
	Token                  string       `json:"token"`
	Destination            string       `json:"destination"`
	SelectReceiveDirectory bool         `json:"select_receive_directory,omitempty"`
	UniqueReceiveDirectory bool         `json:"unique_receive_directory,omitempty"`
	Relay                  RelayOptions `json:"relay"`
	listenData             nearby.DataListener
}

type NearbySendRequest struct {
	PreferWiFiDirect  bool                                    `json:"prefer_wifi_direct,omitempty"`
	Address           string                                  `json:"address"`
	PeerToken         string                                  `json:"peer_token"`
	PinnedFingerprint string                                  `json:"-"`
	LocalName         string                                  `json:"local_name"`
	Paths             []string                                `json:"paths"`
	Text              string                                  `json:"text,omitempty"`
	RetryTransferID   string                                  `json:"retry_transfer_id,omitempty"`
	Relay             RelayOptions                            `json:"relay"`
	DialControl       func(context.Context) (net.Conn, error) `json:"-"`
	// AcceptControl lets a sending device act as the TLS server. It must
	// return a newly accepted stream and unblock when its context is canceled.
	AcceptControl func(context.Context) (net.Conn, error) `json:"-"`
	LocalToken    string                                  `json:"local_token,omitempty"`
	WaitForPeer   bool                                    `json:"wait_for_peer,omitempty"`
}

// NearbyReceiveRequest opens control from the receiving device, allowing a
// scanner-only BLE adapter to connect to a sending device's GATT server.
type NearbyReceiveRequest struct {
	NearbyListenerConfig
	PeerToken   string
	DialControl func(context.Context) (net.Conn, error)
}

type nearbyState struct {
	mu           sync.Mutex
	listener     net.Listener
	otherControl net.Listener
	config       NearbyListenerConfig
	identity     nearby.Identity
	store        *nearbyStore
	wifiDirect   WiFiDirectProvider
	closed       bool
	waiter       *nearbyControlWaiter
	connection   *nearbyConnection
}

type nearbyControlWaiter struct {
	connections chan net.Conn
	cancel      context.CancelFunc
}

func (e *Engine) waitNearbyControl(h *enginesession.TransferHandle) (net.Conn, error) {
	waiter := &nearbyControlWaiter{connections: make(chan net.Conn, 1), cancel: h.Cancel}
	n := &e.nearby
	n.mu.Lock()
	if n.listener == nil || n.closed || n.waiter != nil {
		n.mu.Unlock()
		return nil, net.ErrClosed
	}
	n.waiter = waiter
	n.mu.Unlock()
	defer func() {
		n.mu.Lock()
		if n.waiter == waiter {
			n.waiter = nil
		}
		n.mu.Unlock()
		select {
		case conn := <-waiter.connections:
			conn.Close()
		default:
		}
	}()
	select {
	case conn := <-waiter.connections:
		return conn, nil
	case <-h.Ctx.Done():
		return nil, h.Ctx.Err()
	}
}

// SetWiFiDirectProvider installs the adapter used for subsequent Nearby sessions.
func (e *Engine) SetWiFiDirectProvider(provider WiFiDirectProvider) {
	n := &e.nearby
	n.mu.Lock()
	defer n.mu.Unlock()
	n.wifiDirect = provider
}

func (n *nearbyState) wifiDirectProvider() WiFiDirectProvider {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.wifiDirect
}

func (n *nearbyState) deviceIdentity() (nearby.Identity, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.identityLocked()
}

func (n *nearbyState) identityLocked() (nearby.Identity, error) {
	if n.closed {
		return nearby.Identity{}, net.ErrClosed
	}
	if n.identity.Fingerprint == "" {
		var identity nearby.Identity
		var err error
		if n.store == nil {
			identity, err = nearby.GenerateIdentity()
		} else {
			ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
			defer cancel()
			identity, err = n.store.identity(ctx)
		}
		if err != nil {
			return nearby.Identity{}, err
		}
		n.identity = identity
	}
	return n.identity, nil
}

// ListenNearby begins accepting Nearby control connections on TCP and returns
// the bound address. Advertise that port and Token through external discovery.
func (e *Engine) ListenNearby(config NearbyListenerConfig) (string, error) {
	if config.Destination == "" || config.Token == "" || len(config.Token) > 128 || len(config.Name) > 128 {
		return "", errors.New("Nearby requires a receive directory and a valid discovery token")
	}
	directory, err := filepath.Abs(config.Destination)
	if err != nil {
		return "", err
	}
	config.Destination = directory
	n := &e.nearby
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.listener != nil {
		return "", errors.New("Nearby is already listening")
	}
	id, err := n.identityLocked()
	if err != nil {
		return "", err
	}
	listener, err := net.Listen("tcp4", config.Address)
	if err != nil {
		return "", err
	}
	n.listener = listener
	n.config = config
	go e.acceptNearby(listener, id, config)
	return listener.Addr().String(), nil
}

// AttachNearbyControl accepts an additional byte stream using the active Nearby configuration.
func (e *Engine) AttachNearbyControl(listener net.Listener) error {
	n := &e.nearby
	n.mu.Lock()
	defer n.mu.Unlock()
	if listener == nil || n.listener == nil || n.otherControl != nil {
		return errors.New("Nearby cannot attach another control listener")
	}
	n.otherControl = listener
	go e.acceptNearby(listener, n.identity, n.config)
	return nil
}

// DetachNearbyControl retires a stopped radio listener so discovery can recover
// after the user switches Bluetooth back on. Existing transfers are untouched.
func (e *Engine) DetachNearbyControl() {
	n := &e.nearby
	n.mu.Lock()
	old := n.otherControl
	n.otherControl = nil
	n.mu.Unlock()
	if old != nil {
		old.Close()
	}
}

// TransferActive reports whether a transfer currently owns the engine.
func (e *Engine) TransferActive() bool { return e.transfers.Busy() }

// StopNearby stops accepting new incoming offers. Already accepted sessions
// can finish using their existing connection.
func (e *Engine) StopNearby() { e.stopNearby(false) }

func (e *Engine) stopNearby(shutdown bool) {
	e.DisconnectNearbyConnection()
	n := &e.nearby
	n.mu.Lock()
	defer n.mu.Unlock()
	if shutdown {
		n.closed = true
	}
	if n.waiter != nil {
		n.waiter.cancel()
		n.waiter = nil
	}
	if n.listener != nil {
		n.listener.Close()
		n.listener = nil
	}
	if n.otherControl != nil {
		n.otherControl.Close()
		n.otherControl = nil
	}
}

func (e *Engine) acceptNearby(listener net.Listener, identity nearby.Identity, config NearbyListenerConfig) {
	for {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		e.nearby.mu.Lock()
		waiter := e.nearby.waiter
		if waiter != nil {
			e.nearby.waiter = nil
			waiter.connections <- conn
		}
		e.nearby.mu.Unlock()
		if waiter != nil {
			continue
		}
		h, busy := e.transfers.StartTransfer()
		if busy != nil {
			conn.Close()
			continue
		}
		e.transfers.Run(h, func(h *enginesession.TransferHandle) {
			e.receiveNearby(h, conn, identity, config, false, "")
		})
	}
}

func (e *Engine) receiveNearby(h *enginesession.TransferHandle, conn net.Conn, identity nearby.Identity, config NearbyListenerConfig, client bool, expectedToken string) {
	lifetime, cancelLifetime := context.WithCancel(context.Background())
	detach := context.AfterFunc(h.Ctx, cancelLifetime)
	handedOff := false
	defer func() {
		detach()
		if !handedOff {
			cancelLifetime()
		}
	}()
	var remember bool
	started := false
	connectionAttempt := false
	mediaAttempt := false
	begin := func() {
		if !started {
			started = true
			route, operation := "nearby", "transfer"
			if connectionAttempt {
				route, operation = "peer_connection", "connect"
			} else if mediaAttempt {
				route, operation = "quic_udp_lan", "media"
			}
			h.Emit(Event{Type: NearbyTransferStarted, Payload: map[string]string{"direction": "receive", "route": route, "operation": operation}})
		}
	}
	options := nearby.Options{
		PairingRequired: config.PairingRequired, Pairing: func(ctx context.Context, p nearby.Verification, code string) (string, error) {
			connectionAttempt = true
			begin()
			return e.pairNearby(ctx, h, p, code)
		}, ResolveConnection: e.resolveMediaConnection, CrocDirect: config.CrocDirect, Identity: identity, Client: client, Name: config.Name, LocalToken: config.Token, ExpectedToken: expectedToken,
		Trusted: e.isNearbyTrusted,
		Verify: func(ctx context.Context, peer nearby.Verification) (bool, error) {
			connectionAttempt = peer.Purpose == "connect"
			begin()
			answer, err := e.verifyNearby(ctx, h, peer)
			remember = answer.trust
			return answer.accept, err
		},
	}
	session, err := nearby.Open(lifetime, conn, options)
	if err != nil {
		emitNearbyFailure(h, err)
		return
	}
	defer func() {
		if !handedOff {
			session.Close()
		}
	}()
	if session.Connection {
		connectionAttempt = true
		begin()
		request, err := session.AcceptConnection(lifetime, func(ctx context.Context) (bool, error) {
			if e.NearbyConnection() != nil {
				return false, nil
			}
			if config.PairingRequired {
				return true, nil
			}
			return e.prompts.askRequest(ctx, h, ConsentRequest{Kind: "connect", Name: session.Peer.DisplayName})
		})
		if err == nil {
			err = e.establishNearbyConnection(lifetime, cancelLifetime, detach, h, session, identity, client, request.PreferWiFiDirect || session.BluetoothControl())
		}
		if err != nil {
			emitNearbyFailure(h, err)
			return
		}
		handedOff = true
		return
	}
	e.rememberNearby(h, session.Peer, remember)
	offer, err := session.AcceptTransfer(h.Ctx, func(ctx context.Context, offer nearby.Offer) (bool, error) {
		mediaAttempt = offer.Media != ""
		begin()
		nearbyStatus(h, enginesession.StateAwaitingAcceptance)
		if offer.Media != "" && (!e.mediaEnabled() || !e.acceptedMediaConnection(session)) {
			return false, nil
		}
		if offer.Media == "" && !e.connectedPeer(session.Peer.Fingerprint) {
			yes, err := e.prompts.askRequest(ctx, h, ConsentRequest{
				Kind: "accept", Name: session.Peer.DisplayName,
				FilesCount: offer.Files, FolderCount: offer.Folders, BytesTotal: offer.Bytes,
				Text: offer.Text, Media: offer.Media != "",
			})
			if err != nil || !yes {
				return false, err
			}
		}
		if config.SelectReceiveDirectory && offer.Media == "" && !offer.Text {
			answer, err := e.prompts.askChoice(ctx, h, ConsentRequest{
				Kind: "receive_directory", Name: session.Peer.DisplayName,
				FilesCount: offer.Files, FolderCount: offer.Folders, BytesTotal: offer.Bytes,
			})
			if err != nil || !answer.accept {
				return false, err
			}
			config.Destination = answer.directory
		}
		return true, nil
	})
	if err != nil {
		emitNearbyFailure(h, err)
		return
	}
	nearbyStatus(h, enginesession.StateConnecting)
	if offer.Media != "" {
		e.receiveMedia(h, session, identity)
		return
	}
	if config.UniqueReceiveDirectory && !offer.Text {
		config.Destination = filepath.Join(config.Destination, h.TransferID+"-"+h.AttemptID+"-"+strconv.FormatInt(time.Now().UnixNano(), 10))
	}
	received, route, err := e.routeNearbyReceiver(h, session, identity, offer, config)
	if err != nil {
		emitNearbyFailure(h, err)
		return
	}
	directory := config.Destination
	if received.Offer.Text {
		directory = ""
	}
	h.EmitTerminal(Event{
		Type: enginesession.EventTransferCompleted,
		Payload: enginesession.CompletedPayload{
			Route: route, FilesCount: received.Files, BytesTotal: received.Bytes, DestinationDir: directory,
			TextContent: received.Text,
		},
	})
}

func (e *Engine) SendNearby(req NearbySendRequest) (StartedTransfer, *TransferError) {
	if req.WaitForPeer {
		if req.Address != "" || req.DialControl != nil || req.AcceptControl != nil {
			return StartedTransfer{}, invalidArgument("Waiting for a receiver requires the active Nearby listener.")
		}
		e.nearby.mu.Lock()
		active := e.nearby.listener != nil && !e.nearby.closed
		req.LocalToken = e.nearby.config.Token
		e.nearby.mu.Unlock()
		if !active {
			return StartedTransfer{}, invalidArgument("Enable Nearby before waiting for a receiver.")
		}
	}
	if req.AcceptControl != nil && (req.Address != "" || req.DialControl != nil || req.LocalToken == "") {
		return StartedTransfer{}, invalidArgument("Reverse control requires a local token and a single accepting provider.")
	}
	address, err := netip.ParseAddrPort(req.Address)
	if req.Address != "" && (err != nil || !address.Addr().Is4() || !address.Addr().IsGlobalUnicast() && !address.Addr().IsLoopback() || address.Port() == 0) {
		return StartedTransfer{}, invalidArgument("The Nearby candidate has an invalid LAN address.")
	}
	if req.Address == "" && req.DialControl == nil && req.AcceptControl == nil && !req.WaitForPeer {
		return StartedTransfer{}, invalidArgument("The Nearby candidate has no control endpoint.")
	}
	if (len(req.Paths) == 0) == (req.Text == "") || req.PeerToken == "" && !req.WaitForPeer || len(req.PeerToken) > 128 || len(req.LocalName) > 128 || len(req.LocalToken) > 128 {
		return StartedTransfer{}, invalidArgument("Select files or text and a valid Nearby candidate.")
	}
	paths := slices.Clone(req.Paths)
	return e.startAttempt(req.RetryTransferID, func(h *enginesession.TransferHandle) {
		nearbyStatus(h, enginesession.StatePreparing)
		var source nearby.Source
		var err error
		if req.Text != "" {
			source, err = nearby.PrepareText(req.Text)
		} else {
			source, err = nearby.Prepare(h.Ctx, paths)
		}
		if err != nil {
			emitNearbyFailure(h, err)
			return
		}
		if source.SkippedCount > 0 {
			h.Emit(Event{Type: EventSourcesSkipped, Payload: SourcesSkippedPayload{
				Count: source.SkippedCount, Paths: source.SkippedPaths,
			}})
		}
		id, err := e.nearby.deviceIdentity()
		if err != nil {
			emitNearbyFailure(h, err)
			return
		}
		nearbyStatus(h, enginesession.StateConnecting)
		var conn net.Conn
		if req.WaitForPeer {
			conn, err = e.waitNearbyControl(h)
		}
		if req.AcceptControl != nil {
			conn, err = req.AcceptControl(h.Ctx)
		}
		if address.IsValid() {
			conn, err = (&net.Dialer{Timeout: 3 * time.Second}).DialContext(h.Ctx, "tcp4", address.String())
		}
		if conn == nil && req.DialControl != nil && h.Ctx.Err() == nil {
			conn, err = req.DialControl(h.Ctx)
		}
		if conn == nil && err == nil {
			err = io.ErrClosedPipe
		}
		if err != nil {
			if conn != nil {
				conn.Close()
			}
			emitNearbyFailure(h, err)
			return
		}
		var remember bool
		options := nearby.Options{
			CrocDirect: e.crocDirectEnabled(), Identity: id, Client: req.AcceptControl == nil && !req.WaitForPeer, Name: req.LocalName,
			LocalToken: req.LocalToken, ExpectedToken: req.PeerToken,
			PinnedFingerprint: req.PinnedFingerprint,
			Trusted:           e.isNearbyTrusted,
			Verify: func(ctx context.Context, peer nearby.Verification) (bool, error) {
				answer, err := e.verifyNearby(ctx, h, peer)
				remember = answer.trust
				return answer.accept, err
			},
		}
		if info := e.NearbyConnection(); info != nil && options.CrocDirect {
			options.ConnectionID = info.ID
			options.ConnectionKey = e.resolveMediaConnection(info.ID, info.Token, info.Fingerprint)
			options.LocalToken = e.localNearbyToken()
		}
		session, err := nearby.Open(h.Ctx, conn, options)
		if err != nil {
			emitNearbyFailure(h, err)
			return
		}
		defer session.Close()
		e.rememberNearby(h, session.Peer, remember)
		nearbyStatus(h, enginesession.StateAwaitingAcceptance)
		source.Offer.PreferWiFiDirect = session.WiFiDirect && (req.PreferWiFiDirect || session.BluetoothControl())
		if err := session.OfferTransfer(source.Offer); err != nil {
			emitNearbyFailure(h, err)
			return
		}
		nearbyStatus(h, enginesession.StateConnecting)
		route, err := e.routeNearbySender(h, session, id, source, req)
		if err != nil {
			emitNearbyFailure(h, err)
			return
		}
		h.EmitTerminal(Event{
			Type:    enginesession.EventTransferCompleted,
			Payload: enginesession.CompletedPayload{Route: route, FilesCount: source.Offer.Files, BytesTotal: source.Offer.Bytes},
		})
	})
}

// ReceiveNearby opens a control stream as a TLS client and receives an offer.
// The adapter owns connection establishment. The engine owns authentication,
// consent, route selection and receiving the payload.
func (e *Engine) ReceiveNearby(req NearbyReceiveRequest) (StartedTransfer, *TransferError) {
	if req.DialControl == nil || req.PeerToken == "" || len(req.PeerToken) > 128 ||
		req.Token == "" || len(req.Token) > 128 || len(req.Name) > 128 || req.Destination == "" {
		return StartedTransfer{}, invalidArgument("Select a Nearby sender, a local token and a receive directory.")
	}
	destination, err := filepath.Abs(req.Destination)
	if err != nil {
		return StartedTransfer{}, invalidArgument("The receive directory is invalid.")
	}
	req.Destination = destination
	return e.startAttempt("", func(h *enginesession.TransferHandle) {
		nearbyStatus(h, enginesession.StateConnecting)
		id, err := e.nearby.deviceIdentity()
		if err != nil {
			emitNearbyFailure(h, err)
			return
		}
		conn, err := req.DialControl(h.Ctx)
		if conn == nil && err == nil {
			err = io.ErrClosedPipe
		}
		if err != nil {
			if conn != nil {
				conn.Close()
			}
			emitNearbyFailure(h, err)
			return
		}
		e.receiveNearby(h, conn, id, req.NearbyListenerConfig, true, req.PeerToken)
	})
}

func (e *Engine) isNearbyTrusted(peer nearby.Verification) bool {
	return (!e.crocDirectEnabled() && e.connectedPeer(peer.Fingerprint)) || (e.nearby.store != nil && e.nearby.store.trusted(peer))
}

func (e *Engine) verifyNearby(ctx context.Context, h *enginesession.TransferHandle, peer nearby.Verification) (consentAnswer, error) {
	nearbyStatus(h, enginesession.StateAwaitingAcceptance)
	store := e.nearby.store
	return e.prompts.askChoice(ctx, h, ConsentRequest{
		Kind: "verify", Name: peer.DisplayName, SAS: peer.SAS,
		CanTrust:   store != nil && !store.trusted(peer),
		KeyChanged: store != nil && store.changedKey(peer),
	})
}

func (e *Engine) rememberNearby(h *enginesession.TransferHandle, peer nearby.Verification, remember bool) {
	if remember && e.nearby.store != nil {
		if err := e.nearby.store.update(TrustedPeer{Fingerprint: peer.Fingerprint, Name: peer.DisplayName}, false); err != nil {
			h.Emit(Event{Type: enginesession.EventTransferStatus, Payload: enginesession.StatusPayload{Notice: "Could not save the verified Nearby key."}})
		}
	}
}

func nearbyStatus(h *enginesession.TransferHandle, state enginesession.TaskState) {
	h.Emit(Event{Type: enginesession.EventTransferState, Payload: enginesession.StatePayload{State: state, Route: "nearby"}})
}

func nearbyProgress(h *enginesession.TransferHandle, route string) nearby.Progress {
	started := time.Now()
	var last time.Time
	return func(done, total, resumed int64) {
		now := time.Now()
		if now.Sub(last) < 125*time.Millisecond && done != total {
			return
		}
		last = now
		var speed float64
		if elapsed := now.Sub(started).Seconds(); elapsed > 0 && done > resumed {
			speed = float64(done-resumed) / elapsed
		}
		h.Emit(Event{Type: enginesession.EventTransferProgress, Payload: enginesession.ProgressPayload{
			Route: route, Phase: "transferring", BytesTransferred: done, BytesTotal: total, ResumedBytes: resumed,
			SpeedBytesPerSec: speed,
		}})
	}
}

func emitNearbyFailure(h *enginesession.TransferHandle, err error) {
	if h.Ctx.Err() != nil {
		h.EmitTerminal(Event{Type: enginesession.EventTransferCancelled})
		return
	}
	var network net.Error
	var bluetooth interface{ BluetoothErrorCode() string }
	switch {
	case errors.As(err, &bluetooth):
		result := &TransferError{Code: enginesession.ErrorCode(bluetooth.BluetoothErrorCode()), Message: err.Error(), Retryable: true}
		h.EmitTerminal(Event{Type: enginesession.EventTransferFailed, Error: result})
	case errors.Is(err, nearby.ErrWiFiDirectNegotiation):
		code := enginesession.ErrorCode("route_disconnected")
		if errors.As(err, &network) && network.Timeout() {
			code = enginesession.ErrRouteTimeout
		}
		h.EmitTerminal(Event{Type: enginesession.EventTransferFailed, Error: &TransferError{Code: code, Message: "Wi-Fi Direct negotiation did not complete. Check any system confirmation and retry.", Retryable: true}})
	case errors.Is(err, nearby.ErrWiFiDirectUnavailable):
		h.EmitTerminal(Event{Type: enginesession.EventTransferFailed, Error: &TransferError{Code: enginesession.ErrUnsupportedCap, Message: "Wi-Fi Direct unavailable on one of the peers.", Retryable: true}})
	case errors.Is(err, nearby.ErrLANUnavailable):
		h.EmitTerminal(Event{Type: enginesession.EventTransferFailed, Error: &TransferError{Code: "lan_unavailable", Message: "Direct LAN unavailable and no relay was permitted.", Retryable: true}})
	case errors.Is(err, errRelaySetup):
		h.EmitTerminal(Event{Type: enginesession.EventTransferFailed, Error: &TransferError{Code: enginesession.ErrRelayUnavailable, Message: "Nearby relay could not be established.", Retryable: true}})
	case errors.Is(err, errRelayOffer):
		h.EmitTerminal(Event{Type: enginesession.EventTransferFailed, Error: &TransferError{Code: enginesession.ErrAuthFailed, Message: "The relay transfer differs from the accepted Nearby offer."}})
	case errors.Is(err, nearby.ErrRejected):
		h.EmitTerminal(Event{Type: enginesession.EventTransferFailed, Error: &TransferError{Code: enginesession.ErrRequestRejected, Message: "Nearby offer declined."}})
	case errors.Is(err, nearby.ErrAuthentication), errors.Is(err, nearby.ErrUnverified):
		log.Printf("Nearby verification failed: %v", err)
		h.EmitTerminal(Event{Type: enginesession.EventTransferFailed, Error: &TransferError{Code: enginesession.ErrAuthFailed, Message: "Nearby peer verification failed."}})
	case errors.Is(err, nearby.ErrChecksum):
		h.EmitTerminal(Event{Type: enginesession.EventTransferFailed, Error: &TransferError{Code: enginesession.ErrChecksumMismatch, Message: "Nearby file checksum did not match."}})
	case errors.Is(err, nearby.ErrSourceChanged):
		h.EmitTerminal(Event{Type: enginesession.EventTransferFailed, Error: &TransferError{Code: enginesession.ErrSourceChanged, Message: "Nearby source file changed."}})
	case errors.Is(err, receivefs.ErrUnsafePath), errors.Is(err, receivefs.ErrPathCollision):
		h.EmitTerminal(Event{Type: enginesession.EventTransferFailed, Error: &TransferError{Code: enginesession.ErrPathInvalid, Message: "Invalid Nearby file path."}})
	case errors.As(err, &network) && network.Timeout():
		h.EmitTerminal(Event{Type: enginesession.EventTransferFailed, Error: &TransferError{Code: enginesession.ErrRouteTimeout, Message: "Nearby connection timed out.", Retryable: true}})
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, io.ErrClosedPipe), errors.Is(err, net.ErrClosed), errors.Is(err, syscall.ECONNRESET), errors.Is(err, syscall.ECONNABORTED), errors.Is(err, syscall.EPIPE):
		h.EmitTerminal(Event{Type: enginesession.EventTransferFailed, Error: &TransferError{Code: "route_disconnected", Message: "Nearby connection was interrupted. Retry to continue verified files.", Retryable: true}})
	default:
		emitFailure(h, err, "", "")
	}
}

// NearbyPort returns the TCP port to advertise through the discovery module.
func NearbyPort(address string) (int, error) {
	_, port, err := net.SplitHostPort(address)
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(port)
}

func (e *Engine) crocDirectEnabled() bool {
	e.nearby.mu.Lock()
	defer e.nearby.mu.Unlock()
	return e.nearby.config.CrocDirect
}
