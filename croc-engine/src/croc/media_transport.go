package croc

import (
	"context"
	"errors"
	"net"
	"sync"
	"time"

	quic "github.com/quic-go/quic-go"
	"github.com/schollz/croc/v11/src/comm"
	"github.com/schollz/croc/v11/src/message"
	"github.com/schollz/croc/v11/src/pakekey"
	"github.com/schollz/croc/v11/src/quictransport"
)

const mediaQUICFeature = "screen-quic-datagram-v2"

var ErrUDPUnavailable = errors.New("Croc QUIC UDP transport unavailable")

func (c *Client) pakePurpose() string {
	if c.Options.DeviceSession {
		return pakekey.PurposeDevice
	}
	if c.Options.MediaSession {
		return pakekey.PurposeMedia
	}
	return pakekey.PurposeTransfer
}

// MediaConnection is a Croc client session. Authentication runs through the
// same processMessagePake/processMessagePakeConfirm used by Croc files.
// QUIC is a transport of this client, not a second Nearby media protocol.
type MediaConnection struct {
	Conn      *quic.Conn
	Feedback  *quic.Stream
	client    *Client
	bundle    *quictransport.Bundle
	listener  *quictransport.Listener
	stop      func() bool
	once      sync.Once
	controlMu sync.Mutex
}

func (m *MediaConnection) Close() {
	m.once.Do(func() {
		if m.stop != nil {
			m.stop()
		}
		m.bundle.Close()
		if m.listener != nil {
			m.listener.Close()
		}
		m.client.stop.Cancel()
		m.client.connection(0).Close()
	})
}
func MediaStopped(err error) bool { return quictransport.IsExpectedClose(err) }
func (m *MediaConnection) WatchControl() error {
	var one [1]byte
	_, err := m.client.connection(0).Connection().Read(one[:])
	return err
}

// OpenMedia takes ownership of a connected local Croc rendezvous socket.
// It never dials a relay or performs discovery. Session type is negotiated
// before any media payload; files keep their existing Croc wire protocol.
func (c *Client) OpenMedia(raw net.Conn) (result *MediaConnection, err error) {
	if !c.Options.MediaSession || !c.localQUIC() {
		raw.Close()
		return nil, errors.New("Croc media requires its local QUIC transport")
	}
	local, lok := raw.LocalAddr().(*net.TCPAddr)
	remote, rok := raw.RemoteAddr().(*net.TCPAddr)
	if !lok || !rok {
		raw.Close()
		return nil, ErrUDPUnavailable
	}
	go c.stop.done()
	c.setConnection(0, comm.New(raw))
	stop := context.AfterFunc(c.stop.ctx, func() { raw.Close() })
	defer func() {
		if err != nil {
			stop()
			raw.Close()
			c.stop.Cancel()
		}
	}()
	setup, cancel := context.WithTimeout(c.stop.ctx, 10*time.Second)
	defer cancel()
	deadline, _ := setup.Deadline()
	raw.SetDeadline(deadline)
	if err = c.authenticateSession(raw, deadline); err != nil {
		return nil, err
	}
	read := func(kind message.Type) (message.Message, error) {
		data, e := c.connection(0).ReceiveWithDeadlineLimit(deadline, 64<<10)
		if e != nil {
			return message.Message{}, e
		}
		m, e := message.DecodeWithLimit(c.Key, data, 64<<10)
		if e == nil && m.Type != kind {
			e = errors.New("unexpected Croc media negotiation message")
		}
		return m, e
	}
	var listener *quictransport.Listener
	var bundle *quictransport.Bundle
	defer func() {
		if err != nil {
			if bundle != nil {
				bundle.Close()
			}
			if listener != nil {
				listener.Close()
			}
		}
	}()
	if c.Options.IsSender {
		if err = message.Send(c.connection(0), c.Key, message.Message{Type: message.TypeMediaOffer, Message: MediaProfile}); err != nil {
			return nil, err
		}
		m, e := read(message.TypeMediaAccept)
		if e != nil {
			return nil, e
		}
		if m.Message != MediaProfile {
			return nil, errors.New("Croc screen offer declined")
		}
		m, e = read(message.TypeMediaTransport)
		if e != nil {
			return nil, e
		}
		bundle, err = quictransport.Dial(setup, m.Message, c.Key, remote.IP)
	} else {
		m, e := read(message.TypeMediaOffer)
		if e != nil {
			return nil, e
		}
		if m.Message != MediaProfile {
			return nil, errors.New("unsupported Croc screen profile")
		}
		if err = message.Send(c.connection(0), c.Key, message.Message{Type: message.TypeMediaAccept, Message: MediaProfile}); err != nil {
			return nil, err
		}
		listener, err = quictransport.Listen(c.stop.ctx, local.IP, c.Key, true)
		if err != nil {
			return nil, err
		}
		if err = message.Send(c.connection(0), c.Key, message.Message{Type: message.TypeMediaTransport, Message: listener.Offer()}); err != nil {
			return nil, err
		}
		bundle, err = listener.Accept(setup)
	}
	if err != nil {
		return nil, err
	}
	raw.SetDeadline(time.Time{})
	result = &MediaConnection{Conn: bundle.Conn, Feedback: bundle.Stream, client: c, bundle: bundle, listener: listener}
	result.stop = func() bool { return stop() }
	return result, nil
}

func (c *Client) authenticateSession(raw net.Conn, deadline time.Time) (err error) {
	if !c.Options.IsSender {
		c.pakeInitiator = append([]byte(nil), c.Pake.Bytes()...)
		c.pakeCurve = c.Options.Curve
		err = message.Send(c.connection(0), nil, message.Message{Type: message.TypePAKE, Version: pakekey.ProtocolVersion, Bytes: c.pakeInitiator, Bytes2: []byte(c.Options.Curve), Features: c.pakeFeatures()})
		if err != nil {
			return err
		}
	}
	for c.Key == nil {
		data, readErr := c.connection(0).ReceiveWithDeadlineLimit(deadline, 64<<10)
		if readErr != nil {
			return readErr
		}
		m, decodeErr := message.DecodeWithLimit(nil, data, 64<<10)
		if decodeErr != nil {
			return decodeErr
		}
		switch m.Type {
		case message.TypePAKE:
			err = c.processMessagePake(m, nil)
		case message.TypePAKEConfirm:
			err = c.processMessagePakeConfirm(m, nil)
		default:
			err = errors.New("invalid Croc media authentication message")
		}
		if err != nil {
			return err
		}
	}

	return nil
}
