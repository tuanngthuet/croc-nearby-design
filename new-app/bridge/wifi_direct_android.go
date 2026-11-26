package main

/*
#include <stdint.h>
*/
import "C"

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/schollz/croc/v11/src/engine"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

type androidWiFiDirect struct{}

func wifiDirectHostStatus() string { return wifiDirectStatus() }
func wifiDirectNameStatus() string { return "available" }

func installWiFiDirect(e *engine.Engine) { e.SetWiFiDirectProvider(androidWiFiDirect{}) }

var androidWiFiDirectState atomic.Value

func wifiDirectStatus() string {
	if value := androidWiFiDirectState.Load(); value != nil {
		return value.(string)
	}
	return "unavailable"
}

//export CrocEngineWiFiDirectState
func CrocEngineWiFiDirectState(state *C.char) {
	if state != nil {
		androidWiFiDirectState.Store(C.GoString(state))
	}
}
func (androidWiFiDirect) CanHost() bool    { return true }
func (androidWiFiDirect) PreferHost() bool { return true }
func (androidWiFiDirect) WiFiDirectHint(ctx context.Context) (string, error) {
	return platformCall(ctx, platformRequest{Operation: "wifi_direct_hint"})
}
func (androidWiFiDirect) HostForPeer(ctx context.Context, peer string) (engine.WiFiDirectNetwork, error) {
	return openAndroidDirect(ctx, "wifi_direct_prepare", peer)
}
func (androidWiFiDirect) Host(ctx context.Context) (engine.WiFiDirectNetwork, error) {
	return nil, errors.New("Android Wi-Fi Direct requires a peer hint")
}
func (androidWiFiDirect) Join(ctx context.Context, address string) (engine.WiFiDirectNetwork, error) {
	return openAndroidDirect(ctx, "wifi_direct_join", address)
}

type androidDirectNetwork struct {
	device string
	ip     net.IP
	once   sync.Once
}

func (n *androidDirectNetwork) DeviceAddress() string { return n.device }
func (n *androidDirectNetwork) LocalIP() net.IP       { return n.ip }
func (n *androidDirectNetwork) Prepare(ctx context.Context) error {
	_, err := platformCall(ctx, platformRequest{Operation: "wifi_direct_prepared"})
	return err
}
func (n *androidDirectNetwork) Activate(ctx context.Context) error {
	_, err := platformCall(ctx, platformRequest{Operation: "wifi_direct_activate"})
	return err
}
func (n *androidDirectNetwork) Ready(ctx context.Context) error {
	if n.ip != nil {
		return nil
	}
	raw, err := platformCall(ctx, platformRequest{Operation: "wifi_direct_ready"})
	if err != nil {
		return err
	}
	var result struct{ Device, IP string }
	if json.Unmarshal([]byte(raw), &result) != nil || net.ParseIP(result.IP).To4() == nil {
		return errors.New("Invalid negotiated Android Wi-Fi Direct address")
	}
	n.ip = net.ParseIP(result.IP).To4()
	return nil
}
func (n *androidDirectNetwork) Close() error {
	n.once.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		platformCall(ctx, platformRequest{Operation: "wifi_direct_stop"})
	})
	return nil
}
func openAndroidDirect(ctx context.Context, operation, address string) (engine.WiFiDirectNetwork, error) {
	raw, err := platformCall(ctx, platformRequest{Operation: operation, Endpoint: address})
	if err != nil {
		return nil, err
	}
	var result struct{ Device, IP string }
	if json.Unmarshal([]byte(raw), &result) != nil || result.Device == "" || len(result.Device) > 512 || (result.IP != "" && net.ParseIP(result.IP).To4() == nil) {
		return nil, errors.New("Invalid Android Wi-Fi Direct group")
	}
	return &androidDirectNetwork{device: result.Device, ip: net.ParseIP(result.IP).To4()}, nil
}
