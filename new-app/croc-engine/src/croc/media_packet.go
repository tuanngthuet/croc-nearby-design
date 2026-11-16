package croc

import (
	"encoding/binary"
	"errors"
	"time"
)

const MediaProfile = "h264/screen-v2"
const MaxMediaFrame = 4 << 20
const MediaFragment = 1000
const mediaHeader = 24
const MediaDeadline = 150 * time.Millisecond

// PacketizeMedia emits bounded fragments. Timestamp is relative microseconds.
func PacketizeMedia(data []byte, frame uint64, timestamp uint64, flags byte, send func([]byte) error) error {
	if len(data) == 0 || len(data) > MaxMediaFrame || flags & ^byte(7) != 0 {
		return errors.New("invalid media frame")
	}
	count := (len(data) + MediaFragment - 1) / MediaFragment
	packet := make([]byte, mediaHeader+MediaFragment)
	packet[0], packet[1] = 1, flags
	binary.BigEndian.PutUint16(packet[2:4], uint16(count))
	binary.BigEndian.PutUint64(packet[4:12], frame)
	binary.BigEndian.PutUint64(packet[12:20], timestamp)
	for i, offset := 0, 0; offset < len(data); i, offset = i+1, offset+MediaFragment {
		binary.BigEndian.PutUint16(packet[20:22], uint16(i))
		n := copy(packet[mediaHeader:], data[offset:min(offset+MediaFragment, len(data))])
		binary.BigEndian.PutUint16(packet[22:24], uint16(n))
		if err := send(packet[:mediaHeader+n]); err != nil {
			return err
		}
	}
	return nil
}

type MediaFrame struct {
	Data          []byte
	ID, Timestamp uint64
	Flags         byte
	QueuedAt      time.Time
}
type partialFrame struct {
	MediaFrame
	parts       [][]byte
	bytes, seen int
	at          time.Time
	parity      map[int][]byte
	lastSize    int
}
type MediaAssembler struct {
	frames         map[uint64]*partialFrame
	bytes          int
	Dropped        uint64
	Recovered      uint64
	completed      map[uint64]bool
	completedRing  [128]uint64
	completedIndex int
}

func (a *MediaAssembler) expire(now time.Time) {
	for id, f := range a.frames {
		if now.Sub(f.at) > MediaDeadline {
			a.bytes -= f.bytes
			delete(a.frames, id)
			a.Dropped++
		}
	}
}

// Push rejects malformed fragments before allocating and bounds reassembly to
// eight frames / 16 MiB, independently of the authenticated peer's behavior.
func (a *MediaAssembler) Push(p []byte, now time.Time) (*MediaFrame, error) {
	a.expire(now)
	if len(p) > 0 && p[0] == 3 {
		return a.pushRepair(p, now)
	}
	if len(p) < mediaHeader || p[0] != 1 || p[1] & ^byte(7) != 0 {
		return nil, errors.New("invalid media header")
	}
	count, index, n := int(binary.BigEndian.Uint16(p[2:4])), int(binary.BigEndian.Uint16(p[20:22])), int(binary.BigEndian.Uint16(p[22:24]))
	if count < 1 || count > (MaxMediaFrame+MediaFragment-1)/MediaFragment || index >= count || n < 1 || n > MediaFragment || n != len(p)-mediaHeader || (index < count-1 && n != MediaFragment) || (count-1)*MediaFragment+n > MaxMediaFrame && index == count-1 {
		return nil, errors.New("invalid media fragment")
	}
	if a.frames == nil {
		a.frames = make(map[uint64]*partialFrame)
	}
	id, ts := binary.BigEndian.Uint64(p[4:12]), binary.BigEndian.Uint64(p[12:20])
	if a.completed[id] {
		return nil, nil
	}
	f := a.frames[id]
	if f == nil {
		if len(a.frames) >= 8 || a.bytes+n > 16<<20 {
			a.Dropped++
			return nil, nil
		}
		f = &partialFrame{MediaFrame: MediaFrame{ID: id, Timestamp: ts, Flags: p[1], QueuedAt: now}, parts: make([][]byte, count), at: now}
		a.frames[id] = f
	}
	if len(f.parts) != count || f.Timestamp != ts || f.Flags != p[1] {
		return nil, errors.New("inconsistent media fragments")
	}
	if f.parts[index] != nil {
		return nil, nil
	}
	if a.bytes+n > 16<<20 {
		a.Dropped++
		return nil, nil
	}
	if index == count-1 {
		if f.lastSize != 0 && f.lastSize != n {
			return nil, errors.New("inconsistent last fragment")
		}
		f.lastSize = n
	}
	f.parts[index] = append([]byte(nil), p[mediaHeader:]...)
	f.bytes += n
	f.seen++
	a.bytes += n
	a.repair(f)
	return a.finish(f), nil
}

// Expire releases incomplete frames even when the sender becomes idle.
func (a *MediaAssembler) Expire(now time.Time) { a.expire(now) }
