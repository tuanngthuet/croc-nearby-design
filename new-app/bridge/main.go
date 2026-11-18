// Package main exports the engine API to host applications through the C ABI.
package main

/*
#include <stdint.h>
#include <stdlib.h>
*/
import "C"

import (
	"encoding/json"
	"sync"
	"sync/atomic"
	"unsafe"

	"github.com/schollz/croc/v11/src/engine"
)

var runtimeCreationMu sync.Mutex
var engines sync.Map
var nextHandle atomic.Uint64

func instance(handle C.uint64_t) *engine.Engine {
	value, ok := engines.Load(uint64(handle))
	if !ok {
		return nil
	}
	return value.(*runtimeInstance).engine
}

func output(value any) *C.char {
	raw, err := json.Marshal(value)
	if err != nil {
		return C.CString(`{"error":{"code":"internal_error","message":"Could not encode response."}}`)
	}
	return C.CString(string(raw))
}

type result struct {
	Transfer *engine.StartedTransfer `json:"transfer,omitempty"`
	Error    *engine.TransferError   `json:"error,omitempty"`
}

func invoke[T any](handle C.uint64_t, input *C.char, start func(*engine.Engine, T) (engine.StartedTransfer, *engine.TransferError)) *C.char {
	e := instance(handle)
	if e == nil {
		return output(result{Error: &engine.TransferError{Code: "invalid_argument", Message: "Invalid engine handle."}})
	}
	var request T
	if input == nil || json.Unmarshal([]byte(C.GoString(input)), &request) != nil {
		return output(result{Error: &engine.TransferError{Code: "invalid_argument", Message: "Invalid request JSON."}})
	}
	transfer, err := start(e, request)
	if err != nil {
		return output(result{Error: err})
	}
	return output(result{Transfer: &transfer})
}

//export CrocEngineAPIVersion
func CrocEngineAPIVersion() C.int { return C.int(engine.APIVersion) }

//export CrocEngineCreate
func CrocEngineCreate() C.uint64_t {
	runtimeCreationMu.Lock()
	defer runtimeCreationMu.Unlock()
	if retained := savedBackgroundHandle.Swap(0); retained != 0 {
		return C.uint64_t(retained)
	}
	handle := nextHandle.Add(1)
	engines.Store(handle, newRuntimeInstance())
	return C.uint64_t(handle)
}

//export CrocEngineDestroy
func CrocEngineDestroy(handle C.uint64_t) {
	if value, ok := engines.LoadAndDelete(uint64(handle)); ok {
		value.(*runtimeInstance).close()
	}
}

//export CrocEngineSendByCode
func CrocEngineSendByCode(handle C.uint64_t, input *C.char) *C.char {
	return invoke(handle, input, func(e *engine.Engine, req engine.SendRequest) (engine.StartedTransfer, *engine.TransferError) {
		req.Relay = engine.RelayOptions{RelayOnly: true}
		return e.SendByCode(req)
	})
}

//export CrocEngineReceiveByCode
func CrocEngineReceiveByCode(handle C.uint64_t, input *C.char) *C.char {
	return invoke(handle, input, func(e *engine.Engine, req engine.ReceiveRequest) (engine.StartedTransfer, *engine.TransferError) {
		req.Relay = engine.RelayOptions{RelayOnly: true}
		return e.ReceiveByCode(req, nil)
	})
}

//export CrocEngineCancel
func CrocEngineCancel(handle C.uint64_t, transferID *C.char) C.int {
	if e := instance(handle); e != nil && transferID != nil && e.Cancel(C.GoString(transferID)) {
		return 1
	}
	return 0
}

//export CrocEngineReplyPairingCode
func CrocEngineReplyPairingCode(handle C.uint64_t, requestID, code *C.char) C.int {
	if e := instance(handle); e != nil && requestID != nil && code != nil && e.ReplyPairingCode(C.GoString(requestID), C.GoString(code)) {
		return 1
	}
	return 0
}

//export CrocEngineReplyConsent
func CrocEngineReplyConsent(handle C.uint64_t, requestID *C.char, accept C.int) C.int {
	if e := instance(handle); e != nil && requestID != nil && e.ReplyConsent(C.GoString(requestID), accept != 0) {
		return 1
	}
	return 0
}

//export CrocEngineReplyAndTrust
func CrocEngineReplyAndTrust(handle C.uint64_t, requestID *C.char) C.int {
	if e := instance(handle); e != nil && requestID != nil && e.ReplyAndTrust(C.GoString(requestID)) {
		return 1
	}
	return 0
}

//export CrocEnginePollEvents
func CrocEnginePollEvents(handle C.uint64_t, limit C.int) *C.char {
	e := instance(handle)
	if e == nil {
		return C.CString("[]")
	}
	events := e.PollEvents(max(1, min(int(limit), 256)))
	if len(events) == 0 {
		return C.CString("[]")
	}
	return output(events)
}

//export CrocEngineFreeString
func CrocEngineFreeString(value *C.char) { C.free(unsafe.Pointer(value)) }

func main() {}
