//go:build windows

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/schollz/croc/v11/src/discovery"
	"github.com/schollz/croc/v11/src/engine"
)

const (
	winGattPayload  = 19
	winGattMaxFrame = 512

	winGattOpen byte = 1
	winGattData byte = 2
	winGattEnd  byte = 3
	winGattIdle byte = 4
)

type winBLELibrary struct {
	once        sync.Once
	dll         *syscall.LazyDLL
	probe       *syscall.LazyProc
	startScan   *syscall.LazyProc
	stopScan    *syscall.LazyProc
	startServer *syscall.LazyProc
	stopServer  *syscall.LazyProc
	dial        *syscall.LazyProc
	writeRX     *syscall.LazyProc
	readTX      *syscall.LazyProc
	closeClient *syscall.LazyProc
	wfdProbe    *syscall.LazyProc
	wfdStartAP  *syscall.LazyProc
	wfdStopAP   *syscall.LazyProc
	err         error
}

var winBLE winBLELibrary

func loadWinBLE() (*winBLELibrary, error) {
	winBLE.once.Do(func() {
		var candidates []string
		if env := os.Getenv("CROC_BLE_WINRT_DLL"); env != "" {
			candidates = append(candidates, env)
		}
		if exe, err := os.Executable(); err == nil {
			candidates = append(candidates, filepath.Join(filepath.Dir(exe), "croc_ble_winrt.dll"))
		}
		candidates = append(candidates, "croc_ble_winrt.dll")
		var lastErr error
		for _, path := range candidates {
			dll := syscall.NewLazyDLL(path)
			if err := dll.Load(); err == nil {
				winBLE.dll = dll
				winBLE.probe = dll.NewProc("CrocWinBLEProbe")
				winBLE.startScan = dll.NewProc("CrocWinBLEStartScan")
				winBLE.stopScan = dll.NewProc("CrocWinBLEStopScan")
				winBLE.startServer = dll.NewProc("CrocWinBLEStartServer")
				winBLE.stopServer = dll.NewProc("CrocWinBLEStopServer")
				winBLE.dial = dll.NewProc("CrocWinBLEDial")
				winBLE.writeRX = dll.NewProc("CrocWinBLEWriteRX")
				winBLE.readTX = dll.NewProc("CrocWinBLEReadTX")
				winBLE.closeClient = dll.NewProc("CrocWinBLECloseClient")
				winBLE.wfdProbe = dll.NewProc("CrocWinWFDProbeHost")
				winBLE.wfdStartAP = dll.NewProc("CrocWinWFDStartLegacyAP")
				winBLE.wfdStopAP = dll.NewProc("CrocWinWFDStopLegacyAP")
				return
			} else {
				lastErr = err
			}
		}
		if lastErr == nil {
			lastErr = errors.New("croc_ble_winrt.dll unavailable")
		}
		winBLE.err = lastErr
	})
	if winBLE.err != nil {
		return nil, winBLE.err
	}
	return &winBLE, nil
}

func bluetoothRadioStatus() string {
	lib, err := loadWinBLE()
	if err != nil {
		return "unavailable"
	}
	var buf [64]byte
	r1, _, _ := lib.probe.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if r1 == 0 {
		return "unavailable"
	}
	return string(buf[:r1])
}

func winGattFrameLimit(mtu uint16) int {
	if mtu < 23 {
		return winGattPayload + 1
	}
	limit := int(mtu) - 3
	if limit > winGattMaxFrame {
		return winGattMaxFrame
	}
	return limit
}

type winGattAddr string

func (a winGattAddr) Network() string { return "ble" }
func (a winGattAddr) String() string  { return string(a) }

type winServerConn struct {
	peerID     string
	frameSize  int
	stream     net.Conn
	wire       net.Conn
	incoming   chan []byte
	outgoing   chan []byte
	wireClosed chan struct{}
	done       chan struct{}
	sendOnce   sync.Once
	closeOnce  sync.Once
}

func newWinServerConn(peerID string, frameSize int) *winServerConn {
	stream, wire := net.Pipe()
	c := &winServerConn{
		peerID:     peerID,
		frameSize:  frameSize,
		stream:     stream,
		wire:       wire,
		incoming:   make(chan []byte, 16),
		outgoing:   make(chan []byte, 16),
		wireClosed: make(chan struct{}),
		done:       make(chan struct{}),
	}
	go c.feed()
	go c.drain()
	return c
}

func (c *winServerConn) feed() {
	for {
		select {
		case <-c.done:
			return
		case payload := <-c.incoming:
			if _, err := c.wire.Write(payload); err != nil {
				return
			}
		}
	}
}

func (c *winServerConn) drain() {
	defer c.sendOnce.Do(func() { close(c.wireClosed) })
	for {
		pkt := make([]byte, c.frameSize)
		n, err := c.wire.Read(pkt[1:])
		if n > 0 {
			pkt[0] = winGattData
			select {
			case c.outgoing <- pkt[:n+1]:
			case <-c.done:
				return
			}
		}
		if err != nil {
			return
		}
	}
}

func (c *winServerConn) put(pdu []byte) bool {
	select {
	case <-c.done:
		return false
	default:
	}
	cp := append([]byte(nil), pdu...)
	select {
	case c.incoming <- cp:
		return true
	default:
		return false
	}
}

func (c *winServerConn) pull() []byte {
	select {
	case pkt := <-c.outgoing:
		return pkt
	default:
	}
	select {
	case <-c.wireClosed:
		select {
		case pkt := <-c.outgoing:
			return pkt
		default:
			return []byte{winGattEnd}
		}
	default:
		return []byte{winGattIdle}
	}
}

func (c *winServerConn) close() {
	c.closeOnce.Do(func() {
		close(c.done)
		_ = c.wire.Close()
		_ = c.stream.Close()
	})
}

// winBLEServerListener implements net.Listener for engine.AttachNearbyControl.
type winBLEServerListener struct {
	mu       sync.Mutex
	active   *winServerConn
	incoming chan net.Conn
	done     chan struct{}
	once     sync.Once
}

func newWinBLEServerListener() *winBLEServerListener {
	return &winBLEServerListener{
		incoming: make(chan net.Conn, 4),
		done:     make(chan struct{}),
	}
}

func (l *winBLEServerListener) Accept() (net.Conn, error) {
	select {
	case conn := <-l.incoming:
		return conn, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}

func (l *winBLEServerListener) Close() error {
	l.once.Do(func() {
		close(l.done)
		l.mu.Lock()
		if l.active != nil {
			l.active.close()
			l.active = nil
		}
		l.mu.Unlock()
	})
	return nil
}

func (l *winBLEServerListener) Addr() net.Addr { return winGattAddr("winble-server") }

func (l *winBLEServerListener) handleRx(peerID string, data []byte, maxPDU uint16) int {
	if len(data) == 0 || len(data) > winGattMaxFrame {
		return 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	select {
	case <-l.done:
		return 0
	default:
	}
	switch data[0] {
	case winGattOpen:
		frameSize := winGattPayload + 1
		if len(data) == 3 {
			req := int(data[1]) | int(data[2])<<8
			limit := winGattFrameLimit(maxPDU)
			if req < winGattPayload+1 || req > winGattMaxFrame {
				return 0
			}
			frameSize = min(req, limit)
		} else if len(data) != 1 {
			return 0
		}
		if l.active != nil {
			l.active.close()
		}
		conn := newWinServerConn(peerID, frameSize)
		l.active = conn
		select {
		case l.incoming <- conn.stream:
			return 1
		default:
			conn.close()
			l.active = nil
			return 0
		}
	case winGattData:
		if len(data) <= 1 || l.active == nil || l.active.peerID != peerID {
			return 0
		}
		if l.active.put(data[1:]) {
			return 1
		}
		return 0
	case winGattEnd:
		if len(data) != 1 {
			return 0
		}
		if l.active != nil && l.active.peerID == peerID {
			l.active.close()
			l.active = nil
		}
		return 1
	default:
		return 0
	}
}

func (l *winBLEServerListener) handleTx(peerID string) []byte {
	l.mu.Lock()
	conn := l.active
	l.mu.Unlock()
	if conn == nil || conn.peerID != peerID {
		return []byte{winGattEnd}
	}
	return conn.pull()
}

var (
	winBLEActiveMu      sync.Mutex
	winBLEActiveService *discovery.Service
	winBLEActiveServer  *winBLEServerListener

	winBLEScanCB = syscall.NewCallback(func(btAddr uintptr, addrType uintptr, dataPtr uintptr, dataLen uintptr, namePtr uintptr, _ uintptr) uintptr {
		if dataPtr == 0 || dataLen == 0 || dataLen > 64 {
			return 0
		}
		raw := unsafe.Slice((*byte)(unsafe.Pointer(dataPtr)), int(dataLen))
		token, wifiDirect, err := discovery.DecodeBLEAdvertisement(raw)
		if err != nil {
			return 0
		}
		localName := ""
		if namePtr != 0 {
			localName = cStringToGo(namePtr, 128)
		}
		winBLEActiveMu.Lock()
		svc := winBLEActiveService
		winBLEActiveMu.Unlock()
		if svc != nil {
			caps := discovery.CapFileSend | discovery.CapFileReceive | discovery.CapBLEBootstrap
			if wifiDirect {
				caps |= discovery.CapWiFiDirect
			}
			endpoint := fmt.Sprintf("winble:%012x:%d", uint64(btAddr), int(addrType))
			svc.UpsertBLECandidate(token, localName, endpoint, caps)
		}
		return 0
	})

	winBLERxCB = syscall.NewCallback(func(peerPtr uintptr, dataPtr uintptr, dataLen uintptr, maxPDU uintptr, _ uintptr) uintptr {
		if peerPtr == 0 || dataPtr == 0 || dataLen == 0 || dataLen > winGattMaxFrame {
			return 0
		}
		peerID := cStringToGo(peerPtr, 256)
		data := unsafe.Slice((*byte)(unsafe.Pointer(dataPtr)), int(dataLen))
		winBLEActiveMu.Lock()
		srv := winBLEActiveServer
		winBLEActiveMu.Unlock()
		if srv == nil {
			return 0
		}
		return uintptr(srv.handleRx(peerID, data, uint16(maxPDU)))
	})

	winBLETxCB = syscall.NewCallback(func(peerPtr uintptr, outPtr uintptr, outCap uintptr, _ uintptr) uintptr {
		if peerPtr == 0 || outPtr == 0 || outCap == 0 {
			return 0
		}
		peerID := cStringToGo(peerPtr, 256)
		winBLEActiveMu.Lock()
		srv := winBLEActiveServer
		winBLEActiveMu.Unlock()
		if srv == nil {
			return 0
		}
		frame := srv.handleTx(peerID)
		if len(frame) == 0 || len(frame) > int(outCap) {
			return 0
		}
		dst := unsafe.Slice((*byte)(unsafe.Pointer(outPtr)), int(outCap))
		copy(dst, frame)
		return uintptr(len(frame))
	})
)

func cStringToGo(ptr uintptr, maxLen int) string {
	if ptr == 0 || maxLen <= 0 {
		return ""
	}
	b := unsafe.Slice((*byte)(unsafe.Pointer(ptr)), maxLen)
	for i, c := range b {
		if c == 0 {
			return string(b[:i])
		}
	}
	return string(b)
}

type windowsBluetoothNearby struct {
	lib         *winBLELibrary
	server      *winBLEServerListener
	advertising bool
	scanning    bool
	once        sync.Once
}

func (w *windowsBluetoothNearby) Status() string {
	switch {
	case w.advertising && w.scanning:
		return "available"
	case w.advertising:
		return "advertise_only"
	case w.scanning:
		return "scan_only"
	default:
		return "unavailable"
	}
}

func (w *windowsBluetoothNearby) Close() error {
	w.once.Do(func() {
		winBLEActiveMu.Lock()
		winBLEActiveService = nil
		winBLEActiveServer = nil
		winBLEActiveMu.Unlock()
		if w.scanning {
			_, _, _ = w.lib.stopScan.Call()
		}
		if w.advertising {
			_, _, _ = w.lib.stopServer.Call()
		}
		if w.server != nil {
			_ = w.server.Close()
		}
	})
	return nil
}

func startBluetoothNearby(e *engine.Engine, service *discovery.Service, name string) (bluetoothNearby, string) {
	lib, err := loadWinBLE()
	if err != nil {
		return nil, "unavailable"
	}
	probeStatus := bluetoothRadioStatus()
	if probeStatus == "radio_off" || probeStatus == "unsupported" || probeStatus == "unavailable" {
		return nil, probeStatus
	}

	wifiOK := supportsWiFiDirect(wifiDirectStatus())
	beacon, err := discovery.EncodeBLEAdvertisement(service.DiscoveryToken(), wifiOK)
	if err != nil {
		return nil, "unavailable"
	}
	metaJSON, _ := json.Marshal(struct {
		Token      string `json:"token"`
		Name       string `json:"name"`
		WiFiDirect bool   `json:"p2p,omitempty"`
		FrameSize  int    `json:"gatt_frame,omitempty"`
	}{service.DiscoveryToken(), name, wifiOK, winGattMaxFrame})
	metaBytes := append(metaJSON, 0)

	srv := newWinBLEServerListener()
	winBLEActiveMu.Lock()
	winBLEActiveService = service
	winBLEActiveServer = srv
	winBLEActiveMu.Unlock()

	advertising := false
	if probeStatus == "available" {
		r1, _, _ := lib.startServer.Call(
			uintptr(unsafe.Pointer(&beacon[0])),
			uintptr(len(beacon)),
			uintptr(unsafe.Pointer(&metaBytes[0])),
			winBLERxCB,
			winBLETxCB,
			0,
		)
		if int32(r1) == 0 {
			if err := e.AttachNearbyControl(srv); err == nil {
				advertising = true
			} else {
				_, _, _ = lib.stopServer.Call()
				_ = srv.Close()
			}
		} else {
			_ = srv.Close()
		}
	}

	scanning := false
	rScan, _, _ := lib.startScan.Call(winBLEScanCB, 0)
	if int32(rScan) == 0 {
		scanning = true
	}

	if !advertising && !scanning {
		winBLEActiveMu.Lock()
		winBLEActiveService = nil
		winBLEActiveServer = nil
		winBLEActiveMu.Unlock()
		return nil, "unavailable"
	}
	session := &windowsBluetoothNearby{
		lib:         lib,
		server:      srv,
		advertising: advertising,
		scanning:    scanning,
	}
	return session, session.Status()
}

func dialBluetoothControl(endpoint string) func(context.Context) (net.Conn, error) {
	if !strings.HasPrefix(endpoint, "winble:") {
		return nil
	}
	parts := strings.Split(strings.TrimPrefix(endpoint, "winble:"), ":")
	btAddr, err := strconv.ParseUint(parts[0], 16, 64)
	if err != nil {
		return nil
	}
	addrType := 1 // Default to Random (Android BLE RPA) if unspecified
	if len(parts) >= 2 {
		if parsed, parseErr := strconv.Atoi(parts[1]); parseErr == nil {
			addrType = parsed
		}
	}
	return func(ctx context.Context) (net.Conn, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		lib, err := loadWinBLE()
		if err != nil {
			return nil, err
		}
		var mtu uint16 = 23
		var errBuf [256]byte
		clientHandle, _, _ := lib.dial.Call(
			uintptr(btAddr),
			uintptr(addrType),
			uintptr(unsafe.Pointer(&mtu)),
			uintptr(unsafe.Pointer(&errBuf[0])),
			uintptr(len(errBuf)),
		)
		if clientHandle == 0 {
			detail := cStringToGo(uintptr(unsafe.Pointer(&errBuf[0])), len(errBuf))
			if detail != "" {
				return nil, errors.New("Windows WinRT BLE dial failed: " + detail)
			}
			return nil, errors.New("Windows WinRT BLE dial failed")
		}
		frameSize := winGattFrameLimit(mtu)
		var openPkt []byte
		if frameSize > winGattPayload+1 {
			openPkt = []byte{winGattOpen, byte(frameSize), byte(frameSize >> 8)}
		} else {
			openPkt = []byte{winGattOpen}
		}
		if r1, _, _ := lib.writeRX.Call(clientHandle, uintptr(unsafe.Pointer(&openPkt[0])), uintptr(len(openPkt))); int32(r1) != 0 {
			_, _, _ = lib.closeClient.Call(clientHandle)
			return nil, errors.New("Windows WinRT BLE OPEN write failed")
		}

		stream, wire := net.Pipe()
		done := make(chan struct{})
		var closeOnce sync.Once
		closeAll := func() {
			closeOnce.Do(func() {
				close(done)
				_ = wire.Close()
				_ = stream.Close()
				// Close WinRT BLE handle asynchronously so slow OS cleanup never stalls the transfer worker.
				go func() {
					endPkt := []byte{winGattEnd}
					_, _, _ = lib.writeRX.Call(clientHandle, uintptr(unsafe.Pointer(&endPkt[0])), 1)
					_, _, _ = lib.closeClient.Call(clientHandle)
				}()
			})
		}

		// Outgoing pump: wire -> RX Write
		go func() {
			defer closeAll()
			buf := make([]byte, frameSize)
			for {
				n, readErr := wire.Read(buf[1:])
				if n > 0 {
					buf[0] = winGattData
					if r1, _, _ := lib.writeRX.Call(clientHandle, uintptr(unsafe.Pointer(&buf[0])), uintptr(n+1)); int32(r1) != 0 {
						return
					}
				}
				if readErr != nil {
					return
				}
			}
		}()

		// Incoming pump: TX Read -> wire
		go func() {
			defer closeAll()
			var rxBuf [winGattMaxFrame]byte
			for {
				select {
				case <-done:
					return
				default:
				}
				var outLen int32
				r1, _, _ := lib.readTX.Call(clientHandle, uintptr(unsafe.Pointer(&rxBuf[0])), uintptr(len(rxBuf)), uintptr(unsafe.Pointer(&outLen)))
				if int32(r1) != 0 || outLen <= 0 {
					return
				}
				switch rxBuf[0] {
				case winGattData:
					if outLen > 1 {
						if _, err := wire.Write(rxBuf[1:outLen]); err != nil {
							return
						}
					}
				case winGattIdle:
					time.Sleep(15 * time.Millisecond)
				case winGattEnd:
					return
				default:
					return
				}
			}
		}()

		return &winClientConn{Conn: stream, onClose: closeAll}, nil
	}
}

type winClientConn struct {
	net.Conn
	onClose func()
}

func (c *winClientConn) Close() error {
	c.onClose()
	return nil
}

var _ io.Closer = (*windowsBluetoothNearby)(nil)
