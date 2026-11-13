package engine

import (
	"sync"
	"time"

	"github.com/schollz/croc/v11/internal/enginesession"
	"github.com/schollz/croc/v11/src/croc"
)

type fileProgress struct {
	transfer *enginesession.TransferHandle
	route    string
	mu       sync.Mutex
	files    []progressEntry
	total    int64
	bytes    int64
	started  time.Time
	reported time.Time
}

type progressEntry struct {
	size int64
	done int64
}

func (p *fileProgress) setFiles(files []croc.FileInfo) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.files != nil {
		return
	}
	p.files = make([]progressEntry, len(files))
	for i, file := range files {
		p.files[i].size = file.Size
		p.total += file.Size
	}
}

func (p *fileProgress) observe(index int, value int64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if index < 0 || index >= len(p.files) || value <= p.files[index].done {
		return
	}
	entry := &p.files[index]
	count := min(value, entry.size)
	p.bytes += count - entry.done
	entry.done = count
	now := time.Now()
	if p.started.IsZero() {
		p.started = now
	}
	if now.Sub(p.reported) < 125*time.Millisecond && p.bytes < p.total {
		return
	}
	p.reported = now
	var speed float64
	if elapsed := now.Sub(p.started).Seconds(); elapsed > 0 {
		speed = float64(p.bytes) / elapsed
	}
	route := p.route
	if route == "" {
		route = codeRoute
	}
	p.transfer.Emit(Event{
		Type: enginesession.EventTransferProgress,
		Payload: enginesession.ProgressPayload{
			Route: route, Phase: "transferring",
			TotalFiles: len(p.files), CurrentFileIndex: index,
			BytesTransferred: p.bytes, BytesTotal: p.total, SpeedBytesPerSec: speed,
		},
	})
}
