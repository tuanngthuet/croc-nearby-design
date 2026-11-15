package croc

import (
	"context"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"sync"
	"time"

	"github.com/schollz/croc/v11/src/codephrase"
	"github.com/schollz/croc/v11/src/comm"
	"github.com/schollz/croc/v11/src/crypt"
)

const deviceSessionFeature = "device-pake-session-v1"
const deviceRecordLimit = 32 << 10

// Record framing must preserve deadlines owned by the caller.
type deviceRecordConn struct{ net.Conn }

func (deviceRecordConn) SetDeadline(time.Time) error     { return nil }
func (deviceRecordConn) SetReadDeadline(time.Time) error { return nil }

// OpenDeviceSession uses Croc's existing PAKE and mutual key-confirmation
// state machine. The password never travels on raw. No relay or UDP is opened.
func OpenDeviceSession(ctx context.Context, raw net.Conn, code string, client bool) (*DeviceSession, error) {
	parts, err := codephrase.Parse(code)
	if err != nil || parts.Format != codephrase.FormatThreeWord {
		raw.Close()
		return nil, errors.New("enter the three-word Croc code shown on the other device")
	}
	c, err := New(Options{SharedSecret: code, IsSender: client, Curve: "p256", DeviceSession: true, LocalNetwork: true, DisableLocal: true, DisableClipboard: true, HideSendInstructions: true})
	if err != nil {
		raw.Close()
		return nil, err
	}
	c.setConnection(0, comm.New(raw))
	stop := context.AfterFunc(ctx, func() { raw.Close() })
	defer stop()
	deadline := time.Now().Add(45 * time.Second)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	raw.SetDeadline(deadline)
	if err = c.authenticateSession(raw, deadline); err != nil {
		raw.Close()
		return nil, errors.New("Croc PAKE verification failed: code mismatch or interrupted connection")
	}
	// The confirmed PAKE key is retained by this device session; new streams
	// derive separate directional traffic keys with fresh connection context.
	master := append([]byte(nil), c.Key...)
	clear(c.Key)
	raw.SetDeadline(time.Time{})
	defer clear(master)
	return ResumeDeviceSession(raw, master, "initial-device-session", client)
}

// DeviceSession carries Croc AES-GCM records on TCP/GATT. Each direction has
// a distinct derived key and monotonically checked record number. Framing and
// encryption reuse Croc comm and crypt; PAKE is never reimplemented here.
type DeviceSession struct {
	net.Conn
	wire                *comm.Comm
	master              []byte
	send, receive       cipher.AEAD
	writeMu, readMu     sync.Mutex
	sendSeq, receiveSeq uint64
	pending             []byte
	closeOnce           sync.Once
}

func deviceKey(master []byte, label string) []byte {
	m := hmac.New(sha256.New, master)
	m.Write([]byte("croc/device-session/v1/" + label))
	return m.Sum(nil)
}
func ResumeDeviceSession(raw net.Conn, master []byte, binding string, client bool) (*DeviceSession, error) {
	if len(master) != 32 {
		raw.Close()
		return nil, errors.New("invalid Croc device session key")
	}
	send, receive := "client", "server"
	if !client {
		send, receive = receive, send
	}
	a, err := crypt.NewAESGCM(deviceKey(master, binding+"/"+send))
	if err != nil {
		raw.Close()
		return nil, err
	}
	b, err := crypt.NewAESGCM(deviceKey(master, binding+"/"+receive))
	if err != nil {
		raw.Close()
		return nil, err
	}
	return &DeviceSession{Conn: raw, wire: comm.New(deviceRecordConn{raw}), master: append([]byte(nil), master...), send: a, receive: b}, nil
}
func (s *DeviceSession) ExportKey(label string) []byte {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return deviceKey(s.master, "export/"+label)
}
func (s *DeviceSession) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	s.readMu.Lock()
	defer s.readMu.Unlock()
	if len(s.pending) == 0 {
		packet, err := s.wire.ReceiveWithDeadlineLimit(time.Time{}, deviceRecordLimit+64)
		if err != nil {
			return 0, err
		}
		raw, err := crypt.DecryptAEAD(packet, s.receive)
		if err != nil {
			s.Conn.Close()
			return 0, errors.New("Croc encrypted device record authentication failed")
		}
		if len(raw) <= 8 || binary.BigEndian.Uint64(raw[:8]) != s.receiveSeq {
			s.Conn.Close()
			return 0, errors.New("Croc device record replay or ordering violation")
		}
		s.receiveSeq++
		s.pending = raw[8:]
	}
	n := copy(p, s.pending)
	s.pending = s.pending[n:]
	return n, nil
}
func (s *DeviceSession) Write(p []byte) (int, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	total := 0
	for len(p) > 0 {
		n := min(len(p), deviceRecordLimit)
		if s.sendSeq == ^uint64(0) {
			s.Conn.Close()
			return total, errors.New("Croc device session record limit reached")
		}
		raw := binary.BigEndian.AppendUint64(nil, s.sendSeq)
		raw = append(raw, p[:n]...)
		packet, err := crypt.EncryptAEAD(raw, s.send)
		if err != nil {
			return total, err
		}
		if err = s.wire.Send(packet); err != nil {
			return total, err
		}
		s.sendSeq++
		total += n
		p = p[n:]
	}
	return total, nil
}
func (s *DeviceSession) Close() error {
	err := s.Conn.Close()
	s.closeOnce.Do(func() {
		s.writeMu.Lock()
		s.readMu.Lock()
		clear(s.master)
		clear(s.pending)
		s.pending = nil
		s.readMu.Unlock()
		s.writeMu.Unlock()
	})
	return err
}

var _ net.Conn = (*DeviceSession)(nil)
var _ io.ReadWriteCloser = (*DeviceSession)(nil)
