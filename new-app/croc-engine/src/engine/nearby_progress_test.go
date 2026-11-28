package engine

import (
	"math"
	"testing"
	"time"

	"github.com/schollz/croc/v11/internal/enginesession"
)

func TestNearbySpeedExcludesResumedBytes(t *testing.T) {
	node := New()
	t.Cleanup(node.Shutdown)
	handle, err := node.transfers.StartTransfer()
	if err != nil {
		t.Fatal(err)
	}
	progress := nearbyProgress(handle, wifiDirectRoute)
	const resumed = int64(1 << 30)
	const fresh = int64(1024)
	progress(resumed, resumed+fresh, resumed)
	first := node.PollEvents(1)[0].Payload.(enginesession.ProgressPayload)
	if first.SpeedBytesPerSec != 0 || first.ResumedBytes != resumed {
		t.Fatalf("resume-only progress reported network throughput: %+v", first)
	}
	time.Sleep(10 * time.Millisecond)
	progress(resumed+fresh, resumed+fresh, resumed)
	last := node.PollEvents(1)[0].Payload.(enginesession.ProgressPayload)
	if last.SpeedBytesPerSec <= 0 || last.SpeedBytesPerSec > float64(fresh)/0.01 ||
		math.IsInf(last.SpeedBytesPerSec, 0) || math.IsNaN(last.SpeedBytesPerSec) {
		t.Fatalf("speed included resumed bytes or invalid duration: %+v", last)
	}
	if last.BytesTransferred != resumed+fresh || last.Route != wifiDirectRoute {
		t.Fatalf("speed calculation changed verified progress: %+v", last)
	}
}
