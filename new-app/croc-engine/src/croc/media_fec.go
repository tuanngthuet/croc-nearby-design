package croc

import (
	"encoding/binary"
	"errors"
	"time"
)

const mediaFECGroup = 8

// PacketizeMediaFEC adds one XOR repair packet per group of up to eight data
// fragments. This recovers one lost datagram per group without retransmission.
// Video, repair and input/control still share Croc's authenticated QUIC session.
func PacketizeMediaFEC(data []byte, frame, timestamp uint64, flags byte, send func([]byte) error) error {
	parity := make([]byte, mediaHeader+MediaFragment)
	parity[0], parity[1] = 3, flags
	binary.BigEndian.PutUint64(parity[4:12], frame)
	binary.BigEndian.PutUint64(parity[12:20], timestamp)
	count := (len(data) + MediaFragment - 1) / MediaFragment
	binary.BigEndian.PutUint16(parity[2:4], uint16(count))
	lastSize := len(data) % MediaFragment
	if lastSize == 0 {
		lastSize = MediaFragment
	}
	binary.BigEndian.PutUint16(parity[22:24], uint16(lastSize))
	return PacketizeMedia(data, frame, timestamp, flags, func(packet []byte) error {
		if err := send(packet); err != nil {
			return err
		}
		index := int(binary.BigEndian.Uint16(packet[20:22]))
		start := index / mediaFECGroup * mediaFECGroup
		for i, value := range packet[mediaHeader:] {
			parity[mediaHeader+i] ^= value
		}
		if index == count-1 || index%mediaFECGroup == mediaFECGroup-1 {
			if index-start >= 1 {
				binary.BigEndian.PutUint16(parity[20:22], uint16(start))
				if err := send(parity); err != nil {
					return err
				}
			}
			clear(parity[mediaHeader:])
		}
		return nil
	})
}
func (a *MediaAssembler) repair(f *partialFrame) {
	for start, parity := range f.parity {
		end := min(start+mediaFECGroup, len(f.parts))
		missing := -1
		for i := start; i < end; i++ {
			if f.parts[i] == nil {
				if missing >= 0 {
					missing = -2
					break
				}
				missing = i
			}
		}
		if missing < 0 {
			continue
		}
		n := MediaFragment
		if missing == len(f.parts)-1 {
			n = f.lastSize
		}
		if n <= 0 || a.bytes+n > 16<<20 {
			continue
		}
		recovered := append([]byte(nil), parity...)
		for i := start; i < end; i++ {
			if i != missing {
				for j, value := range f.parts[i] {
					recovered[j] ^= value
				}
			}
		}
		f.parts[missing] = recovered[:n]
		f.bytes += n
		a.bytes += n
		f.seen++
		a.Recovered++
	}
}
func (a *MediaAssembler) finish(f *partialFrame) *MediaFrame {
	if f.seen != len(f.parts) {
		return nil
	}
	f.Data = make([]byte, 0, f.bytes)
	for _, part := range f.parts {
		f.Data = append(f.Data, part...)
	}
	a.bytes -= f.bytes
	delete(a.frames, f.ID)
	if a.completed == nil {
		a.completed = make(map[uint64]bool)
	}
	delete(a.completed, a.completedRing[a.completedIndex])
	a.completedRing[a.completedIndex] = f.ID
	a.completedIndex = (a.completedIndex + 1) % len(a.completedRing)
	a.completed[f.ID] = true
	return &f.MediaFrame
}
func (a *MediaAssembler) pushRepair(packet []byte, now time.Time) (*MediaFrame, error) {
	if len(packet) != mediaHeader+MediaFragment || packet[1]&^byte(7) != 0 {
		return nil, errors.New("invalid repair packet")
	}
	count := int(binary.BigEndian.Uint16(packet[2:4]))
	start := int(binary.BigEndian.Uint16(packet[20:22]))
	last := int(binary.BigEndian.Uint16(packet[22:24]))
	if count < 2 || count > (MaxMediaFrame+MediaFragment-1)/MediaFragment || start%mediaFECGroup != 0 || start < 0 || start >= count-1 || last <= 0 || last > MediaFragment || (count-1)*MediaFragment+last > MaxMediaFrame {
		return nil, errors.New("invalid repair fragment")
	}
	id, ts := binary.BigEndian.Uint64(packet[4:12]), binary.BigEndian.Uint64(packet[12:20])
	if a.completed[id] {
		return nil, nil
	}
	if a.frames == nil {
		a.frames = make(map[uint64]*partialFrame)
	}
	f := a.frames[id]
	if f == nil {
		if len(a.frames) >= 8 || a.bytes+MediaFragment > 16<<20 {
			a.Dropped++
			return nil, nil
		}
		f = &partialFrame{MediaFrame: MediaFrame{ID: id, Timestamp: ts, Flags: packet[1], QueuedAt: now}, parts: make([][]byte, count), at: now}
		a.frames[id] = f
	}
	if len(f.parts) != count || f.Timestamp != ts || f.Flags != packet[1] || f.lastSize != 0 && f.lastSize != last {
		return nil, errors.New("inconsistent repair fragments")
	}
	f.lastSize = last
	if f.parity == nil {
		f.parity = make(map[int][]byte)
	}
	if f.parity[start] != nil {
		return nil, nil
	}
	if a.bytes+MediaFragment > 16<<20 {
		a.Dropped++
		return nil, nil
	}
	f.parity[start] = append([]byte(nil), packet[mediaHeader:]...)
	f.bytes += MediaFragment
	a.bytes += MediaFragment
	a.repair(f)
	return a.finish(f), nil
}
