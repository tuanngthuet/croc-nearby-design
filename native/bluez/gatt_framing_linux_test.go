package bluez

import (
	"bytes"
	"github.com/godbus/dbus/v5"
	"io"
	"net"
	"testing"
	"time"
)

func TestGattMTUFrameLimits(t *testing.T) {
	for _, tc := range []struct {
		mtu  uint16
		want int
	}{{0, 20}, {22, 20}, {23, 20}, {247, 244}, {517, 512}, {65535, 512}} {
		if got := gattFrameLimit(tc.mtu); got != tc.want {
			t.Fatalf("MTU %d: %d", tc.mtu, got)
		}
	}
	for _, size := range []int{20, 244, 512} {
		p := gattOpenFrame(size)
		if err := checkGattPacket(p); err != nil {
			t.Fatal(err)
		}
		if got := gattOpenLimit(p, 517); got != size {
			t.Fatal(got)
		}
	}
	for _, p := range [][]byte{{gattOpen, 19, 0}, {gattOpen, 1}, {gattOpen, 1, 2}, {gattData}, append([]byte{gattData}, make([]byte, 512)...)} {
		if checkGattPacket(p) == nil {
			t.Fatalf("accepted invalid frame: %d bytes", len(p))
		}
	}
	if got := gattOpenLimit([]byte{gattOpen}, 517); got != 20 {
		t.Fatalf("legacy OPEN changed: %d", got)
	}
	if got := gattOpenLimit(gattOpenFrame(512), 247); got != 244 {
		t.Fatal(got)
	}
}

// Both roles must move an entire TLS-sized record without truncation, including
// MTU 23 and an old client's one-byte OPEN on a large-MTU connection.
func TestGattNegotiatedStreamRoundTrip(t *testing.T) {
	for _, tc := range []struct {
		name string
		mtu  uint16
		open []byte
		size int
	}{
		{"legacy", 517, []byte{gattOpen}, 20}, {"minimum", 23, gattOpenFrame(20), 20},
		{"247", 247, gattOpenFrame(244), 244}, {"517", 517, gattOpenFrame(512), 512},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &GATTServer{owner: ":1.2", incoming: make(chan net.Conn, 1), done: make(chan struct{})}
			rx, tx := gattRX{s}, gattTX{s}
			opts := map[string]dbus.Variant{"device": dbus.MakeVariant(dbus.ObjectPath("/peer")), "mtu": dbus.MakeVariant(tc.mtu)}
			if err := rx.WriteValue(":1.2", tc.open, opts); err != nil {
				t.Fatal(err)
			}
			conn, _ := s.Accept()
			defer conn.Close()
			conn.SetDeadline(time.Now().Add(3 * time.Second))
			payload := bytes.Repeat([]byte("croc TLS record "), 1200)
			sent := make(chan error, 1)
			go func() { _, err := conn.Write(payload); sent <- err }()
			var result []byte
			for len(result) < len(payload) {
				p, err := tx.ReadValue(":1.2", opts)
				if err != nil {
					t.Fatal(err)
				}
				if len(p) > tc.size {
					t.Fatalf("oversized reply %d > %d", len(p), tc.size)
				}
				if p[0] == gattData {
					result = append(result, p[1:]...)
				} else {
					time.Sleep(time.Millisecond)
				}
			}
			if err := <-sent; err != nil || !bytes.Equal(result, payload) {
				t.Fatalf("outgoing record: %v", err)
			}
			received := make(chan []byte, 1)
			go func() {
				b := make([]byte, len(payload))
				_, err := io.ReadFull(conn, b)
				if err != nil {
					received <- nil
				} else {
					received <- b
				}
			}()
			for start := 0; start < len(payload); {
				end := min(start+tc.size-1, len(payload))
				p := append([]byte{gattData}, payload[start:end]...)
				for {
					err := rx.WriteValue(":1.2", p, opts)
					if err == nil {
						break
					}
					if err.Name != "org.bluez.Error.InProgress" {
						t.Fatal(err)
					}
					time.Sleep(time.Millisecond)
				}
				start = end
			}
			if !bytes.Equal(<-received, payload) {
				t.Fatal("incoming record truncated")
			}
			if err := rx.WriteValue(":1.2", append([]byte{gattData}, make([]byte, tc.size)...), opts); err == nil {
				t.Fatal("accepted frame beyond negotiated limit")
			}
		})
	}
}
