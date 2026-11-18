package main

/*
#include <stdint.h>
*/
import "C"

import "runtime"

// CrocEngineDiagnostics is a process-local diagnostic API, never a network
// endpoint. Stack collection is opt-in for hardware integration failures.
//
//export CrocEngineDiagnostics
func CrocEngineDiagnostics(handle C.uint64_t, stacks C.int) *C.char {
	e := instance(handle)
	if e == nil {
		return C.CString("{}")
	}
	var memory runtime.MemStats
	runtime.ReadMemStats(&memory)
	result := map[string]any{"go_heap_bytes": memory.HeapAlloc, "go_heap_sys": memory.HeapSys, "goroutines": runtime.NumGoroutine(), "transfer_active": e.TransferActive()}
	if stacks != 0 {
		buffer := make([]byte, 256<<10)
		n := runtime.Stack(buffer, true)
		result["stack"] = string(buffer[:n])
	}
	return output(result)
}
