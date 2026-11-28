package engine

import (
	"errors"
	"os"
	"testing"

	"github.com/schollz/croc/v11/internal/enginesession"
	"github.com/schollz/croc/v11/internal/nearby"
)

func TestWiFiDirectNegotiationIsNotReportedAsUnsupportedHardware(t *testing.T) {
	for _, test := range []struct {
		cause error
		code  enginesession.ErrorCode
		retry bool
	}{
		{nearby.ErrWiFiDirectUnavailable, enginesession.ErrUnsupportedCap, true},
		{errors.Join(nearby.ErrWiFiDirectUnavailable, nearby.ErrWiFiDirectNegotiation), "route_disconnected", true},
		{errors.Join(nearby.ErrWiFiDirectUnavailable, nearby.ErrWiFiDirectNegotiation, os.ErrDeadlineExceeded), enginesession.ErrRouteTimeout, true},
		{nearby.ErrAuthentication, enginesession.ErrAuthFailed, false},
	} {
		e := New()
		h, err := e.transfers.StartTransfer()
		if err != nil {
			t.Fatal(err)
		}
		emitNearbyFailure(h, test.cause)
		event := waitEvent(t, e, enginesession.EventTransferFailed)
		if event.Error == nil || event.Error.Code != test.code || event.Error.Retryable != test.retry {
			t.Fatalf("%v: %+v", test.cause, event.Error)
		}
		e.Shutdown()
	}
}
