package main

/*
#include <stdint.h>
*/
import "C"

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/schollz/croc/v11/src/discovery"
	"github.com/schollz/croc/v11/src/engine"
)

type runtimeInstance struct {
	engine         *engine.Engine
	mu             sync.Mutex
	discovery      *discovery.Service
	bluetooth      bluetoothNearby
	bleStatus      string
	wifiDirect     string
	name           string
	closed         bool
	nearbyError    error
	bluetoothRetry time.Time
}

type bluetoothNearby interface {
	io.Closer
	Status() string
}

//export CrocEngineReplyReceiveDirectory
func CrocEngineReplyReceiveDirectory(handle C.uint64_t, input *C.char) *C.char {
	e := instance(handle)
	var req struct {
		RequestID string `json:"request_id"`
		Directory string `json:"directory"`
	}
	if e == nil || input == nil || json.Unmarshal([]byte(C.GoString(input)), &req) != nil {
		return nearbyError("invalid_argument", "Invalid receive-directory reply.")
	}
	return output(map[string]bool{"accepted": e.ReplyReceiveDirectory(req.RequestID, req.Directory)})
}

//export CrocEngineNearbyPartials
func CrocEngineNearbyPartials(handle C.uint64_t, input *C.char) *C.char {
	r := runtimeFor(handle)
	if r == nil {
		return nearbyError("invalid_argument", "Invalid engine handle.")
	}
	var req struct {
		Directory string `json:"directory"`
		Clear     bool   `json:"clear"`
	}
	if input == nil || json.Unmarshal([]byte(C.GoString(input)), &req) != nil {
		return nearbyError("invalid_argument", "Invalid partial-storage request.")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	usage, err := r.engine.ManageNearbyPartials(ctx, req.Directory, req.Clear)
	if err != nil {
		return nearbyError("partial_storage_unavailable", err.Error())
	}
	return output(usage)
}

func newRuntimeInstance() *runtimeInstance {
	dir, err := os.UserConfigDir()
	var e *engine.Engine
	if err == nil {
		dir = filepath.Join(dir, "croc-nearby", "nearby")
		e, err = engine.OpenWithNearbyStore(dir, platformKeyring(dir))
	}
	if err != nil {
		e = engine.New()
	}
	installWiFiDirect(e)
	return &runtimeInstance{engine: e, nearbyError: err}
}

func (r *runtimeInstance) close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.closed = true
	r.stopDiscovery()
	r.engine.Shutdown()
}

func (r *runtimeInstance) stopDiscovery() {
	if r.bluetooth != nil {
		r.bluetooth.Close()
		r.bluetooth = nil
	}
	if r.discovery != nil {
		r.discovery.Stop()
		r.discovery = nil
	}
}

func runtimeFor(handle C.uint64_t) *runtimeInstance {
	if value, ok := engines.Load(uint64(handle)); ok {
		return value.(*runtimeInstance)
	}
	return nil
}

func nearbyError(code, message string) *C.char {
	return output(map[string]any{"error": map[string]string{"code": code, "message": message}})
}

//export CrocEngineNearbyStart
func CrocEngineNearbyStart(handle C.uint64_t, input *C.char) *C.char {
	r := runtimeFor(handle)
	if r == nil {
		return nearbyError("invalid_argument", "Invalid engine handle.")
	}
	var cfg struct {
		Name        string              `json:"name"`
		Destination string              `json:"destination"`
		Relay       engine.RelayOptions `json:"relay"`
		Media       bool                `json:"media"`
	}
	if input == nil || json.Unmarshal([]byte(C.GoString(input)), &cfg) != nil ||
		cfg.Name == "" || !utf8.ValidString(cfg.Name) || len(cfg.Name) > 48 {
		return nearbyError("invalid_argument", "Enter a device name of up to 48 UTF-8 bytes.")
	}
	cfg.Relay = engine.RelayOptions{LocalOnly: true}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return nearbyError("invalid_argument", "Engine has been closed.")
	}
	if r.nearbyError != nil {
		return nearbyError("nearby_unavailable", r.nearbyError.Error())
	}
	if r.discovery != nil {
		return nearbyError("invalid_argument", "Discovery is already active.")
	}
	capabilities := discovery.CapFileSend | discovery.CapFileReceive
	if cfg.Media {
		capabilities |= discovery.CapScreenStreamV2
	}
	if !cfg.Relay.LocalOnly {
		capabilities |= discovery.CapCrocRelay
	}
	wifiDirect := wifiDirectStatus()
	if supportsWiFiDirect(wifiDirect) {
		capabilities |= discovery.CapWiFiDirect
	}
	deviceID, err := r.engine.NearbyDeviceID()
	if err != nil {
		return nearbyError("nearby_unavailable", err.Error())
	}
	service := discovery.NewService(cfg.Name, 0, capabilities)
	if err := service.SetDeviceID(deviceID); err != nil {
		return nearbyError("nearby_unavailable", err.Error())
	}
	configureDiscovery(service)
	address, err := r.engine.ListenNearby(engine.NearbyListenerConfig{
		Address: "0.0.0.0:0", Name: cfg.Name, Token: service.DiscoveryToken(), Destination: cfg.Destination, Relay: cfg.Relay, UniqueReceiveDirectory: runtime.GOOS == "android", SelectReceiveDirectory: true, CrocDirect: true, PairingRequired: true,
	})
	if err != nil {
		return nearbyError("nearby_unavailable", err.Error())
	}
	port, err := engine.NearbyPort(address)
	if err != nil {
		r.engine.StopNearby()
		return nearbyError("nearby_unavailable", err.Error())
	}
	service.SetControlPort(port)
	if err := service.Start(); err != nil {
		r.engine.StopNearby()
		return nearbyError("nearby_unavailable", err.Error())
	}
	r.name, r.discovery = cfg.Name, service
	bluetooth, bleStatus := startBluetoothNearby(r.engine, service, cfg.Name)
	r.bluetooth, r.bleStatus, r.wifiDirect = bluetooth, bleStatus, wifiDirect
	return output(map[string]any{"port": port, "credential_mode": r.engine.NearbyCredentialMode(), "wifi_direct_status": wifiDirect, "ble_status": bleStatus})
}

//export CrocEngineNearbyStatus
func CrocEngineNearbyStatus(handle C.uint64_t) *C.char {
	r := runtimeFor(handle)
	if r == nil {
		return nearbyError("invalid_argument", "Invalid engine handle.")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.discovery == nil {
		return output(map[string]string{"ble_status": "inactive", "wifi_direct_status": "inactive"})
	}
	ble, wifiDirect := r.bleStatus, wifiDirectStatus()
	if r.bluetooth != nil {
		ble = r.bluetooth.Status()
	}
	radio := bluetoothRadioStatus()
	if !r.engine.PlatformActive() && !bleRunning(ble) && radio == "available" && time.Now().After(r.bluetoothRetry) {
		r.bluetoothRetry = time.Now().Add(5 * time.Second)
		if r.bluetooth != nil {
			r.bluetooth.Close()
			r.bluetooth = nil
		}
		r.engine.DetachNearbyControl()
		r.bluetooth, r.bleStatus = startBluetoothNearby(r.engine, r.discovery, r.name)
		ble = r.bleStatus
	}
	return output(map[string]any{"ble_status": ble, "bluetooth_radio_status": radio, "discovery_error": r.discovery.NetworkError(), "wifi_direct_status": wifiDirect, "wifi_direct_host_status": wifiDirectHostStatus(), "wifi_direct_name_status": wifiDirectNameStatus(), "connection": r.engine.NearbyConnection()})
}

func bleRunning(state string) bool {
	return state == "available" || state == "scan_only" || state == "advertise_only"
}

//export CrocEngineConnectNearby
func CrocEngineConnectNearby(handle C.uint64_t, input *C.char) *C.char {
	r := runtimeFor(handle)
	if r == nil {
		return nearbyError("invalid_argument", "Invalid engine handle.")
	}
	var req struct {
		Token            string `json:"peer_token"`
		PreferWiFiDirect bool   `json:"prefer_wifi_direct"`
		ControlRoute     string `json:"control_route"`
	}
	if input == nil || json.Unmarshal([]byte(C.GoString(input)), &req) != nil {
		return nearbyError("invalid_argument", "Invalid connection request.")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.discovery != nil {
		for _, peer := range r.discovery.Peers() {
			if peer.DiscoveryToken != req.Token {
				continue
			}
			address, endpoint, routeErr := connectionRoute(req.ControlRoute, peer.LANAddr, peer.BLEAddress)
			if routeErr != nil {
				return nearbyError("peer_expired", routeErr.Error())
			}
			direct := req.PreferWiFiDirect
			if req.ControlRoute != "" {
				direct = req.ControlRoute == "ble_wifi_direct"
			}
			started, err := r.engine.ConnectNearby(engine.NearbyConnectRequest{PeerToken: req.Token, Address: address, DialControl: dialBluetoothControl(endpoint), PreferWiFiDirect: direct})
			if err != nil {
				return output(result{Error: err})
			}
			return output(result{Transfer: &started})
		}
	}
	return nearbyError("peer_expired", "This device is no longer available.")
}

//export CrocEngineDisconnectNearby
func CrocEngineDisconnectNearby(handle C.uint64_t) {
	if r := runtimeFor(handle); r != nil {
		r.engine.DisconnectNearbyConnection()
	}
}

//export CrocEngineNearbyTrusted
func CrocEngineNearbyTrusted(handle C.uint64_t) *C.char {
	if r := runtimeFor(handle); r != nil {
		return output(r.engine.TrustedNearbyPeers())
	}
	return C.CString("[]")
}

//export CrocEngineNearbyForget
func CrocEngineNearbyForget(handle C.uint64_t, key *C.char) *C.char {
	r := runtimeFor(handle)
	if r == nil || key == nil {
		return nearbyError("invalid_argument", "Invalid engine handle or peer key.")
	}
	if err := r.engine.ForgetNearbyPeer(C.GoString(key)); err != nil {
		return nearbyError("nearby_unavailable", err.Error())
	}
	return C.CString("{}")
}

//export CrocEngineNearbyStop
func CrocEngineNearbyStop(handle C.uint64_t) {
	if r := runtimeFor(handle); r != nil {
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.discovery != nil {
			r.stopDiscovery()
			r.engine.StopNearby()
		}
	}
}

//export CrocEngineNearbyPeers
func CrocEngineNearbyPeers(handle C.uint64_t) *C.char {
	if r := runtimeFor(handle); r != nil {
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.discovery != nil {
			return output(r.discovery.Peers())
		}
	}
	return C.CString("[]")
}

//export CrocEngineSendNearby
func CrocEngineSendNearby(handle C.uint64_t, input *C.char) *C.char {
	r := runtimeFor(handle)
	if r == nil {
		return nearbyError("invalid_argument", "Invalid engine handle.")
	}
	var req struct {
		Token            string              `json:"peer_token"`
		Paths            []string            `json:"paths"`
		Text             string              `json:"text,omitempty"`
		RetryTransferID  string              `json:"retry_transfer_id,omitempty"`
		Relay            engine.RelayOptions `json:"relay"`
		WaitForPeer      bool                `json:"wait_for_peer"`
		PreferWiFiDirect bool                `json:"prefer_wifi_direct"`
	}
	if input == nil || json.Unmarshal([]byte(C.GoString(input)), &req) != nil {
		return nearbyError("invalid_argument", "Invalid Nearby request JSON.")
	}
	req.Relay = engine.RelayOptions{LocalOnly: true}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.discovery != nil {
		if connection := r.engine.NearbyConnection(); connection != nil && connection.Token == req.Token && !req.WaitForPeer {
			started, err := r.engine.SendNearby(engine.NearbySendRequest{PeerToken: req.Token, PinnedFingerprint: connection.Fingerprint, LocalName: r.name, Paths: req.Paths, Text: req.Text, RetryTransferID: req.RetryTransferID, Relay: req.Relay,
				DialControl: func(ctx context.Context) (net.Conn, error) { return r.engine.DialNearbyConnection(ctx, req.Token) }})
			if err != nil {
				return output(result{Error: err})
			}
			return output(result{Transfer: &started})
		}
		if req.WaitForPeer {
			started, err := r.engine.SendNearby(engine.NearbySendRequest{
				WaitForPeer: true, LocalName: r.name, Paths: req.Paths, Text: req.Text,
				PreferWiFiDirect: req.PreferWiFiDirect,
				RetryTransferID:  req.RetryTransferID, Relay: req.Relay,
			})
			if err != nil {
				return output(result{Error: err})
			}
			return output(result{Transfer: &started})
		}
		for _, peer := range r.discovery.Peers() {
			if peer.DiscoveryToken != req.Token || peer.Capabilities&discovery.CapFileReceive == 0 {
				continue
			}
			started, err := r.engine.SendNearby(engine.NearbySendRequest{
				Address: peer.LANAddr, PeerToken: req.Token, LocalName: r.name, Paths: req.Paths, Text: req.Text,
				PreferWiFiDirect: req.PreferWiFiDirect,
				RetryTransferID:  req.RetryTransferID,
				Relay:            req.Relay,
				DialControl:      dialBluetoothControl(peer.BLEAddress),
			})
			if err != nil {
				return output(result{Error: err})
			}
			return output(result{Transfer: &started})
		}
	}
	return nearbyError("peer_expired", "This device is no longer available through Nearby.")
}

//export CrocEngineReceiveNearby
func CrocEngineReceiveNearby(handle C.uint64_t, input *C.char) *C.char {
	r := runtimeFor(handle)
	if r == nil {
		return nearbyError("invalid_argument", "Invalid engine handle.")
	}
	var req struct {
		Token       string              `json:"peer_token"`
		Destination string              `json:"directory"`
		Relay       engine.RelayOptions `json:"relay"`
	}
	if input == nil || json.Unmarshal([]byte(C.GoString(input)), &req) != nil {
		return nearbyError("invalid_argument", "Invalid Nearby request JSON.")
	}
	req.Relay = engine.RelayOptions{LocalOnly: true}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.discovery == nil {
		return nearbyError("nearby_unavailable", "Enable Nearby before selecting a sender.")
	}
	for _, peer := range r.discovery.Peers() {
		if peer.DiscoveryToken != req.Token || peer.Capabilities&discovery.CapFileSend == 0 {
			continue
		}
		started, err := r.engine.ReceiveNearby(engine.NearbyReceiveRequest{
			NearbyListenerConfig: engine.NearbyListenerConfig{
				Name: r.name, Token: r.discovery.DiscoveryToken(),
				Destination: req.Destination, Relay: req.Relay,
			},
			PeerToken: req.Token,
			DialControl: func(ctx context.Context) (net.Conn, error) {
				var conn net.Conn
				var err error
				if peer.LANAddr != "" {
					conn, err = (&net.Dialer{Timeout: 3 * time.Second}).DialContext(ctx, "tcp4", peer.LANAddr)
					if err == nil {
						return conn, nil
					}
				}
				if dial := dialBluetoothControl(peer.BLEAddress); dial != nil {
					return dial(ctx)
				}
				if err == nil {
					err = net.ErrClosed
				}
				return nil, err
			},
		})
		if err != nil {
			return output(result{Error: err})
		}
		return output(result{Transfer: &started})
	}
	return nearbyError("peer_expired", "This sender is no longer available through Nearby.")
}
