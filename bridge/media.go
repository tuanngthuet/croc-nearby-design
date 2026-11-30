package main

/*
#include <stdint.h>
*/
import "C"

import (
	"encoding/json"
	"os"
	"runtime"
	"unsafe"

	"github.com/schollz/croc/v11/src/croc"
	"github.com/schollz/croc/v11/src/engine"
)

//export CrocEngineConfigurePaths
func CrocEngineConfigurePaths(input *C.char) C.int {
	var p struct{ Home, Config, Cache string }
	if input == nil || json.Unmarshal([]byte(C.GoString(input)), &p) != nil || p.Home == "" || p.Config == "" || p.Cache == "" {
		return 0
	}
	for _, dir := range []string{p.Home, p.Config, p.Cache} {
		if os.MkdirAll(dir, 0700) != nil {
			return 0
		}
	}
	if runtime.GOOS == "windows" {
		os.Setenv("USERPROFILE", p.Home)
		os.Setenv("APPDATA", p.Config)
		os.Setenv("TEMP", p.Cache)
		os.Setenv("TMP", p.Cache)
		return 1
	}
	os.Setenv("HOME", p.Home)
	os.Setenv("XDG_CONFIG_HOME", p.Config)
	os.Setenv("TMPDIR", p.Cache)
	return 1
}

//export CrocEngineEnableMedia
func CrocEngineEnableMedia(handle C.uint64_t, enabled C.int) {
	if e := instance(handle); e != nil {
		e.EnableMedia(enabled != 0)
	}
}

//export CrocEngineMediaStatus
func CrocEngineMediaStatus(handle C.uint64_t) *C.char {
	if e := instance(handle); e != nil {
		return output(e.MediaStatus())
	}
	return C.CString(`{"state":"off"}`)
}

//export CrocEngineMediaStop
func CrocEngineMediaStop(handle C.uint64_t) {
	if e := instance(handle); e != nil {
		e.StopMedia()
	}
}

//export CrocEngineStartMedia
func CrocEngineStartMedia(handle C.uint64_t, input *C.char) *C.char {
	r := runtimeFor(handle)
	if r == nil {
		return nearbyError("invalid_argument", "Invalid engine.")
	}
	var req struct {
		Token string `json:"peer_token"`
	}
	if input == nil || json.Unmarshal([]byte(C.GoString(input)), &req) != nil {
		return nearbyError("invalid_argument", "Invalid media request.")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if connection := r.engine.NearbyConnection(); connection != nil && connection.Token == req.Token {
		started, err := r.engine.StartMedia(engine.NearbySendRequest{PeerToken: req.Token, LocalName: r.name})
		if err != nil {
			return output(result{Error: err})
		}
		return output(result{Transfer: &started})
	}
	return nearbyError("not_connected", "Connect a device before sharing your screen.")
}

//export CrocEnginePushMedia
func CrocEnginePushMedia(handle C.uint64_t, data unsafe.Pointer, size C.int, timestamp C.uint64_t, flags C.int) C.int {
	if data == nil || size < 1 || size > 4<<20 || flags < 0 || flags > 7 {
		return 0
	}
	if e := instance(handle); e != nil && e.PushMedia(unsafe.Slice((*byte)(data), int(size)), uint64(timestamp), byte(flags)) {
		return 1
	}
	return 0
}

//export CrocEngineReadMedia
func CrocEngineReadMedia(handle C.uint64_t, data unsafe.Pointer, capacity C.int, timestamp *C.uint64_t, flags *C.int) C.int {
	if data == nil || capacity < 4<<20 || timestamp == nil || flags == nil {
		return 0
	}
	if e := instance(handle); e != nil {
		if f := e.PollMedia(); f != nil {
			copy(unsafe.Slice((*byte)(data), int(capacity)), f.Data)
			*timestamp = C.uint64_t(f.Timestamp)
			*flags = C.int(f.Flags)
			return C.int(len(f.Data))
		}
	}
	return 0
}

//export CrocEngineAllowRemoteControl
func CrocEngineAllowRemoteControl(handle C.uint64_t, allowed C.int) *C.char {
	if e := instance(handle); e != nil {
		if err := e.AllowRemoteControl(allowed != 0); err != nil {
			return nearbyError("input_unavailable", err.Error())
		}
		return output(map[string]bool{"accepted": true})
	}
	return nearbyError("invalid_argument", "Invalid engine.")
}

//export CrocEngineSendRemoteInput
func CrocEngineSendRemoteInput(handle C.uint64_t, raw *C.char) *C.char {
	if e := instance(handle); e != nil && raw != nil {
		data := C.GoString(raw)
		var events []croc.RemoteInput
		if len(data) > croc.MaxMediaControl || json.Unmarshal([]byte(data), &events) != nil {
			return nearbyError("invalid_argument", "Invalid input batch.")
		}
		if err := e.SendRemoteInput(events); err != nil {
			return nearbyError("input_unavailable", err.Error())
		}
		return output(map[string]bool{"accepted": true})
	}
	return nearbyError("invalid_argument", "Invalid engine.")
}

//export CrocEnginePollRemoteInput
func CrocEnginePollRemoteInput(handle C.uint64_t) *C.char {
	if e := instance(handle); e != nil {
		if events := e.PollRemoteInput(); len(events) > 0 {
			return output(events)
		}
	}
	return nil
}

//export CrocEngineMediaVideoFormat
func CrocEngineMediaVideoFormat(handle C.uint64_t, width C.int, height C.int) C.int {
	if e := instance(handle); e != nil {
		if e.SetMediaVideoFormat(croc.MediaVideoFormat{Codec: "h264", Width: int(width), Height: int(height)}) == nil {
			return 1
		}
	}
	return 0
}
