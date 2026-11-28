package engine

import (
	"github.com/schollz/croc/v11/src/croc"
	"testing"
	"time"
)

func TestMediaFlowUsesQueueDelayAndDoesNotRepeatLossCuts(t *testing.T) {
	now := time.Now()
	flow := newMediaFlow(now)
	for i := uint64(1); i <= 6; i++ {
		sent := now.Add(time.Duration(i) * time.Second)
		flow.sent(i, 100000, sent)
		// Clocks have an arbitrary constant offset. Only additional queue matters.
		delay := int64(10000)
		if i >= 3 {
			delay = 100000
		}
		p := croc.MediaFeedback{Frame: i, ArrivedUS: int64(i)*1000000 + delay, Bytes: i * 100000, Received: i}
		flow.feedback(p, sent.Add(100*time.Millisecond))
	}
	if flow.target >= croc.MediaInitialBitrate {
		t.Fatal("sustained queueing did not back off")
	}
	target := flow.target
	for i := 0; i < 20; i++ {
		flow.feedback(flow.lastFeedback, now.Add(time.Hour))
	}
	if flow.target != target {
		t.Fatal("same report repeatedly reduced bitrate")
	}
	if flow.bytes != 0 {
		t.Fatal("ACK did not release in-flight budget")
	}
}
func TestMediaFlowBoundsInflightAndIdleDoesNotRaiseBitrate(t *testing.T) {
	now := time.Now()
	flow := newMediaFlow(now)
	for i := uint64(1); i <= 17; i++ {
		flow.sent(i, 20000, now)
	}
	if !flow.blocked(now) {
		t.Fatal("unbounded in-flight data")
	}
	if flow.blocked(now.Add(time.Second)) {
		t.Fatal("lost frame permanently blocked sender")
	}
	for i := uint64(1); i < 10; i++ {
		at := now.Add(time.Duration(i) * time.Second)
		flow.sent(i, 100, at)
		flow.feedback(croc.MediaFeedback{Frame: i, ArrivedUS: int64(i) * 1000000, Bytes: i * 100, Received: i}, at.Add(20*time.Millisecond))
	}
	if flow.target != croc.MediaInitialBitrate {
		t.Fatal("idle screen is not evidence for more bandwidth")
	}
}
