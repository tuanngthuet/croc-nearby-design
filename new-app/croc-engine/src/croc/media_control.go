package croc

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"math"
	"time"
)

// Control shares the already authenticated QUIC connection with screen frames.
// Native capture/input providers never open their own network connections.
const MaxMediaControl = 64 << 10
const MediaInitialBitrate = 8_000_000
const MediaMinBitrate = 1_000_000
const MediaMaxBitrate = 20_000_000
const MediaMaxShort = 1080
const MediaMaxLong = 2560
const MediaFPS = 30

type RemoteInput struct {
	Type   string  `json:"type"`
	X      float64 `json:"x,omitempty"`
	Y      float64 `json:"y,omitempty"`
	DX     float64 `json:"dx,omitempty"`
	DY     float64 `json:"dy,omitempty"`
	Button string  `json:"button,omitempty"`
	Down   bool    `json:"down,omitempty"`
	ID     int     `json:"id,omitempty"`
	Phase  string  `json:"phase,omitempty"`
	Code   string  `json:"code,omitempty"`
	Text   string  `json:"text,omitempty"`
	Action string  `json:"action,omitempty"`
}

func (e RemoteInput) Validate() error {
	unit := func(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) && v >= 0 && v <= 1 }
	delta := func(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) && math.Abs(v) <= 10000 }
	switch e.Type {
	case "mouseMove":
		if unit(e.X) && unit(e.Y) {
			return nil
		}
	case "touch":
		if e.ID >= 0 && e.ID < 10 && unit(e.X) && unit(e.Y) && (e.Phase == "down" || e.Phase == "move" || e.Phase == "up" || e.Phase == "cancel") {
			return nil
		}
	case "mouseDelta", "wheel":
		if delta(e.DX) && delta(e.DY) {
			return nil
		}
	case "mouseButton":
		for _, b := range []string{"left", "right", "middle", "back", "forward"} {
			if e.Button == b {
				return nil
			}
		}
	case "key":
		if len(e.Code) > 0 && len(e.Code) <= 48 {
			for _, c := range e.Code {
				if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9') {
					return errors.New("invalid physical key")
				}
			}
			return nil
		}
	case "text":
		if len(e.Text) > 0 && len(e.Text) <= 4096 {
			return nil
		}
	case "system":
		for _, action := range []string{"back", "home", "recents", "notifications", "quickSettings", "volumeUp", "volumeDown", "releaseAll"} {
			if e.Action == action {
				return nil
			}
		}
	case "releaseAll":
		return nil
	}
	return errors.New("invalid remote input event")
}

type MediaFeedback struct {
	Frame      uint64 `json:"frame"`
	ArrivedUS  int64  `json:"arrived_us"`
	Bytes      uint64 `json:"bytes"`
	Received   uint64 `json:"received"`
	Missing    uint64 `json:"missing"`
	LocalDrops uint64 `json:"local_drops"`
	Packets    uint64 `json:"packets"`
	Keyframe   bool   `json:"keyframe"`
}
type MediaVideoFormat struct {
	Codec  string `json:"codec"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

func (f MediaVideoFormat) Validate() error {
	if f.Codec != "h264" || f.Width < 2 || f.Height < 2 || f.Width > 4096 || f.Height > 4096 || f.Width*f.Height > 8<<20 {
		return errors.New("unsupported video format")
	}
	return nil
}

type MediaControl struct {
	Format   *MediaVideoFormat `json:"format,omitempty"`
	Type     string            `json:"type"`
	Feedback *MediaFeedback    `json:"feedback,omitempty"`
	Input    []RemoteInput     `json:"input,omitempty"`
	Allowed  bool              `json:"allowed,omitempty"`
}

func (m *MediaConnection) SendControl(message MediaControl) error {
	raw, err := json.Marshal(message)
	if err != nil {
		return err
	}
	if len(raw) > MaxMediaControl {
		return errors.New("media control message too large")
	}
	m.controlMu.Lock()
	defer m.controlMu.Unlock()
	_ = m.Feedback.SetWriteDeadline(time.Now().Add(time.Second))
	packet := binary.BigEndian.AppendUint32(nil, uint32(len(raw)))
	packet = append(packet, raw...)
	for len(packet) > 0 {
		n, err := m.Feedback.Write(packet)
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
		packet = packet[n:]
	}
	return nil
}
func (m *MediaConnection) ReadControl() (MediaControl, error) {
	var message MediaControl
	var header [4]byte
	_ = m.Feedback.SetReadDeadline(time.Time{})
	if _, err := io.ReadFull(m.Feedback, header[:]); err != nil {
		return message, err
	}
	n := binary.BigEndian.Uint32(header[:])
	if n == 0 || n > MaxMediaControl {
		return message, errors.New("invalid media control size")
	}
	raw := make([]byte, n)
	if _, err := io.ReadFull(m.Feedback, raw); err != nil {
		return message, err
	}
	err := json.Unmarshal(raw, &message)
	return message, err
}
