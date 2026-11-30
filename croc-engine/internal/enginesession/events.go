package enginesession

import (
	"sync"
	"sync/atomic"
)

const APIVersion = 1

// EventType identifies an envelope event emitted by core.
type EventType string

const (
	EventTransferCodeReady EventType = "transfer.code_ready"
	EventTransferState     EventType = "transfer.state"
	EventTransferProgress  EventType = "transfer.progress"
	EventTransferStatus    EventType = "transfer.status"
	EventTransferCompleted EventType = "transfer.completed"
	EventTransferFailed    EventType = "transfer.failed"
	EventTransferCancelled EventType = "transfer.cancelled"
)

// TaskState represents the lifecycle of a file transfer task.
type TaskState string

const (
	StateQueued             TaskState = "queued"
	StatePreparing          TaskState = "preparing"
	StateAwaitingPeer       TaskState = "awaiting_peer"
	StateAwaitingAcceptance TaskState = "awaiting_acceptance"
	StateConnecting         TaskState = "connecting"
	StateTransferring       TaskState = "transferring"
	StateVerifying          TaskState = "verifying"
	StateCompleted          TaskState = "completed"
	StateRejected           TaskState = "rejected"
	StateCancelled          TaskState = "cancelled"
	StateFailed             TaskState = "failed"
)

// ErrorCode represents stable error codes defined in the design spec.
type ErrorCode string

const (
	ErrNone               ErrorCode = ""
	ErrPermissionDenied   ErrorCode = "permission_denied"
	ErrRadioOff           ErrorCode = "radio_off"
	ErrUnsupportedCap     ErrorCode = "unsupported_capability"
	ErrPeerExpired        ErrorCode = "peer_expired"
	ErrAuthFailed         ErrorCode = "authentication_failed"
	ErrRequestRejected    ErrorCode = "request_rejected"
	ErrRouteTimeout       ErrorCode = "route_timeout"
	ErrRelayUnavailable   ErrorCode = "relay_unavailable"
	ErrDiskFull           ErrorCode = "disk_full"
	ErrSourceChanged      ErrorCode = "source_changed"
	ErrPathInvalid        ErrorCode = "path_invalid"
	ErrChecksumMismatch   ErrorCode = "checksum_mismatch"
	ErrCancelled          ErrorCode = "cancelled"
	ErrInvalidArgument    ErrorCode = "invalid_argument"
	ErrTransferInProgress ErrorCode = "transfer_in_progress"
	ErrInternal           ErrorCode = "internal_error"
)

// StructuredError carries a stable code, sanitized technical message, and retryable flag.
type StructuredError struct {
	Code      ErrorCode `json:"code"`
	Message   string    `json:"message"`
	Retryable bool      `json:"retryable"`
}

// EventEnvelope is the versioned event payload delivered to the UI/FFI layer.
type EventEnvelope struct {
	APIVersion int              `json:"api_version"`
	Sequence   uint64           `json:"sequence"`
	Type       EventType        `json:"type"`
	SessionID  string           `json:"session_id,omitempty"`
	TransferID string           `json:"transfer_id"`
	AttemptID  string           `json:"attempt_id"`
	Payload    any              `json:"payload,omitempty"`
	Error      *StructuredError `json:"error,omitempty"`
}

// ProgressPayload is carried by EventTransferProgress.
type ProgressPayload struct {
	Route            string  `json:"route"`
	Phase            string  `json:"phase"` // "waiting" | "transferring"
	TotalFiles       int     `json:"total_files"`
	CurrentFileIndex int     `json:"current_file_index"`
	CurrentFile      string  `json:"current_file,omitempty"`
	BytesTransferred int64   `json:"bytes_transferred"`
	BytesTotal       int64   `json:"bytes_total"`
	ResumedBytes     int64   `json:"resumed_bytes,omitempty"`
	SpeedBytesPerSec float64 `json:"speed_bps"`
}

// CodeReadyPayload is carried by EventTransferCodeReady.
type CodeReadyPayload struct {
	CodePhrase string `json:"code_phrase"`
}

// StatePayload is carried by EventTransferState.
type StatePayload struct {
	State TaskState `json:"state"`
	Route string    `json:"route,omitempty"`
}

// StatusPayload is carried by EventTransferStatus (e.g., reconnecting).
type StatusPayload struct {
	Notice string `json:"notice"`
}

// CompletedPayload is carried by EventTransferCompleted.
type CompletedPayload struct {
	SavedRequestID string   `json:"saved_request_id,omitempty"`
	PeerKind       string   `json:"peer_kind,omitempty"`
	Route          string   `json:"route"`
	FilesCount     int      `json:"files_count"`
	BytesTotal     int64    `json:"bytes_total"`
	DestinationDir string   `json:"destination_dir,omitempty"`
	ReceivedFiles  []string `json:"received_files,omitempty"`
	TextContent    string   `json:"text_content,omitempty"`
}

// EventBus orders events with a monotonic sequence number.
// Progress events are coalesced/dropped when the bounded queue is full,
// whereas critical/terminal events are queued in a reliable slice so they are never lost.
type EventBus struct {
	seq      atomic.Uint64
	mu       sync.Mutex
	critical []EventEnvelope
	progress []EventEnvelope
	maxProg  int
	closed   bool
}

// NewEventBus creates a bounded event bus.
func NewEventBus(maxProgressQueue int) *EventBus {
	if maxProgressQueue <= 0 {
		maxProgressQueue = 64
	}
	return &EventBus{
		maxProg: maxProgressQueue,
	}
}

// Emit appends an event to the bus. Critical/terminal events are never dropped.
func (b *EventBus) Emit(ev EventEnvelope) {
	ev.APIVersion = APIVersion

	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return
	}

	ev.Sequence = b.seq.Add(1)
	if ev.Type == EventTransferProgress {
		if len(b.progress) >= b.maxProg {
			// Coalesce by dropping the oldest progress event.
			b.progress = append(b.progress[1:], ev)
		} else {
			b.progress = append(b.progress, ev)
		}
		return
	}

	b.critical = append(b.critical, ev)
}

// PollBatch returns up to limit queued events, prioritizing critical events in order
// and merging progress events by sequence number.
func (b *EventBus) PollBatch(limit int) []EventEnvelope {
	if limit <= 0 {
		limit = 32
	}
	b.mu.Lock()
	defer b.mu.Unlock()

	if len(b.critical) == 0 && len(b.progress) == 0 {
		return nil
	}

	out := make([]EventEnvelope, 0, min(limit, len(b.critical)+len(b.progress)))
	for len(out) < limit && (len(b.critical) > 0 || len(b.progress) > 0) {
		switch {
		case len(b.critical) == 0:
			out = append(out, b.progress[0])
			b.progress = b.progress[1:]
		case len(b.progress) == 0:
			out = append(out, b.critical[0])
			b.critical = b.critical[1:]
		case b.critical[0].Sequence <= b.progress[0].Sequence:
			out = append(out, b.critical[0])
			b.critical = b.critical[1:]
		default:
			out = append(out, b.progress[0])
			b.progress = b.progress[1:]
		}
	}
	return out
}

// Close marks the bus closed so no further events are accepted.
func (b *EventBus) Close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closed = true
}
