package mcs

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"sync"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/cpz/firebase_recv/internal/pb"
)

// Selective-ack carries id 12; stream-ack is 13. These match the extension ids
// the server expects in an outbound IqStanza.
const (
	SelectiveAckExtensionID = 12
	StreamAckExtensionID    = 13
)

// Dial opens TLS to the given host:port with default certificate verification.
func Dial(ctx context.Context, addr string) (net.Conn, error) {
	d := &tls.Dialer{Config: &tls.Config{MinVersion: tls.VersionTLS12}}
	return d.DialContext(ctx, "tcp", addr)
}

type Conn struct {
	conn net.Conn
	w    *Writer
	r    *Reader
}

func newConn(c net.Conn) *Conn {
	return &Conn{conn: c, w: NewWriter(c), r: NewReader(bufio.NewReader(c))}
}

// NewConn wraps an already-dialed connection so the caller can drive login and
// the read loop over it.
func NewConn(c net.Conn) *Conn { return newConn(c) }

// Close drops the underlying connection.
func (c *Conn) Close() error { return c.conn.Close() }

// Login sends the LoginRequest as the first packet (with the version byte) and
// waits for a LoginResponse. A nil return means logged in.
func (c *Conn) Login(lr *pb.LoginRequest) error {
	if err := c.w.WriteStanza(TagLoginRequest, lr); err != nil {
		return err
	}
	if _, err := c.r.ReadVersion(); err != nil {
		return err
	}
	tag, payload, err := c.r.ReadStanza()
	if err != nil {
		return err
	}
	if tag != TagLoginResponse {
		return fmt.Errorf("mcs: expected LoginResponse, got tag %d", tag)
	}
	var resp pb.LoginResponse
	if err := proto.Unmarshal(payload, &resp); err != nil {
		return err
	}
	if resp.Error != nil {
		return fmt.Errorf("mcs: login error: %v", resp.GetError())
	}
	return nil
}

type Handlers struct {
	OnData func(persistentID string, appData map[string]string, rawData []byte) error
	Log    *slog.Logger
}

type RunParams struct {
	ClientHeartbeatMS       int           // if >0, send a ping when idle this long
	AckTimeout              time.Duration // if a sent ping is not acked within this, reset
	MonitorInterval         time.Duration // monitor tick
	SelectiveAck            bool          // send selective-acks for delivered data messages
	AbortOnSequentialErrors int           // default 3 when <=0; consecutive OnData failures that force a reset
	SeenPersistentIDs       []string      // seed the dedup set (already-known ids)
}

// runState holds everything the read loop and the monitor both touch. The
// writer lives here too: only one goroutine may hold mu when it writes, so the
// two never interleave bytes on the wire.
type runState struct {
	mu                sync.Mutex
	w                 *Writer
	inputStreamID     int32
	lastStreamIDAcked int32
	lastInbound       time.Time
	awaitingAck       bool
	ackDeadline       time.Time
}

// noteInbound bumps the input stream id and records liveness. Called once per
// inbound stanza, right after a successful read, before dispatch.
func (s *runState) noteInbound() {
	s.mu.Lock()
	s.inputStreamID++
	s.lastInbound = time.Now()
	s.awaitingAck = false
	s.mu.Unlock()
}

// stamp fills last_stream_id_received only when a new id is available, then
// advances the acked watermark. Cumulative: one id stands in for every id up to
// it. Must be called with mu held.
func (s *runState) stamp() *int32 {
	if s.inputStreamID > s.lastStreamIDAcked {
		id := s.inputStreamID
		s.lastStreamIDAcked = id
		return proto.Int32(id)
	}
	return nil
}

func (s *runState) sendAck() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.w.WriteStanza(TagHeartbeatAck, &pb.HeartbeatAck{LastStreamIdReceived: s.stamp()})
}

// sendPingAndArm writes a heartbeat ping and arms the ack deadline under the
// same lock. Doing both atomically means an ack that the read loop processes
// right after the write cannot slip in before the arm and leave a stale
// deadline pointing at an ack that already arrived.
func (s *runState) sendPingAndArm(timeout time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.w.WriteStanza(TagHeartbeatPing, &pb.HeartbeatPing{LastStreamIdReceived: s.stamp()}); err != nil {
		return err
	}
	s.awaitingAck = true
	s.ackDeadline = time.Now().Add(timeout)
	return nil
}

func (s *runState) sendIq(iq *pb.IqStanza) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.w.WriteStanza(TagIqStanza, iq)
}

func isDeletedMessages(d *pb.DataMessageStanza) bool {
	for _, kv := range d.GetAppData() {
		if kv.GetKey() == "message_type" && kv.GetValue() == "deleted_messages" {
			return true
		}
	}
	return false
}

// Run drives the read loop and a heartbeat monitor until ctx is cancelled (clean
// stop, returns nil) or a reset condition fires (returns that error). Both
// goroutines are joined before Run returns.
func (c *Conn) Run(ctx context.Context, h Handlers, p RunParams) error {
	abortAt := p.AbortOnSequentialErrors
	if abortAt <= 0 {
		abortAt = 3
	}

	seen := make(map[string]struct{}, len(p.SeenPersistentIDs))
	for _, id := range p.SeenPersistentIDs {
		seen[id] = struct{}{}
	}

	// The LoginResponse was already read in Login; the server counts it as the
	// first inbound stanza of the stream, so the input stream id starts at 1.
	// Seeding it here keeps the cumulative last_stream_id_received ack aligned
	// with the server instead of trailing by one.
	st := &runState{w: c.w, lastInbound: time.Now(), inputStreamID: 1}

	// First error wins. Buffered so a goroutine never blocks handing it off.
	resetErr := make(chan error, 2)
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	var wg sync.WaitGroup
	wg.Add(2)

	go func() {
		defer wg.Done()
		c.readLoop(runCtx, h, p, st, seen, abortAt, resetErr)
	}()
	go func() {
		defer wg.Done()
		c.monitor(runCtx, p, st, resetErr)
	}()

	var err error
	select {
	case <-ctx.Done():
		err = nil
	case err = <-resetErr:
	}

	// Unblock a read parked in ReadStanza and stop the monitor, then join.
	cancel()
	_ = c.conn.Close()
	wg.Wait()
	return err
}

func (c *Conn) readLoop(ctx context.Context, h Handlers, p RunParams, st *runState, seen map[string]struct{}, abortAt int, resetErr chan<- error) {
	var notifyErrors int
	for {
		tag, payload, err := c.r.ReadStanza()
		if err != nil {
			select {
			case <-ctx.Done(): // clean stop closed the conn under us
			default:
				resetErr <- err
			}
			return
		}
		st.noteInbound()

		switch tag {
		case TagHeartbeatPing:
			if err := st.sendAck(); err != nil {
				resetErr <- err
				return
			}
		case TagHeartbeatAck:
			// liveness already recorded by noteInbound
		case TagLoginResponse:
			// only meaningful at handshake; ignore mid-stream
		case TagDataMessageStanza:
			var dm pb.DataMessageStanza
			if err := proto.Unmarshal(payload, &dm); err != nil {
				resetErr <- err
				return
			}
			pid := dm.GetPersistentId()
			if _, dup := seen[pid]; dup {
				// already handled this session: ack again so the server stops
				// resending, but do not deliver it a second time
				if p.SelectiveAck {
					if err := c.selectiveAck(st, pid); err != nil {
						resetErr <- err
						return
					}
				}
				continue
			}

			if isDeletedMessages(&dm) {
				// control message: no payload, no callback. Mark handled and
				// ack so the server stops resending it.
				seen[pid] = struct{}{}
				if p.SelectiveAck {
					if err := c.selectiveAck(st, pid); err != nil {
						resetErr <- err
						return
					}
				}
				continue
			}

			appData := make(map[string]string, len(dm.GetAppData()))
			for _, kv := range dm.GetAppData() {
				appData[kv.GetKey()] = kv.GetValue()
			}
			if h.OnData != nil {
				if err := h.OnData(pid, appData, dm.GetRawData()); err != nil {
					notifyErrors++
					if h.Log != nil {
						h.Log.Warn("mcs: message handler error", "err", err, "count", notifyErrors)
					}
					if notifyErrors >= abortAt {
						resetErr <- fmt.Errorf("mcs: aborting after %d sequential handler errors: %w", notifyErrors, err)
						return
					}
					// leave it unmarked and unacked so the server can redeliver
					continue
				}
				notifyErrors = 0
			}
			seen[pid] = struct{}{}
			if p.SelectiveAck {
				if err := c.selectiveAck(st, pid); err != nil {
					resetErr <- err
					return
				}
			}
		case TagClose:
			resetErr <- errors.New("mcs: server sent Close")
			return
		case TagStreamErrorStanza:
			resetErr <- errors.New("mcs: stream error stanza")
			return
		default:
			if h.Log != nil {
				h.Log.Debug("mcs: skipping unknown tag", "tag", tag)
			}
		}
	}
}

func (c *Conn) selectiveAck(st *runState, pid string) error {
	iq, err := buildSelectiveAck(pid)
	if err != nil {
		return err
	}
	return st.sendIq(iq)
}

func (c *Conn) monitor(ctx context.Context, p RunParams, st *runState, resetErr chan<- error) {
	interval := p.MonitorInterval
	if interval <= 0 {
		interval = time.Second
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}

		st.mu.Lock()
		now := time.Now()
		if st.awaitingAck && now.After(st.ackDeadline) {
			st.mu.Unlock()
			resetErr <- errors.New("mcs: heartbeat ack timed out")
			return
		}
		idleHeartbeat := p.ClientHeartbeatMS > 0 &&
			!st.awaitingAck &&
			now.Sub(st.lastInbound) > time.Duration(p.ClientHeartbeatMS)*time.Millisecond
		st.mu.Unlock()

		if idleHeartbeat {
			if err := st.sendPingAndArm(p.AckTimeout); err != nil {
				resetErr <- err
				return
			}
		}
	}
}

func buildSelectiveAck(pid string) (*pb.IqStanza, error) {
	sa := &pb.SelectiveAck{Id: []string{pid}}
	data, err := proto.Marshal(sa)
	if err != nil {
		return nil, err
	}
	set := pb.IqStanza_SET
	return &pb.IqStanza{
		Id:        proto.String(""),
		Type:      &set,
		Extension: &pb.Extension{Id: proto.Int32(SelectiveAckExtensionID), Data: data},
	}, nil
}
