package nearby

import (
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/croc-nearby/core/crocadapter"
	"github.com/croc-nearby/core/policy"
	"github.com/croc-nearby/core/session"
)

// PeerSendRequest describes a Nearby send operation to a discovered peer.
type PeerSendRequest struct {
	PeerID        string   `json:"peer_id,omitempty"`
	LANAddr       string   `json:"lan_addr,omitempty"`
	ClassicAddr   string   `json:"classic_addr,omitempty"`
	Paths         []string `json:"paths"`
	OfflineOnly   bool     `json:"offline_only,omitempty"`
	RelayAddress  string   `json:"relay_address,omitempty"`
	RelayPorts    string   `json:"relay_ports,omitempty"`
	RelayPassword string   `json:"relay_password,omitempty"`
}

// ExecuteSendToPeer runs the Nearby transport policy (LAN -> croc relay -> Bluetooth Classic).
func ExecuteSendToPeer(h *session.TransferHandle, id *session.DeviceIdentity, req PeerSendRequest) {
	if len(req.Paths) == 0 {
		h.EmitTerminal(session.EventEnvelope{
			Type: session.EventTransferFailed,
			Error: &session.StructuredError{
				Code:      session.ErrInvalidArgument,
				Message:   "no files provided for nearby transfer",
				Retryable: false,
			},
		})
		return
	}

	h.Emit(session.EventEnvelope{
		Type: session.EventTransferState,
		Payload: session.StatePayload{
			State: session.StatePreparing,
		},
	})

	manifest, localMap, _, err := BuildManifest(h.TransferID, req.Paths)
	if err != nil {
		h.EmitTerminal(session.EventEnvelope{
			Type: session.EventTransferFailed,
			Error: &session.StructuredError{
				Code:      session.ErrPathInvalid,
				Message:   err.Error(),
				Retryable: false,
			},
		})
		return
	}

	routes := policy.PlannedRoutes(policy.RouteCandidate{
		PeerID:      req.PeerID,
		LANDataAddr: req.LANAddr,
		ClassicAddr: req.ClassicAddr,
		OfflineOnly: req.OfflineOnly,
	})

	var lastErr *session.StructuredError
	for _, route := range routes {
		if h.Ctx.Err() != nil {
			h.EmitTerminal(session.EventEnvelope{
				Type: session.EventTransferCancelled,
				Error: &session.StructuredError{
					Code:      session.ErrCancelled,
					Message:   "transfer cancelled",
					Retryable: true,
				},
			})
			return
		}

		h.Emit(session.EventEnvelope{
			Type: session.EventTransferState,
			Payload: session.StatePayload{
				State: session.StateConnecting,
				Route: route,
			},
		})

		switch route {
		case policy.RouteLANDirect:
			sErr := attemptStreamRoute(h, id, route, func() (net.Conn, error) {
				return policy.DialLANStream(h.Ctx, req.LANAddr, policy.DefaultLANTimeout)
			}, manifest, localMap)
			if sErr == nil {
				return
			}
			lastErr = sErr
			if !policy.ShouldFallback(sErr.Code) {
				h.EmitTerminal(session.EventEnvelope{
					Type:  session.EventTransferFailed,
					Error: sErr,
				})
				return
			}

		case policy.RouteCrocRelay:
			// Relay fallback uses croc core with a fresh CSPRNG share code.
			crocadapter.ExecuteSend(h, crocadapter.SendRequest{
				Paths:         req.Paths,
				RelayAddress:  req.RelayAddress,
				RelayPorts:    req.RelayPorts,
				RelayPassword: req.RelayPassword,
				DisableLocal:  true,
			})
			return

		case policy.RouteBluetoothClassic:
			sErr := attemptStreamRoute(h, id, route, func() (net.Conn, error) {
				return policy.DialClassicStream(req.ClassicAddr, policy.DefaultClassicTimeout)
			}, manifest, localMap)
			if sErr == nil {
				return
			}
			lastErr = sErr
		}
	}

	if lastErr == nil {
		lastErr = &session.StructuredError{
			Code:      session.ErrRouteTimeout,
			Message:   "all nearby routes exhausted",
			Retryable: true,
		}
	}
	h.EmitTerminal(session.EventEnvelope{
		Type:  session.EventTransferFailed,
		Error: lastErr,
	})
}

func attemptStreamRoute(
	h *session.TransferHandle,
	id *session.DeviceIdentity,
	route string,
	dialFn func() (net.Conn, error),
	manifest *TransferManifest,
	localMap map[int]string,
) *session.StructuredError {
	rawConn, err := dialFn()
	if err != nil {
		return classifyNearbyError(err)
	}
	defer rawConn.Close()

	tlsConn, remotePeerID, sas, err := id.HandshakeTLS(rawConn, true, 10*time.Second)
	if err != nil {
		return &session.StructuredError{
			Code:      session.ErrAuthFailed,
			Message:   fmt.Sprintf("TLS 1.3 handshake failed: %v", err),
			Retryable: false,
		}
	}
	defer tlsConn.Close()

	h.Emit(session.EventEnvelope{
		Type: session.EventTransferStatus,
		Payload: session.StatusPayload{
			Notice: fmt.Sprintf("SAS:%s Peer:%s", sas, remotePeerID[:12]),
		},
	})

	h.Emit(session.EventEnvelope{
		Type: session.EventTransferState,
		Payload: session.StatePayload{
			State: session.StateTransferring,
			Route: route,
		},
	})

	lastSample := time.Now()
	var lastBytes int64
	err = SendStream(tlsConn, manifest, localMap, func(fileIdx int, fileName string, verifiedBytes int64, totalBytes int64) {
		now := time.Now()
		elapsed := now.Sub(lastSample).Seconds()
		var speed float64
		if elapsed > 0 && verifiedBytes >= lastBytes {
			speed = float64(verifiedBytes-lastBytes) / elapsed
		}
		lastSample, lastBytes = now, verifiedBytes

		h.Emit(session.EventEnvelope{
			Type: session.EventTransferProgress,
			Payload: session.ProgressPayload{
				Route:            route,
				Phase:            "transferring",
				TotalFiles:       len(manifest.Files),
				CurrentFileIndex: fileIdx,
				CurrentFile:      fileName,
				BytesTransferred: verifiedBytes,
				BytesTotal:       totalBytes,
				SpeedBytesPerSec: speed,
			},
		})
	})
	if err != nil {
		return classifyNearbyError(err)
	}

	h.EmitTerminal(session.EventEnvelope{
		Type: session.EventTransferCompleted,
		Payload: session.CompletedPayload{
			Route:      route,
			FilesCount: len(manifest.Files),
			BytesTotal: manifest.TotalBytes,
		},
	})
	return nil
}

func classifyNearbyError(err error) *session.StructuredError {
	msg := err.Error()
	lower := strings.ToLower(msg)
	switch {
	case strings.Contains(lower, "source_changed"):
		return &session.StructuredError{Code: session.ErrSourceChanged, Message: msg, Retryable: false}
	case strings.Contains(lower, "checksum_mismatch"):
		return &session.StructuredError{Code: session.ErrChecksumMismatch, Message: msg, Retryable: false}
	case strings.Contains(lower, "path_invalid"):
		return &session.StructuredError{Code: session.ErrPathInvalid, Message: msg, Retryable: false}
	case strings.Contains(lower, "unsupported_capability"):
		return &session.StructuredError{Code: session.ErrUnsupportedCap, Message: msg, Retryable: false}
	case strings.Contains(lower, "permission_denied"):
		return &session.StructuredError{Code: session.ErrPermissionDenied, Message: msg, Retryable: false}
	default:
		return &session.StructuredError{Code: session.ErrRouteTimeout, Message: msg, Retryable: true}
	}
}
