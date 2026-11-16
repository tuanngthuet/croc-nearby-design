package engine

// Queue-delay / bounded-in-flight adaptation follows the approach documented
// by AirHand (sqlpxc/airhand, MIT, a608bb3022b98c1eefdb8749a381b2457d86c4c6).
// This implementation runs inside Croc and retains its QUIC DATAGRAM transport.
import (
	"math"
	"time"

	"github.com/schollz/croc/v11/src/croc"
)

type mediaSent struct {
	id    uint64
	at    time.Time
	bytes int
}
type mediaFlow struct {
	pending      []mediaSent
	bytes        int
	epoch        time.Time
	minDelay     float64
	delayEpoch   time.Time
	queueMS      float64
	rttMS        float64
	minRTT       float64
	jitterMS     float64
	lastDelay    float64
	lastCut      time.Time
	lastRaise    time.Time
	lastFeedback croc.MediaFeedback
	usedBPS      float64
	target       int
	congested    int
}

func newMediaFlow(now time.Time) mediaFlow {
	return mediaFlow{epoch: now, minDelay: math.Inf(1), target: croc.MediaInitialBitrate, lastRaise: now}
}
func (f *mediaFlow) sent(id uint64, bytes int, now time.Time) {
	f.pending = append(f.pending, mediaSent{id, now, bytes})
	f.bytes += bytes
}
func (f *mediaFlow) expire(now time.Time) {
	for len(f.pending) > 0 && now.Sub(f.pending[0].at) > 750*time.Millisecond {
		f.bytes -= f.pending[0].bytes
		f.pending = f.pending[1:]
	}
}
func (f *mediaFlow) window() int {
	rtt := f.minRTT
	if rtt <= 0 {
		rtt = 40
	}
	return max(64<<10, min(4<<20, int(float64(f.target)/8*(rtt+50)/1000)))
}
func (f *mediaFlow) blocked(now time.Time) bool {
	f.expire(now)
	return len(f.pending) >= 16 || f.bytes > f.window()
}
func (f *mediaFlow) feedback(p croc.MediaFeedback, now time.Time) {
	if p.Frame <= f.lastFeedback.Frame && p.Missing == f.lastFeedback.Missing && p.LocalDrops == f.lastFeedback.LocalDrops {
		return
	}
	if p.ArrivedUS > f.lastFeedback.ArrivedUS && p.Bytes >= f.lastFeedback.Bytes && f.lastFeedback.Frame != 0 {
		rate := float64(p.Bytes-f.lastFeedback.Bytes) * 8 * 1e6 / float64(p.ArrivedUS-f.lastFeedback.ArrivedUS)
		if f.usedBPS == 0 {
			f.usedBPS = rate
		} else {
			f.usedBPS = .8*f.usedBPS + .2*rate
		}
	}
	var ack *mediaSent
	for i := range f.pending {
		if f.pending[i].id == p.Frame {
			v := f.pending[i]
			ack = &v
			break
		}
	}
	if ack != nil {
		rtt := float64(now.Sub(ack.at).Microseconds()) / 1000
		if f.rttMS == 0 {
			f.rttMS = rtt
		} else {
			f.rttMS = .875*f.rttMS + .125*rtt
		}
		if f.minRTT == 0 || rtt < f.minRTT {
			f.minRTT = rtt
		}
		delay := float64(p.ArrivedUS) - float64(ack.at.Sub(f.epoch).Microseconds())
		if f.delayEpoch.IsZero() || now.Sub(f.delayEpoch) > 10*time.Second {
			f.minDelay = delay
			f.delayEpoch = now
		}
		if delay < f.minDelay {
			f.minDelay = delay
		}
		queue := math.Max(0, (delay-f.minDelay)/1000)
		f.jitterMS = .875*f.jitterMS + .125*math.Abs(queue-f.lastDelay)
		f.lastDelay = queue
		f.queueMS = .7*f.queueMS + .3*queue
	}
	for len(f.pending) > 0 && f.pending[0].id <= p.Frame {
		f.bytes -= f.pending[0].bytes
		f.pending = f.pending[1:]
	}
	// Missing compressed frames and decoder-queue drops are separate signals.
	// Never count the same cumulative loss again on each feedback report.
	if p.Received < f.lastFeedback.Received || p.Missing < f.lastFeedback.Missing || p.LocalDrops < f.lastFeedback.LocalDrops {
		f.lastFeedback = p
		return
	}
	received := p.Received - f.lastFeedback.Received
	missing := p.Missing - f.lastFeedback.Missing
	local := p.LocalDrops - f.lastFeedback.LocalDrops
	loss := float64(missing) / float64(max(uint64(1), received+missing))
	if f.queueMS > 30 || loss > .08 || local > 2 {
		f.congested++
	} else {
		f.congested = 0
	}
	if (f.congested >= 2 || loss > .15) && now.Sub(f.lastCut) >= time.Second {
		f.target = max(croc.MediaMinBitrate, f.target*4/5)
		f.lastCut = now
		f.lastRaise = now
		f.congested = 0
	} else if f.queueMS < 10 && loss < .02 && local == 0 && received > 0 && f.usedBPS >= float64(f.target)/2 && now.Sub(f.lastRaise) >= time.Second {
		f.target = min(croc.MediaMaxBitrate, f.target+max(100000, f.target/12))
		f.lastRaise = now
	}
	f.lastFeedback = p
}

func (f *mediaFlow) abandon(id uint64) {
	for i, packet := range f.pending {
		if packet.id == id {
			f.bytes -= packet.bytes
			f.pending = append(f.pending[:i], f.pending[i+1:]...)
			return
		}
	}
}
