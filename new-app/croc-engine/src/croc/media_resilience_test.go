package croc

import (
	"bytes"
	"encoding/binary"
	"testing"
	"time"
)

func TestMediaFECRecoversOneLostFragmentPerGroup(t *testing.T) {
	data := bytes.Repeat([]byte{1, 7, 42, 99, 0, 12, 6}, 3000)
	var packets [][]byte
	if err := PacketizeMediaFEC(data, 80, 200, 1, func(p []byte) error { packets = append(packets, bytes.Clone(p)); return nil }); err != nil {
		t.Fatal(err)
	}
	var assembler MediaAssembler
	var frame *MediaFrame
	count := (len(data) + MediaFragment - 1) / MediaFragment
	for i := len(packets) - 1; i >= 0; i-- {
		packet := packets[i]
		index := int(binary.BigEndian.Uint16(packet[20:22]))
		if packet[0] == 1 && (index == 2 || index == 9 || index == count-1) {
			continue
		}
		got, err := assembler.Push(packet, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if got != nil {
			if frame != nil {
				t.Fatal("frame delivered twice")
			}
			frame = got
		}
	}
	if frame == nil || !bytes.Equal(frame.Data, data) || assembler.Recovered != 3 {
		t.Fatalf("repair failed: frame=%v recovered=%d", frame != nil, assembler.Recovered)
	}
	if assembler.bytes != 0 || len(assembler.frames) != 0 {
		t.Fatal("completed frame retained repair buffers")
	}
}
func TestMediaFECDoesNotInventDataWhenTwoFragmentsAreMissing(t *testing.T) {
	data := bytes.Repeat([]byte{7}, 11000)
	var assembler MediaAssembler
	err := PacketizeMediaFEC(data, 81, 201, 0, func(p []byte) error {
		index := int(binary.BigEndian.Uint16(p[20:22]))
		if p[0] == 1 && (index == 2 || index == 3) {
			return nil
		}
		frame, err := assembler.Push(p, time.Now())
		if frame != nil {
			t.Fatal("reconstructed two missing fragments from one parity")
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	assembler.expire(time.Now().Add(MediaDeadline + time.Millisecond))
	if assembler.bytes != 0 || len(assembler.frames) != 0 {
		t.Fatal("expired repair state leaked")
	}
}
func TestMediaReorderGraceAndKeyframeBypass(t *testing.T) {
	now := time.Now()
	var r MediaReorder
	push := func(id uint64, flags byte) { r.Push(&MediaFrame{ID: id, Flags: flags, QueuedAt: now}) }
	push(1, 1)
	if r.Next(now).ID != 1 {
		t.Fatal("first keyframe")
	}
	push(3, 0)
	if r.Next(now) != nil {
		t.Fatal("did not allow UDP reorder grace")
	}
	push(2, 0)
	if r.Next(now).ID != 2 || r.Next(now).ID != 3 {
		t.Fatal("reordering caused unnecessary recovery")
	}
	push(5, 0)
	if r.Next(now.Add(21*time.Millisecond)).ID != 5 {
		t.Fatal("gap waited indefinitely")
	}
	push(8, 1)
	if r.Next(now).ID != 8 {
		t.Fatal("keyframe blocked on missing stale frames")
	}
	if r.Push(&MediaFrame{ID: 7}) {
		t.Fatal("late frame accepted")
	}
}
func TestRemoteInputValidation(t *testing.T) {
	valid := []RemoteInput{{Type: "mouseMove", X: .5, Y: .5}, {Type: "key", Code: "ControlLeft", Down: true}, {Type: "touch", ID: 9, Phase: "cancel", X: 1, Y: 0}, {Type: "text", Text: "Tiếng Việt 🙂"}, {Type: "releaseAll"}}
	for _, event := range valid {
		if err := event.Validate(); err != nil {
			t.Fatalf("%+v: %v", event, err)
		}
	}
	invalid := []RemoteInput{{Type: "mouseMove", X: 2}, {Type: "key", Code: "$(shell)"}, {Type: "text", Text: string(make([]byte, 4097))}, {Type: "touch", ID: 10, Phase: "down"}, {Type: "execute"}, {Type: "system", Action: "unknown"}}
	for _, event := range invalid {
		if event.Validate() == nil {
			t.Fatalf("accepted %+v", event)
		}
	}
}
