package croc

import "time"

// A short reorder grace avoids mistaking normal UDP reordering for reference
// loss. It never waits for retransmission, and keyframes bypass missing frames.
type MediaReorder struct {
	frames map[uint64]*MediaFrame
	last   uint64
}

func (r *MediaReorder) Push(f *MediaFrame) bool {
	if f.ID <= r.last {
		return false
	}
	if r.frames == nil {
		r.frames = make(map[uint64]*MediaFrame)
	}
	if _, ok := r.frames[f.ID]; ok {
		return false
	}
	if len(r.frames) >= 8 {
		return false
	}
	r.frames[f.ID] = f
	return true
}
func (r *MediaReorder) Next(now time.Time) *MediaFrame {
	if len(r.frames) == 0 {
		return nil
	}
	next := r.last + 1
	frame := r.frames[next]
	if frame == nil {
		var lowest uint64
		for id := range r.frames {
			if lowest == 0 || id < lowest {
				lowest = id
			}
		}
		frame = r.frames[lowest]
		if r.last != 0 && frame.Flags&1 == 0 && now.Sub(frame.QueuedAt) < 20*time.Millisecond && len(r.frames) < 4 {
			return nil
		}
		next = lowest
	}
	delete(r.frames, next)
	r.last = next
	return frame
}
