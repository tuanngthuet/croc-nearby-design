package crocadapter

import (
	"errors"
	"testing"

	"github.com/croc-nearby/core/session"
)

func TestGenerateShareCodeAndQR(t *testing.T) {
	code := GenerateShareCode()
	if len(code) < 6 {
		t.Fatalf("expected non-trivial share code, got %q", code)
	}

	qr, err := EncodeQR(WebReceiveURL(code))
	if err != nil {
		t.Fatalf("EncodeQR failed: %v", err)
	}
	if qr.Size <= 0 || len(qr.Modules) != qr.Size*qr.Size {
		t.Fatalf("invalid QR matrix: size=%d len=%d", qr.Size, len(qr.Modules))
	}
}

func TestClassifyCrocError(t *testing.T) {
	cases := []struct {
		err       error
		wantCode  session.ErrorCode
		wantRetry bool
	}{
		{errors.New("dial tcp: connection refused"), session.ErrRelayUnavailable, true},
		{errors.New("no space left on device"), session.ErrDiskFull, false},
		{errors.New("pake handshake failed"), session.ErrChecksumMismatch, true},
		{errors.New("permission denied"), session.ErrPermissionDenied, false},
	}
	for _, tc := range cases {
		gotCode, gotRetry := ClassifyCrocError(tc.err)
		if gotCode != tc.wantCode || gotRetry != tc.wantRetry {
			t.Errorf("ClassifyCrocError(%v) = (%s, %v), want (%s, %v)",
				tc.err, gotCode, gotRetry, tc.wantCode, tc.wantRetry)
		}
	}
}
