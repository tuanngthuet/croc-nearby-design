package main

/*
#include <stdint.h>
*/
import "C"

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/schollz/croc/v11/src/engine"
	"github.com/schollz/croc/v11/src/discovery"
)

type platformRequest struct {
	ID        uint64 `json:"id"`
	Operation string `json:"operation"`
	Path      string `json:"path,omitempty"`
	Endpoint  string `json:"endpoint,omitempty"`
	Token     string `json:"token,omitempty"`
	Name      string `json:"name,omitempty"`
}
type platformResponse struct {
	ID        uint64 `json:"id"`
	Value     string `json:"value"`
	Error     string `json:"error"`
	ErrorCode string `json:"error_code,omitempty"`
}

var platformQueue = make(chan platformRequest, 16)
var platformReplies sync.Map
var platformSequence atomic.Uint64
var androidBluetoothState atomic.Value
var androidBLESessionState atomic.Value

func bluetoothRadioStatus() string { return bluetoothStatus() }

//export CrocEngineBLESessionState
func CrocEngineBLESessionState(state *C.char) {
	if state != nil {
		androidBLESessionState.Store(C.GoString(state))
	}
}

func platformCall(ctx context.Context, req platformRequest) (string, error) {
	req.ID = platformSequence.Add(1)
	reply := make(chan platformResponse, 1)
	platformReplies.Store(req.ID, reply)
	defer platformReplies.Delete(req.ID)
	select {
	case platformQueue <- req:
	case <-ctx.Done():
		return "", ctx.Err()
	}
	select {
	case response := <-reply:
		if response.Error != "" {
			if response.ErrorCode == "route_timeout" {
				return "", fmt.Errorf("%s: %w", response.Error, os.ErrDeadlineExceeded)
			}
			return "", errors.New(response.Error)
		}
		return response.Value, nil
	case <-ctx.Done():
		select {
		case platformQueue <- platformRequest{Operation: "cancel", ID: req.ID}:
		default:
		}
		return "", ctx.Err()
	}
}

//export CrocEnginePollPlatform
func CrocEnginePollPlatform() *C.char {
	select {
	case req := <-platformQueue:
		return output(req)
	default:
		return C.CString("null")
	}
}

//export CrocEngineReplyPlatform
func CrocEngineReplyPlatform(input *C.char) {
	var response platformResponse
	if input != nil && json.Unmarshal([]byte(C.GoString(input)), &response) == nil {
		if ch, ok := platformReplies.LoadAndDelete(response.ID); ok {
			ch.(chan platformResponse) <- response
		}
	}
}

//export CrocEngineBluetoothState
func CrocEngineBluetoothState(state *C.char) {
	if state != nil {
		androidBluetoothState.Store(C.GoString(state))
	}
}

//export CrocEngineObserveBLE
func CrocEngineObserveBLE(handle C.uint64_t, input *C.char) {
	var peer struct {
		Token, Name, Address string
		WiFiDirect           bool `json:"p2p"`
	}
	if input == nil || json.Unmarshal([]byte(C.GoString(input)), &peer) != nil {
		return
	}
	if r := runtimeFor(handle); r != nil {
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.discovery != nil {
			caps := discovery.CapFileSend | discovery.CapFileReceive | discovery.CapBLEBootstrap
			if peer.WiFiDirect {
				caps |= discovery.CapWiFiDirect
			}
			r.discovery.UpsertBLECandidate(peer.Token, peer.Name, peer.Address, caps)
		}
	}
}

//export CrocEngineTransferActive
func CrocEngineTransferActive(handle C.uint64_t) C.int {
	if e := instance(handle); e != nil && e.PlatformActive() {
		return 1
	}
	return 0
}

func bluetoothStatus() string {
	if value := androidBluetoothState.Load(); value != nil {
		return value.(string)
	}
	return "unavailable"
}

type androidListener struct {
	net.Listener
	directory, endpoint string
	once                sync.Once
}
type androidAddress string

func (a androidAddress) Network() string  { return "bluetooth" }
func (a androidAddress) String() string   { return string(a) }
func (l *androidListener) Addr() net.Addr { return androidAddress(l.endpoint) }

type androidConn struct{ net.Conn }

func (c androidConn) LocalAddr() net.Addr { return androidAddress(c.Conn.LocalAddr().String()) }
func (l *androidListener) Accept() (net.Conn, error) {
	conn, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return androidConn{conn}, nil
}
func (l *androidListener) Close() error {
	var err error
	l.once.Do(func() { err = l.Listener.Close(); os.RemoveAll(l.directory) })
	return err
}

func newAndroidListener() (l *androidListener, err error) {
	dir, err := os.MkdirTemp("", "cb-")
	if err != nil {
		return nil, err
	}
	listener, err := net.Listen("unix", filepath.Join(dir, "s"))
	if err != nil {
		os.RemoveAll(dir)
		return nil, err
	}
	return &androidListener{Listener: listener, directory: dir, endpoint: filepath.Join(dir, "s")}, nil
}
func dialAndroidStream(ctx context.Context, operation, address string) (net.Conn, error) {
	l, err := newAndroidListener()
	if err != nil {
		return nil, err
	}
	defer l.Close()
	stop := context.AfterFunc(ctx, func() { l.Close() })
	defer stop()
	if _, err = platformCall(ctx, platformRequest{Operation: operation, Endpoint: address, Path: l.endpoint}); err != nil {
		log.Printf("Nearby %s native setup failed: %v", operation, err)
		return nil, err
	}
	log.Printf("Nearby %s native setup ready; accepting local stream", operation)
	return l.Accept()
}

type androidNearby struct {
	listener *androidListener
	role     string
}

func (s *androidNearby) Status() string {
	if state := bluetoothStatus(); state != "available" {
		return state
	}
	if state, ok := androidBLESessionState.Load().(string); ok {
		return state
	}
	return "unavailable"
}
func (s *androidNearby) Close() error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, err := platformCall(ctx, platformRequest{Operation: "ble_stop"})
	s.listener.Close()
	return err
}
func startBluetoothNearby(e *engine.Engine, service *discovery.Service, name string) (bluetoothNearby, string) {
	state := bluetoothStatus()
	if state != "available" {
		return nil, state
	}
	l, err := newAndroidListener()
	if err != nil {
		return nil, "unavailable"
	}
	if err = e.AttachNearbyControl(l); err != nil {
		l.Close()
		return nil, "unavailable"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	status, err := platformCall(ctx, platformRequest{Operation: "ble_start", Path: l.endpoint, Token: service.DiscoveryToken(), Name: name})
	if err != nil {
		l.Close()
		return nil, "unavailable"
	}
	return &androidNearby{listener: l, role: status}, status
}
func dialBluetoothControl(endpoint string) func(context.Context) (net.Conn, error) {
	if endpoint == "" {
		return nil
	}
	return func(ctx context.Context) (net.Conn, error) { return dialAndroidStream(ctx, "gatt_dial", endpoint) }
}
