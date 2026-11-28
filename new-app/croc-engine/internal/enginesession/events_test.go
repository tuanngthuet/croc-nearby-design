package enginesession

import (
	"testing"
)

func TestEventBusTerminalNeverDroppedWhenProgressFull(t *testing.T) {
	bus := NewEventBus(2)

	// Flood progress events beyond capacity (2).
	for i := 0; i < 10; i++ {
		bus.Emit(EventEnvelope{
			Type:       EventTransferProgress,
			TransferID: "tr_1",
			AttemptID:  "at_1",
			Payload: ProgressPayload{
				BytesTransferred: int64(i * 100),
				BytesTotal:       1000,
			},
		})
	}

	// Emit terminal event.
	bus.Emit(EventEnvelope{
		Type:       EventTransferCompleted,
		TransferID: "tr_1",
		AttemptID:  "at_1",
		Payload:    CompletedPayload{Route: "croc_code", FilesCount: 1, BytesTotal: 1000},
	})

	events := bus.PollBatch(50)
	if len(events) != 3 {
		t.Fatalf("expected 2 coalesced progress + 1 completed = 3 events, got %d", len(events))
	}
	if events[len(events)-1].Type != EventTransferCompleted {
		t.Fatalf("expected last event to be completed, got %s", events[len(events)-1].Type)
	}
	for i := 1; i < len(events); i++ {
		if events[i].Sequence <= events[i-1].Sequence {
			t.Fatalf("sequences not strictly increasing: %d <= %d", events[i].Sequence, events[i-1].Sequence)
		}
	}
}

func TestManagerSingleActiveTransferAndIdempotentCancel(t *testing.T) {
	m := NewManager()
	defer m.Shutdown()

	h1, err := m.StartTransfer()
	if err != nil {
		t.Fatalf("unexpected error starting first transfer: %v", err)
	}

	// Second transfer while first is running must fail with ErrTransferInProgress.
	_, err2 := m.StartTransfer()
	if err2 == nil || err2.Code != ErrTransferInProgress {
		t.Fatalf("expected ErrTransferInProgress, got %+v", err2)
	}

	// Cancel with mismatched ID must return false.
	if m.Cancel("tr_wrong") {
		t.Fatalf("expected Cancel with wrong ID to return false")
	}

	// Cancel with matching ID must succeed and be idempotent.
	if !m.Cancel(h1.TransferID) {
		t.Fatalf("expected Cancel with matching ID to return true")
	}
	if !m.Cancel(h1.TransferID) {
		t.Fatalf("expected repeated Cancel to still return true while active")
	}

	h1.EmitTerminal(EventEnvelope{Type: EventTransferCancelled})
	h1.EmitTerminal(EventEnvelope{Type: EventTransferFailed})

	events := m.Bus().PollBatch(10)
	if len(events) != 1 || events[0].Type != EventTransferCancelled {
		t.Fatalf("expected exactly 1 terminal event (cancelled), got %+v", events)
	}
}
