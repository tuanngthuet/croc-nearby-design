package engine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/schollz/croc/v11/internal/enginesession"
	"github.com/schollz/croc/v11/internal/nearby"
	"github.com/schollz/croc/v11/src/croc"
)

type mediaState struct {
	mu      sync.Mutex
	enabled bool
	active  *mediaRuntime
}
type mediaRuntime struct {
	ctx                 context.Context
	cancel              context.CancelFunc
	fail                context.CancelCauseFunc
	send                bool
	frames              chan croc.MediaFrame
	started             time.Time
	sequence            atomic.Uint64
	stats               MediaStats
	connection          *croc.MediaConnection
	inputs              []croc.RemoteInput
	flow                mediaFlow
	lastReceivedID      uint64
	lastArrivedUS       int64
	packets             uint64
	waitingKeyframe     bool
	decodeNeedsKeyframe bool
	outgoingInput       chan []croc.RemoteInput
}
type MediaStats struct {
	VideoWidth        int     `json:"video_width"`
	VideoHeight       int     `json:"video_height"`
	FECRecovered      uint64  `json:"fec_recovered"`
	ReceivedBytes     uint64  `json:"received_bytes"`
	ControlAllowed    bool    `json:"control_allowed"`
	MaxShort          int     `json:"max_short"`
	MaxLong           int     `json:"max_long"`
	FPS               int     `json:"fps"`
	RTTMS             float64 `json:"rtt_ms"`
	QueueMS           float64 `json:"queue_ms"`
	JitterMS          float64 `json:"jitter_ms"`
	InflightBytes     int     `json:"inflight_bytes"`
	State             string  `json:"state"`
	Direction         string  `json:"direction"`
	Route             string  `json:"route"`
	Frames            uint64  `json:"frames"`
	Bytes             uint64  `json:"bytes"`
	Dropped           uint64  `json:"dropped"`
	Keyframe          bool    `json:"keyframe_requested"`
	TargetBitrate     int     `json:"target_bitrate"`
	RemoteDropped     uint64  `json:"remote_dropped"`
	ReceivedFrames    uint64  `json:"received_frames,omitempty"`
	SequenceGaps      uint64  `json:"sequence_gaps,omitempty"`
	ReorderedFrames   uint64  `json:"reordered_frames,omitempty"`
	ReassemblyDropped uint64  `json:"reassembly_dropped,omitempty"`
	QueueDropped      uint64  `json:"queue_dropped,omitempty"`
	StaleDropped      uint64  `json:"stale_dropped,omitempty"`
}
type MediaFrame = croc.MediaFrame

// EnableMedia is called only after the native codec/capture provider probes
// successfully. Unsupported platforms must not advertise media capability.
func (e *Engine) EnableMedia(enabled bool) {
	e.media.mu.Lock()
	e.media.enabled = enabled
	e.media.mu.Unlock()
}
func (e *Engine) mediaEnabled() bool {
	e.media.mu.Lock()
	defer e.media.mu.Unlock()
	return e.media.enabled
}
func (e *Engine) MediaStatus() MediaStats {
	e.media.mu.Lock()
	defer e.media.mu.Unlock()
	if e.media.active == nil {
		return MediaStats{State: "off"}
	}
	return e.media.active.stats
}
func (e *Engine) StopMedia() {
	e.media.mu.Lock()
	defer e.media.mu.Unlock()
	if e.media.active != nil {
		e.media.active.cancel()
	}
}
func (e *Engine) mediaRuntime(send bool) *mediaRuntime {
	e.media.mu.Lock()
	defer e.media.mu.Unlock()
	m := e.media.active
	if m == nil || m.send != send || m.ctx.Err() != nil {
		return nil
	}
	return m
}

// PushMedia copies an encoded H.264 access unit into a bounded two-frame queue.
// Native producers never block on network I/O and never pass raw video to Go.
func (e *Engine) PushMedia(data []byte, timestamp uint64, flags byte) bool {
	if len(data) == 0 || len(data) > croc.MaxMediaFrame || flags & ^byte(7) != 0 {
		return false
	}
	m := e.mediaRuntime(true)
	if m == nil {
		return false
	}
	f := croc.MediaFrame{Data: append([]byte(nil), data...), ID: m.sequence.Add(1), Timestamp: timestamp, Flags: flags, QueuedAt: time.Now()}
	select {
	case m.frames <- f:
		return true
	default:
	}
	select {
	case <-m.frames:
	default:
	}
	e.media.mu.Lock()
	m.stats.Dropped++
	m.stats.QueueDropped++
	m.stats.Keyframe = true
	m.waitingKeyframe = true
	e.media.mu.Unlock()
	select {
	case m.frames <- f:
		return true
	default:
		return false
	}
}

// PollMedia is consumed by native decoders, never by the Flutter widget tree.
func (e *Engine) PollMedia() *MediaFrame {
	m := e.mediaRuntime(false)
	if m == nil {
		return nil
	}
	for {
		select {
		case f := <-m.frames:
			if time.Since(f.QueuedAt) > croc.MediaDeadline {
				e.media.mu.Lock()
				m.stats.Dropped++
				m.stats.StaleDropped++
				m.stats.Keyframe = true
				m.decodeNeedsKeyframe = true
				e.media.mu.Unlock()
				continue
			}
			e.media.mu.Lock()
			if f.Flags&1 != 0 {
				m.decodeNeedsKeyframe = false
			}
			skip := m.decodeNeedsKeyframe && f.Flags&2 == 0
			if skip {
				m.stats.Keyframe = true
				m.stats.Dropped++
			}
			e.media.mu.Unlock()
			if skip {
				continue
			}
			return &f
		default:
			return nil
		}
	}
}

func (e *Engine) StartMedia(req NearbySendRequest) (StartedTransfer, *TransferError) {
	if !e.mediaEnabled() {
		return StartedTransfer{}, invalidArgument("H.264 capture/decoder is unavailable.")
	}
	info := e.NearbyConnection()
	if info == nil || req.PeerToken != info.Token {
		return StartedTransfer{}, invalidArgument("Connect the device before sharing your screen.")
	}
	key := e.resolveMediaConnection(info.ID, info.Token, info.Fingerprint)
	if len(key) != 32 {
		return StartedTransfer{}, invalidArgument("The device connection has ended.")
	}
	return e.start(func(h *enginesession.TransferHandle) {
		id, err := e.nearby.deviceIdentity()
		if err != nil {
			emitNearbyFailure(h, err)
			return
		}
		emitNearbyRoute(h, enginesession.StateConnecting, "quic_udp_lan")
		dial, cancel := context.WithTimeout(h.Ctx, 5*time.Second)
		raw, err := e.DialNearbyConnection(dial, req.PeerToken)
		cancel()
		if err != nil {
			emitNearbyFailure(h, err)
			return
		}
		s, err := nearby.Open(h.Ctx, raw, nearby.Options{CrocDirect: true, Identity: id, Client: true, Name: req.LocalName, LocalToken: e.localNearbyToken(), ExpectedToken: req.PeerToken, ConnectionID: info.ID, ConnectionKey: key})
		if err != nil {
			emitNearbyFailure(h, err)
			return
		}
		defer s.Close()
		if err = s.OfferTransfer(nearby.Offer{Media: croc.MediaProfile}); err != nil {
			emitNearbyFailure(h, err)
			return
		}
		m, err := s.OpenMediaSender(h.Ctx, id)
		if err != nil {
			emitMediaFailure(h, err)
			return
		}
		e.runMedia(h, s, m, true)
	})
}

func emitMediaFailure(h *enginesession.TransferHandle, err error) {
	if h.Ctx.Err() != nil {
		emitNearbyFailure(h, h.Ctx.Err())
		return
	}
	code := enginesession.ErrorCode("udp_unavailable")
	if errors.Is(err, nearby.ErrAuthentication) {
		code = enginesession.ErrAuthFailed
	}
	h.EmitTerminal(Event{Type: enginesession.EventTransferFailed, Error: &TransferError{Code: code, Message: err.Error(), Retryable: true}})
}

func (e *Engine) receiveMedia(h *enginesession.TransferHandle, s *nearby.Session, id nearby.Identity) {
	m, err := s.OpenMediaReceiver(h.Ctx, id)
	if err != nil {
		emitMediaFailure(h, err)
		return
	}
	e.runMedia(h, s, m, false)
}

func (e *Engine) runMedia(h *enginesession.TransferHandle, s *nearby.Session, conn *croc.MediaConnection, send bool) {
	defer conn.Close()
	e.nearby.mu.Lock()
	connection := e.nearby.connection
	e.nearby.mu.Unlock()
	if connection == nil || connection.info.ID != s.BoundConnectionID {
		emitMediaFailure(h, net.ErrClosed)
		return
	}
	stopConnection := context.AfterFunc(connection.sessionContext(), func() { conn.Close(); s.Close() })
	defer stopConnection()
	ctx, fail := context.WithCancelCause(h.Ctx)
	cancel := func() { fail(context.Canceled) }
	defer cancel()
	direction := "receive"
	if send {
		direction = "send"
	}
	r := &mediaRuntime{ctx: ctx, cancel: cancel, send: send, frames: make(chan croc.MediaFrame, 2), started: time.Now(), stats: MediaStats{State: "streaming", Direction: direction, Route: "quic_udp_lan", Keyframe: true, TargetBitrate: croc.MediaInitialBitrate, MaxShort: croc.MediaMaxShort, MaxLong: croc.MediaMaxLong, FPS: croc.MediaFPS}}
	r.fail = fail
	r.connection = conn
	r.flow = newMediaFlow(time.Now())
	r.decodeNeedsKeyframe = true
	r.outgoingInput = make(chan []croc.RemoteInput, 32)
	e.media.mu.Lock()
	e.media.active = r
	e.media.mu.Unlock()
	defer func() {
		e.media.mu.Lock()
		if e.media.active == r {
			e.media.active = nil
		}
		e.media.mu.Unlock()
	}()
	h.Emit(Event{Type: "media.started", Payload: map[string]string{"direction": direction, "route": "quic_udp_lan", "codec": "h264", "profile": croc.MediaProfile}})
	go func() {
		if err := conn.WatchControl(); err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, net.ErrClosed) {
			fail(fmt.Errorf("media control: %w", err))
		} else {
			cancel()
		}
	}()
	stop := context.AfterFunc(ctx, func() { conn.Close(); s.Close() })
	defer stop()
	var err error
	if send {
		go e.readMediaControl(r, conn)
		err = e.sendMediaFrames(r, conn)
	} else {
		go e.writeMediaFeedback(r, conn)
		go e.readMediaControl(r, conn)
		go e.writeMediaInputs(r, conn)
		err = e.receiveMediaFrames(r, conn)
	}
	if cause := context.Cause(ctx); cause != nil && !errors.Is(cause, context.Canceled) {
		emitMediaFailure(h, cause)
	} else if ctx.Err() != nil || croc.MediaStopped(err) {
		h.EmitTerminal(Event{Type: enginesession.EventTransferCancelled})
	} else {
		emitMediaFailure(h, err)
	}
}

func (e *Engine) writeMediaFeedback(r *mediaRuntime, c *croc.MediaConnection) {
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-r.ctx.Done():
			return
		case <-ticker.C:
		}
		e.media.mu.Lock()
		stats := r.stats
		feedback := croc.MediaFeedback{Frame: r.lastReceivedID, ArrivedUS: r.lastArrivedUS, Bytes: stats.ReceivedBytes, Received: stats.ReceivedFrames, Missing: stats.SequenceGaps, LocalDrops: stats.QueueDropped + stats.StaleDropped, Packets: r.packets, Keyframe: stats.Keyframe}
		e.media.mu.Unlock()
		if err := c.SendControl(croc.MediaControl{Type: "feedback", Feedback: &feedback}); err != nil {
			if croc.MediaStopped(err) || r.ctx.Err() != nil {
				r.cancel()
			} else {
				r.fail(err)
			}
			return
		}
	}
}

func (e *Engine) readMediaControl(r *mediaRuntime, c *croc.MediaConnection) {
	for {
		message, err := c.ReadControl()
		if err != nil {
			if croc.MediaStopped(err) || r.ctx.Err() != nil {
				r.cancel()
			} else {
				r.fail(err)
			}
			return
		}
		switch message.Type {
		case "feedback":
			if !r.send || message.Feedback == nil {
				r.fail(errors.New("unexpected media feedback"))
				return
			}
			e.media.mu.Lock()
			r.flow.feedback(*message.Feedback, time.Now())
			r.stats.TargetBitrate = r.flow.target
			r.stats.RemoteDropped = message.Feedback.Missing + message.Feedback.LocalDrops
			r.stats.RTTMS = r.flow.rttMS
			r.stats.QueueMS = r.flow.queueMS
			r.stats.JitterMS = r.flow.jitterMS
			r.stats.InflightBytes = r.flow.bytes
			if message.Feedback.Keyframe {
				r.stats.Keyframe = true
			}
			e.media.mu.Unlock()
		case "format":
			if r.send || message.Format == nil {
				r.fail(errors.New("invalid video format"))
				return
			}
			if err := message.Format.Validate(); err != nil {
				r.fail(err)
				return
			}
			e.media.mu.Lock()
			r.stats.VideoWidth = message.Format.Width
			r.stats.VideoHeight = message.Format.Height
			e.media.mu.Unlock()
		case "control":
			if r.send {
				r.fail(errors.New("peer cannot grant itself input access"))
				return
			}
			e.media.mu.Lock()
			r.stats.ControlAllowed = message.Allowed
			e.media.mu.Unlock()
		case "input":
			if !r.send || len(message.Input) == 0 || len(message.Input) > 64 {
				r.fail(errors.New("invalid input batch"))
				return
			}
			for _, event := range message.Input {
				if err := event.Validate(); err != nil {
					r.fail(err)
					return
				}
			}
			revoked := false
			e.media.mu.Lock()
			if r.stats.ControlAllowed {
				if len(r.inputs)+len(message.Input) > 256 {
					r.inputs = nil
					revoked = true
					r.stats.ControlAllowed = false
				} else {
					r.inputs = append(r.inputs, message.Input...)
				}
			}
			e.media.mu.Unlock()
			if revoked {
				if err := c.SendControl(croc.MediaControl{Type: "control", Allowed: false}); err != nil {
					r.fail(err)
					return
				}
			}
		default:
			r.fail(errors.New("unknown media control message"))
			return
		}
	}
}

func (e *Engine) sendMediaFrames(r *mediaRuntime, c *croc.MediaConnection) error {
	for {
		select {
		case <-r.ctx.Done():
			return r.ctx.Err()
		case f := <-r.frames:
			e.media.mu.Lock()
			blocked := r.flow.blocked(time.Now())
			recovering := r.waitingKeyframe
			e.media.mu.Unlock()
			if (blocked || recovering) && f.Flags&1 == 0 {
				e.media.mu.Lock()
				r.stats.Dropped++
				r.stats.QueueDropped++
				r.stats.Keyframe = true
				r.waitingKeyframe = true
				e.media.mu.Unlock()
				continue
			}
			start := f.QueuedAt
			e.media.mu.Lock()
			r.flow.sent(f.ID, len(f.Data), time.Now())
			e.media.mu.Unlock()
			err := croc.PacketizeMediaFEC(f.Data, f.ID, f.Timestamp, f.Flags, func(p []byte) error {
				if time.Since(start) > 100*time.Millisecond {
					return context.DeadlineExceeded
				}
				return c.Conn.SendDatagram(p)
			})
			e.media.mu.Lock()
			if err == nil {
				r.stats.Frames++
				r.stats.Bytes += uint64(len(f.Data))
				if f.Flags&1 != 0 {
					r.stats.Keyframe = false
					r.waitingKeyframe = false
				}
			} else {
				r.flow.abandon(f.ID)
				r.stats.Dropped++
				r.stats.Keyframe = true
				r.waitingKeyframe = true
			}
			e.media.mu.Unlock()
			if err != nil && c.Conn.Context().Err() != nil {
				return err
			}
		}
	}
}

func (e *Engine) receiveMediaFrames(r *mediaRuntime, c *croc.MediaConnection) error {
	var assembler croc.MediaAssembler
	var reorder croc.MediaReorder
	var last uint64
	needKeyframe := true
	for {
		deadline, cancel := context.WithTimeout(r.ctx, 15*time.Millisecond)
		packet, err := c.Conn.ReceiveDatagram(deadline)
		cancel()
		if err != nil && !errors.Is(err, context.DeadlineExceeded) {
			return err
		}
		if err == nil {
			e.media.mu.Lock()
			r.packets++
			e.media.mu.Unlock()
			frame, decodeErr := assembler.Push(packet, time.Now())
			if decodeErr != nil {
				return decodeErr
			}
			e.media.mu.Lock()
			r.stats.FECRecovered = assembler.Recovered
			e.media.mu.Unlock()

			if frame != nil && !reorder.Push(frame) {
				e.media.mu.Lock()
				r.stats.ReorderedFrames++
				e.media.mu.Unlock()
			}
		}
		assembler.Expire(time.Now())
		if assembler.Dropped > 0 {
			e.media.mu.Lock()
			r.stats.ReassemblyDropped += assembler.Dropped
			r.stats.Keyframe = true
			e.media.mu.Unlock()
			assembler.Dropped = 0
			needKeyframe = true
		}
		for frame := reorder.Next(time.Now()); frame != nil; frame = reorder.Next(time.Now()) {
			e.acceptMediaFrame(r, frame, &last, &needKeyframe)
		}
	}
}
func (e *Engine) acceptMediaFrame(r *mediaRuntime, f *croc.MediaFrame, last *uint64, needKeyframe *bool) {
	e.media.mu.Lock()
	r.stats.ReceivedFrames++
	r.lastReceivedID = f.ID
	r.lastArrivedUS = f.QueuedAt.Sub(r.started).Microseconds()
	r.stats.ReceivedBytes += uint64(len(f.Data))
	e.media.mu.Unlock()
	if f.ID <= *last {
		e.media.mu.Lock()
		r.stats.ReorderedFrames++
		e.media.mu.Unlock()
		return
	}
	if *last != 0 && f.ID != *last+1 {
		*needKeyframe = true
		e.media.mu.Lock()
		r.stats.Dropped += f.ID - *last - 1
		r.stats.SequenceGaps += f.ID - *last - 1
		r.stats.Keyframe = true
		e.media.mu.Unlock()
	}
	*last = f.ID
	if f.Flags&1 != 0 {
		*needKeyframe = false
	}
	if *needKeyframe && f.Flags&2 == 0 {
		return
	}
	queued := false
	select {
	case r.frames <- *f:
		queued = true
	default:
		select {
		case <-r.frames:
		default:
		}
		*needKeyframe = true
		e.media.mu.Lock()
		r.stats.Dropped++
		r.stats.QueueDropped++
		e.media.mu.Unlock()
		if f.Flags&1 != 0 {
			select {
			case r.frames <- *f:
				queued = true
			default:
			}
			*needKeyframe = false
		}
	}
	e.media.mu.Lock()
	if queued {
		r.stats.Frames++
		r.stats.Bytes += uint64(len(f.Data))
	}
	r.stats.Keyframe = *needKeyframe
	e.media.mu.Unlock()
}
