package engine

import (
	"context"
	"errors"
	"net"

	"github.com/schollz/croc/v11/internal/nearby"
)

type NearbyPartialUsage = nearby.PartialUsage

// ManageNearbyPartials reports checkpoint storage or clears recognized sets
// after an explicit user request. Active receivers share the destination lock.
func (e *Engine) ManageNearbyPartials(ctx context.Context, directory string, clear bool) (NearbyPartialUsage, error) {
	if directory == "" {
		return NearbyPartialUsage{}, errors.New("Select a receive directory")
	}
	e.nearby.mu.Lock()
	closed := e.nearby.closed
	e.nearby.mu.Unlock()
	if closed {
		return NearbyPartialUsage{}, net.ErrClosed
	}
	if e.TransferActive() {
		return NearbyPartialUsage{}, errors.New("Finish or cancel the active transfer before managing partial files")
	}
	return nearby.ManagePartials(ctx, directory, clear)
}
