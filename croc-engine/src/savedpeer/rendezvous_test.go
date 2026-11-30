package savedpeer

import (
	"bytes"
	"encoding/json"
	"github.com/schollz/croc/v11/src/comm"
	"github.com/schollz/croc/v11/src/crypt"
	"net"
	"testing"
	"time"
)

func TestTimeRoomUsesFullPairSecretAndPinnedSlot(t *testing.T) {
	p := Peer{ID: UUID(), PairID: Binding("pair"), Key: bytes.Repeat([]byte{1}, 32)}
	c := ControlFor(p)
	a, b := TimeSlot(time.Unix(59, 0)), TimeSlot(time.Unix(60, 0))
	if a+1 != b {
		t.Fatal("wrong thirty-second slots")
	}
	room := TimeRoom(c, a)
	if len(room) != 64 || room == TimeRoom(c, b) || bytes.Equal(c.Key, p.Key) {
		t.Fatal("room or control key derivation failed")
	}
	other := ControlFor(Peer{PairID: p.PairID, Key: bytes.Repeat([]byte{2}, 32)})
	if room == TimeRoom(other, a) {
		t.Fatal("room does not depend on the saved secret")
	}
	request := UUID()
	if Room(p, request, a) == Room(p, request, b) || Room(p, request, a) == Room(p, UUID(), a) {
		t.Fatal("file rooms must bind both the pinned time step and a fresh transfer")
	}
}
func TestControlSessionRejectsReplayedRecords(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	key := bytes.Repeat([]byte{7}, 32)
	receiver := &ControlSession{Conn: comm.New(b), key: key, remote: "peer"}
	raw, _ := json.Marshal(controlRecord{1, "peer", map[string]string{"ping": "1"}})
	sealed, _ := crypt.Encrypt(raw, key)
	done := make(chan struct{})
	go func() { defer close(done); c := comm.New(a); c.Send(sealed); c.Send(sealed) }()
	if _, err := receiver.Receive(); err != nil {
		t.Fatal(err)
	}
	if _, err := receiver.Receive(); err == nil {
		t.Fatal("replayed record was accepted")
	}
	<-done
}
