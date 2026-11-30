package croc

import (
	"bytes"
	"encoding/binary"
	"testing"
	"time"
)

func TestMediaFragmentReorderDuplicateAndDeadline(t *testing.T) {
	data := bytes.Repeat([]byte{0, 0, 0, 1, 0x65}, 3000)
	var packets [][]byte
	if err := PacketizeMedia(data, 42, 123, 1, func(p []byte) error { packets = append(packets, bytes.Clone(p)); return nil }); err != nil {
		t.Fatal(err)
	}
	var a MediaAssembler
	now := time.Now()
	for i := len(packets) - 1; i >= 0; i-- {
		f, err := a.Push(packets[i], now)
		if err != nil {
			t.Fatal(err)
		}
		if i > 0 {
			if f != nil {
				t.Fatal("early frame")
			}
			a.Push(packets[i], now)
		} else if f == nil || !bytes.Equal(f.Data, data) || f.ID != 42 || f.Timestamp != 123 || f.Flags != 1 {
			t.Fatal("frame mismatch")
		}
	}
	if a.bytes != 0 || len(a.frames) != 0 {
		t.Fatal("reassembly retained data")
	}
	// Use a new frame ID: completed frames are remembered to ignore late FEC.
	binary.BigEndian.PutUint64(packets[0][4:12], 43)
	binary.BigEndian.PutUint64(packets[1][4:12], 43)
	a.Push(packets[0], now)
	a.Push(packets[1], now.Add(MediaDeadline+time.Millisecond))
	if a.Dropped != 1 {
		t.Fatal("late frame did not expire")
	}
}

func TestMediaRejectsInvalidAndBoundsMemory(t *testing.T) {
	var packet []byte
	PacketizeMedia([]byte("frame"), 1, 0, 1, func(p []byte) error { packet = bytes.Clone(p); return nil })
	for _, change := range []func([]byte){func(p []byte) { p[0] = 2 }, func(p []byte) { p[1] = 128 }, func(p []byte) { p[2] = 255; p[3] = 255 }, func(p []byte) { p[20] = 1 }, func(p []byte) { p[23] = 2 }} {
		p := bytes.Clone(packet)
		change(p)
		var a MediaAssembler
		if _, err := a.Push(p, time.Now()); err == nil {
			t.Fatal("accepted malformed packet")
		}
	}
	large := make([]byte, MaxMediaFrame)
	var fragments [][]byte
	PacketizeMedia(large, 1, 0, 0, func(p []byte) error { fragments = append(fragments, bytes.Clone(p)); return nil })
	var a MediaAssembler
	for id := uint64(1); id <= 32; id++ {
		for _, p := range fragments[:len(fragments)-1] {
			binary.BigEndian.PutUint64(p[4:12], id)
			a.Push(p, time.Now())
		}
	}
	if a.bytes > 16<<20 || len(a.frames) > 8 || a.Dropped == 0 {
		t.Fatalf("unbounded: bytes=%d frames=%d drops=%d", a.bytes, len(a.frames), a.Dropped)
	}
	if PacketizeMedia(make([]byte, MaxMediaFrame+1), 0, 0, 0, func([]byte) error { return nil }) == nil {
		t.Fatal("oversized frame")
	}
}
