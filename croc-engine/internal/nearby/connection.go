package nearby

import (
	"context"
	"crypto/rand"
	"net"
	"time"
)

// ConnectionRequest grants a device session, before any content is selected.
// Fields travel on the selected control stream; native Croc file setup is plain.
type ConnectionRequest struct {
	PreferWiFiDirect bool `json:"prefer_wifi_direct,omitempty"`
}

func (s *Session) SocketIPs() (local, remote net.IP) {
	l, lok := s.conn.LocalAddr().(*net.TCPAddr)
	r, rok := s.conn.RemoteAddr().(*net.TCPAddr)
	if lok && rok {
		return l.IP, r.IP
	}
	return nil, nil
}

func (s *Session) RequestConnection(request ConnectionRequest) error {
	if !s.SupportsConnection {
		return ErrConnectionUnsupported
	}
	if err := s.deadline(90 * time.Second); err != nil {
		return err
	}
	if err := s.Send("connection_request", "connect", request); err != nil {
		return err
	}
	var accepted bool
	if err := s.Read("connection_decision", "connect", &accepted); err != nil {
		return err
	}
	if !accepted {
		return ErrRejected
	}
	return nil
}

func (s *Session) AcceptConnection(ctx context.Context, decide func(context.Context) (bool, error)) (ConnectionRequest, error) {
	var request ConnectionRequest
	if err := s.deadline(90 * time.Second); err != nil {
		return request, err
	}
	if err := s.Read("connection_request", "connect", &request); err != nil {
		return request, err
	}
	// A consent prompt must not keep the receiver busy indefinitely after the
	// initiator has stopped waiting. Socket deadlines do not cancel UI prompts.
	decision, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	allowed, err := decide(decision)
	if err != nil {
		return request, err
	}
	if err := s.Send("connection_decision", "connect", allowed); err != nil {
		return request, err
	}
	if !allowed {
		return request, ErrRejected
	}
	return request, nil
}

// ConnectionEndpoint uses the connected socket's address, never an IP
// advertised by an untrusted discovery packet or supplied by the peer.
func (s *Session) ConnectionEndpoint(client bool, localPort int) (local net.IP, remote *net.TCPAddr, err error) {
	var peerPort int
	if err = s.deadline(15 * time.Second); err != nil {
		return
	}
	if err = s.exchange(client, "connection_endpoint", localPort, &peerPort); err != nil {
		return
	}
	l, lok := s.conn.LocalAddr().(*net.TCPAddr)
	r, rok := s.conn.RemoteAddr().(*net.TCPAddr)
	if !lok || !rok || directIP(l.IP.String()) == nil || directIP(r.IP.String()) == nil || peerPort < 1 || peerPort > 65535 {
		err = ErrAuthentication
		return
	}
	return l.IP, &net.TCPAddr{IP: r.IP, Port: peerPort}, nil
}

func (s *Session) ConnectionPulse(client, busy bool) (remoteBusy bool, err error) {
	if err = s.deadline(15 * time.Second); err != nil {
		return
	}
	err = s.exchange(client, "connection_pulse", busy, &remoteBusy)
	return
}

// ConnectionMediaKey is scoped to this accepted device connection only.
func (s *Session) ConnectionMediaKey(client bool) ([]byte, error) {
	if len(s.secret) == 32 {
		return append([]byte(nil), s.secret...), nil
	}
	var local [32]byte
	if _, err := rand.Read(local[:]); err != nil {
		return nil, err
	}
	var remote []byte
	if err := s.exchange(client, "connection_media_key", local[:], &remote); err != nil {
		return nil, err
	}
	if len(remote) != 32 {
		return nil, ErrAuthentication
	}
	for i := range local {
		local[i] ^= remote[i]
	}
	return local[:], nil
}
