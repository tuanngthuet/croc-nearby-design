package session

import (
	"context"
	"fmt"
	"strconv"
	"sync"
	"sync/atomic"
)

// TransferHandle represents an active or finished transfer task managed by core.
type TransferHandle struct {
	TransferID string
	AttemptID  string
	Ctx        context.Context
	Cancel     context.CancelFunc

	bus      *EventBus
	finished atomic.Bool
	termOnce sync.Once
}

// Emit sends an event tagged with this handle's TransferID and AttemptID.
func (h *TransferHandle) Emit(ev EventEnvelope) {
	ev.TransferID = h.TransferID
	ev.AttemptID = h.AttemptID
	h.bus.Emit(ev)
}

// EmitTerminal guarantees a terminal event is emitted at most once for this attempt.
func (h *TransferHandle) EmitTerminal(ev EventEnvelope) {
	h.termOnce.Do(func() {
		ev.TransferID = h.TransferID
		ev.AttemptID = h.AttemptID
		h.bus.Emit(ev)
	})
}

// Manager coordinates transfer lifecycle and event delivery.
type Manager struct {
	bus *EventBus

	mu          sync.Mutex
	active      *TransferHandle
	transferSeq atomic.Uint64
	attemptSeq  atomic.Uint64
	shuttingDn  atomic.Bool
}

// NewManager creates a new session Manager.
func NewManager() *Manager {
	return &Manager{
		bus: NewEventBus(64),
	}
}

// Bus returns the underlying event bus.
func (m *Manager) Bus() *EventBus {
	return m.bus
}

// StartTransfer allocates a new TransferHandle if no transfer is currently running.
func (m *Manager) StartTransfer() (*TransferHandle, *StructuredError) {
	if m.shuttingDn.Load() {
		return nil, &StructuredError{
			Code:      ErrInternal,
			Message:   "core is shutting down",
			Retryable: false,
		}
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if m.active != nil && !m.active.finished.Load() {
		return nil, &StructuredError{
			Code:      ErrTransferInProgress,
			Message:   "a transfer is already in progress",
			Retryable: true,
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	h := &TransferHandle{
		TransferID: "tr_" + strconv.FormatUint(m.transferSeq.Add(1), 10),
		AttemptID:  "at_" + strconv.FormatUint(m.attemptSeq.Add(1), 10),
		Ctx:        ctx,
		Cancel:     cancel,
		bus:        m.bus,
	}
	m.active = h
	return h, nil
}

// Run executes fn asynchronously under panic recovery and ensures finished state + cancellation cleanup.
func (m *Manager) Run(h *TransferHandle, fn func(h *TransferHandle)) {
	go func() {
		defer h.Cancel()
		defer h.finished.Store(true)
		defer func() {
			if r := recover(); r != nil {
				h.EmitTerminal(EventEnvelope{
					Type: EventTransferFailed,
					Error: &StructuredError{
						Code:      ErrInternal,
						Message:   fmt.Sprintf("core panic: %v", r),
						Retryable: true,
					},
				})
			}
		}()
		fn(h)
	}()
}

// Cancel cancels the active transfer if transferID is empty or matches the active TransferID.
// Cancel is idempotent.
func (m *Manager) Cancel(transferID string) bool {
	m.mu.Lock()
	h := m.active
	m.mu.Unlock()

	if h == nil || h.finished.Load() {
		return false
	}
	if transferID != "" && transferID != h.TransferID {
		return false
	}
	h.Cancel()
	return true
}

// Shutdown cancels any active transfer and closes the event bus.
func (m *Manager) Shutdown() {
	m.shuttingDn.Store(true)
	m.mu.Lock()
	h := m.active
	m.mu.Unlock()
	if h != nil {
		h.Cancel()
	}
	m.bus.Close()
}
