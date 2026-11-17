//go:build cgo
// +build cgo

package main

/*
#include <stdlib.h>
*/
import "C"

import (
	"encoding/json"
	"sync"
	"unsafe"

	"github.com/croc-nearby/core/crocadapter"
	"github.com/croc-nearby/core/discovery"
	"github.com/croc-nearby/core/nearby"
	"github.com/croc-nearby/core/platformio"
	"github.com/croc-nearby/core/session"
	"github.com/schollz/croc/v11/src/version"
)

const coreVersion = "0.2.0-phase1"

var (
	mgrMu  sync.Mutex
	mgr    *session.Manager
	disc   *discovery.Service
	devID  *session.DeviceIdentity
)

type initConfig struct {
	ExpectedAPIVersion int    `json:"expected_api_version"`
	DisplayName        string `json:"display_name,omitempty"`
}

func getManager() (*session.Manager, *session.StructuredError) {
	mgrMu.Lock()
	defer mgrMu.Unlock()
	if mgr == nil {
		return nil, &session.StructuredError{
			Code:      session.ErrInternal,
			Message:   "core not initialized; call AppCoreInit first",
			Retryable: false,
		}
	}
	return mgr, nil
}

//export AppCoreVersion
func AppCoreVersion() *C.char {
	b, _ := json.Marshal(map[string]any{
		"api_version":  session.APIVersion,
		"core_version": coreVersion,
		"croc_version": version.Version,
	})
	return C.CString(string(b))
}

//export AppCoreInit
func AppCoreInit(configJSON *C.char) *C.char {
	var cfg initConfig
	if configJSON != nil {
		raw := C.GoString(configJSON)
		if raw != "" {
			if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
				return marshalError(session.ErrInvalidArgument, "invalid init config: "+err.Error(), false)
			}
			if cfg.ExpectedAPIVersion != 0 && cfg.ExpectedAPIVersion != session.APIVersion {
				return marshalError(session.ErrUnsupportedCap, "C ABI api_version mismatch", false)
			}
		}
	}

	id, err := session.NewDeviceIdentity()
	if err != nil {
		return marshalError(session.ErrInternal, "identity init failed: "+err.Error(), false)
	}

	displayName := cfg.DisplayName
	if displayName == "" {
		displayName = "Croc Nearby Device"
	}

	mgrMu.Lock()
	if disc != nil {
		disc.Stop()
	}
	if mgr != nil {
		mgr.Shutdown()
	}
	mgr = session.NewManager()
	devID = id
	disc = discovery.NewService(
		displayName,
		discovery.DefaultUDPPort+1,
		discovery.CapFileSend|discovery.CapFileReceive|discovery.CapCrocRelay,
	)
	mgrMu.Unlock()

	b, _ := json.Marshal(map[string]any{
		"ok":          true,
		"api_version": session.APIVersion,
		"peer_id":     id.PeerID,
	})
	return C.CString(string(b))
}

//export AppCoreShutdown
func AppCoreShutdown() *C.char {
	mgrMu.Lock()
	m := mgr
	d := disc
	mgr = nil
	disc = nil
	mgrMu.Unlock()

	if d != nil {
		d.Stop()
	}
	if m != nil {
		m.Shutdown()
	}
	return C.CString(`{"ok":true}`)
}

//export DiscoveryStart
func DiscoveryStart(displayName *C.char) *C.char {
	mgrMu.Lock()
	d := disc
	mgrMu.Unlock()
	if d == nil {
		return marshalError(session.ErrInternal, "core not initialized", false)
	}
	if displayName != nil && C.GoString(displayName) != "" {
		d.SetDisplayName(C.GoString(displayName))
	}
	if err := d.Start(); err != nil {
		return marshalError(session.ErrRadioOff, "UDP discovery bind failed: "+err.Error(), true)
	}
	return C.CString(`{"ok":true}`)
}

//export DiscoveryStop
func DiscoveryStop() *C.char {
	mgrMu.Lock()
	d := disc
	mgrMu.Unlock()
	if d != nil {
		d.Stop()
	}
	return C.CString(`{"ok":true}`)
}

//export DiscoveryPeers
func DiscoveryPeers() *C.char {
	mgrMu.Lock()
	d := disc
	mgrMu.Unlock()
	if d == nil {
		return C.CString("[]")
	}
	peers := d.Peers()
	b, _ := json.Marshal(peers)
	return C.CString(string(b))
}

//export AppCoreCapabilities
func AppCoreCapabilities(offlineOnly C.int) *C.char {
	caps := platformio.RuntimeCapabilities(offlineOnly != 0)
	b, _ := json.Marshal(caps)
	return C.CString(string(b))
}

//export TransferSendToPeer
func TransferSendToPeer(reqJSON *C.char) *C.char {
	m, sErr := getManager()
	if sErr != nil {
		return marshalStructuredError(sErr)
	}
	mgrMu.Lock()
	id := devID
	mgrMu.Unlock()

	var req nearby.PeerSendRequest
	if reqJSON == nil || C.GoString(reqJSON) == "" {
		return marshalError(session.ErrInvalidArgument, "empty peer send request", false)
	}
	if err := json.Unmarshal([]byte(C.GoString(reqJSON)), &req); err != nil {
		return marshalError(session.ErrInvalidArgument, "invalid peer send request: "+err.Error(), false)
	}

	h, sErr := m.StartTransfer()
	if sErr != nil {
		return marshalStructuredError(sErr)
	}

	m.Run(h, func(h *session.TransferHandle) {
		nearby.ExecuteSendToPeer(h, id, req)
	})

	b, _ := json.Marshal(map[string]string{
		"transfer_id": h.TransferID,
		"attempt_id":  h.AttemptID,
	})
	return C.CString(string(b))
}

//export TransferSendByCode
func TransferSendByCode(reqJSON *C.char) *C.char {
	m, sErr := getManager()
	if sErr != nil {
		return marshalStructuredError(sErr)
	}

	var req crocadapter.SendRequest
	if reqJSON == nil || C.GoString(reqJSON) == "" {
		return marshalError(session.ErrInvalidArgument, "empty send request", false)
	}
	if err := json.Unmarshal([]byte(C.GoString(reqJSON)), &req); err != nil {
		return marshalError(session.ErrInvalidArgument, "invalid send request: "+err.Error(), false)
	}

	h, sErr := m.StartTransfer()
	if sErr != nil {
		return marshalStructuredError(sErr)
	}

	m.Run(h, func(h *session.TransferHandle) {
		crocadapter.ExecuteSend(h, req)
	})

	b, _ := json.Marshal(map[string]string{
		"transfer_id": h.TransferID,
		"attempt_id":  h.AttemptID,
	})
	return C.CString(string(b))
}

//export TransferReceiveByCode
func TransferReceiveByCode(reqJSON *C.char) *C.char {
	m, sErr := getManager()
	if sErr != nil {
		return marshalStructuredError(sErr)
	}

	var req crocadapter.ReceiveRequest
	if reqJSON == nil || C.GoString(reqJSON) == "" {
		return marshalError(session.ErrInvalidArgument, "empty receive request", false)
	}
	if err := json.Unmarshal([]byte(C.GoString(reqJSON)), &req); err != nil {
		return marshalError(session.ErrInvalidArgument, "invalid receive request: "+err.Error(), false)
	}

	h, sErr := m.StartTransfer()
	if sErr != nil {
		return marshalStructuredError(sErr)
	}

	m.Run(h, func(h *session.TransferHandle) {
		crocadapter.ExecuteReceive(h, req)
	})

	b, _ := json.Marshal(map[string]string{
		"transfer_id": h.TransferID,
		"attempt_id":  h.AttemptID,
	})
	return C.CString(string(b))
}

//export TransferCancel
func TransferCancel(transferID *C.char) C.int {
	m, sErr := getManager()
	if sErr != nil {
		return 0
	}
	var id string
	if transferID != nil {
		id = C.GoString(transferID)
	}
	if m.Cancel(id) {
		return 1
	}
	return 0
}

//export EventsPoll
func EventsPoll(maxEvents C.int) *C.char {
	m, sErr := getManager()
	if sErr != nil {
		return C.CString("[]")
	}
	events := m.Bus().PollBatch(int(maxEvents))
	if len(events) == 0 {
		return C.CString("[]")
	}
	b, _ := json.Marshal(events)
	return C.CString(string(b))
}

//export AppCoreQRCode
func AppCoreQRCode(text *C.char) *C.char {
	if text == nil {
		return marshalError(session.ErrInvalidArgument, "text is required", false)
	}
	res, err := crocadapter.EncodeQR(C.GoString(text))
	if err != nil {
		return marshalError(session.ErrInvalidArgument, err.Error(), false)
	}
	b, _ := json.Marshal(res)
	return C.CString(string(b))
}

//export AppCoreWebReceiveURL
func AppCoreWebReceiveURL(code *C.char) *C.char {
	if code == nil {
		return C.CString("")
	}
	return C.CString(crocadapter.WebReceiveURL(C.GoString(code)))
}

//export AppCoreGenerateCode
func AppCoreGenerateCode() *C.char {
	return C.CString(crocadapter.GenerateShareCode())
}

//export AppCoreFreeString
func AppCoreFreeString(str *C.char) {
	if str != nil {
		C.free(unsafe.Pointer(str))
	}
}

func marshalError(code session.ErrorCode, msg string, retryable bool) *C.char {
	return marshalStructuredError(&session.StructuredError{
		Code:      code,
		Message:   msg,
		Retryable: retryable,
	})
}

func marshalStructuredError(sErr *session.StructuredError) *C.char {
	b, _ := json.Marshal(map[string]any{"error": sErr})
	return C.CString(string(b))
}

func main() {}
