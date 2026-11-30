package nearby

import (
	"context"
	"errors"
	"io"
	"net"
	"syscall"
	"time"
)

const lanSetup = 3 * time.Second
const routeRequest = "route"

var ErrLANUnavailable = errors.New("Nearby LAN data connection is unavailable")

type DataListener func(context.Context, net.IP) (*net.TCPListener, error)

type lanOffer struct {
	Port       int  `json:"port"`
	AllowRelay bool `json:"allow_relay"`
}

func listenLAN(ctx context.Context, ip net.IP) (*net.TCPListener, error) {
	addr := &net.TCPAddr{IP: ip}
	l, err := (&net.ListenConfig{}).Listen(ctx, "tcp4", addr.String())
	if err != nil {
		return nil, err
	}
	return l.(*net.TCPListener), nil
}

// OpenLANReceiver opens a distinct LAN stream so that a failed data dial
// can fall back while the authenticated control session is still usable.
func (s *Session) OpenLANReceiver(ctx context.Context, identity Identity, allowRelay bool, listen DataListener) (*Session, bool, error) {
	if err := s.deadline(2*lanSetup + time.Second); err != nil {
		return nil, false, err
	}
	var senderAllowsRelay bool
	if err := s.Read("route_offer", routeRequest, &senderAllowsRelay); err != nil {
		return nil, false, err
	}
	routeCtx, cancel := context.WithTimeout(ctx, lanSetup)
	defer cancel()
	offer := lanOffer{AllowRelay: allowRelay && senderAllowsRelay}
	var listener *net.TCPListener
	if local, ok := s.conn.LocalAddr().(*net.TCPAddr); ok && local.IP.To4() != nil {
		if listen == nil {
			listen = listenLAN
		}
		if l, err := listen(routeCtx, local.IP); err == nil {
			listener = l
			defer listener.Close()
			offer.Port = listener.Addr().(*net.TCPAddr).Port
		}
	}
	if err := s.Send("lan_offer", routeRequest, offer); err != nil {
		return nil, false, err
	}

	var data *Session
	lanErr := ErrLANUnavailable
	if listener != nil {
		stop := context.AfterFunc(routeCtx, func() { _ = listener.Close() })
		defer stop()
		raw, err := listener.AcceptTCP()
		if err == nil {
			data, lanErr = s.bindData(ctx, routeCtx, raw, identity, false, "lan")
		} else if routeCtx.Err() == nil && !errors.Is(err, net.ErrClosed) {
			lanErr = err
		}
	}
	return s.finishLAN(data, lanErr, false, offer.AllowRelay)
}

func (s *Session) OpenLANSender(ctx context.Context, identity Identity, allowRelay bool) (*Session, bool, error) {
	if err := s.deadline(2*lanSetup + time.Second); err != nil {
		return nil, false, err
	}
	if err := s.Send("route_offer", routeRequest, allowRelay); err != nil {
		return nil, false, err
	}
	var offer lanOffer
	if err := s.Read("lan_offer", routeRequest, &offer); err != nil {
		return nil, false, err
	}
	if offer.Port < 0 || offer.Port > 65535 || offer.AllowRelay && !allowRelay {
		return nil, false, ErrAuthentication
	}
	routeCtx, cancel := context.WithTimeout(ctx, lanSetup)
	defer cancel()

	var data *Session
	lanErr := ErrLANUnavailable
	if remote, ok := s.conn.RemoteAddr().(*net.TCPAddr); ok && offer.Port != 0 {
		addr := &net.TCPAddr{IP: remote.IP, Port: offer.Port, Zone: remote.Zone}
		dialer := &net.Dialer{}
		if local, ok := s.conn.LocalAddr().(*net.TCPAddr); ok {
			dialer.LocalAddr = &net.TCPAddr{IP: local.IP}
		}
		raw, err := dialer.DialContext(routeCtx, "tcp4", addr.String())
		if err == nil {
			data, lanErr = s.bindData(ctx, routeCtx, raw, identity, true, "lan")
		}
	}
	return s.finishLAN(data, lanErr, true, offer.AllowRelay)
}

func (s *Session) bindData(ctx, routeCtx context.Context, raw net.Conn, identity Identity, client bool, route string) (*Session, error) {
	stop := context.AfterFunc(routeCtx, func() { _ = raw.Close() })
	defer stop()
	data, err := Open(ctx, raw, Options{
		ConnectionID: func() string {
			if len(s.secret) == 32 {
				return s.id
			}
			return ""
		}(), ConnectionKey: s.secret, CrocDirect: s.crocDirect, Identity: identity, Client: client, PinnedFingerprint: s.Peer.Fingerprint,
	})
	if err == nil {
		deadline, _ := routeCtx.Deadline()
		err = data.conn.SetDeadline(deadline)
	}
	if err == nil {
		var remoteBinding string
		binding := route + ":" + s.id
		err = data.exchange(client, "data_bind", binding, &remoteBinding)
		if err == nil && remoteBinding != binding {
			err = ErrAuthentication
		}
	}
	if err == nil && routeCtx.Err() == nil && stop() {
		return data, nil
	}
	if data != nil {
		_ = raw.Close()
		_ = data.Close()
	}
	if routeCtx.Err() != nil || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, syscall.ECONNRESET) || errors.Is(err, net.ErrClosed) {
		return nil, ErrLANUnavailable
	}
	return nil, ErrAuthentication
}

func (s *Session) finishLAN(data *Session, lanErr error, client, relayAllowed bool) (*Session, bool, error) {
	state := "ready"
	if errors.Is(lanErr, ErrLANUnavailable) {
		state = "unavailable"
	} else if lanErr != nil || data == nil {
		state = "invalid"
	}
	var other string
	if err := s.exchange(client, "lan_result", state, &other); err != nil {
		if data != nil {
			_ = data.Close()
		}
		return nil, false, err
	}
	if state == "ready" && other == "ready" {
		return data, false, nil
	}
	if data != nil {
		_ = data.Close()
	}
	if state == "invalid" || (other != "ready" && other != "unavailable") {
		return nil, false, ErrAuthentication
	}
	if relayAllowed {
		return nil, true, nil
	}
	return nil, false, ErrLANUnavailable
}

func (s *Session) SendRelayInvitation(code string) error {
	if err := s.deadline(15 * time.Second); err != nil {
		return err
	}
	return s.Send("croc_invitation", routeRequest, code)
}

func (s *Session) ReadRelayInvitation() (string, error) {
	if err := s.deadline(15 * time.Second); err != nil {
		return "", err
	}
	var code string
	err := s.Read("croc_invitation", routeRequest, &code)
	return code, err
}
