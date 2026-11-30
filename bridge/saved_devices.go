package main

/*
#include <stdint.h>
#include <stdlib.h>
*/
import "C"
import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"github.com/denisbrodbeck/machineid"
	"github.com/schollz/croc/v11/src/savedpeer"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"
	"unsafe"
)

//export CrocEngineSavedStatus
func CrocEngineSavedStatus(handle C.uint64_t) *C.char {
	if e := instance(handle); e != nil {
		return output(e.SavedDevicesStatus())
	}
	return C.CString("{}")
}

//export CrocEngineSavedCommand
func CrocEngineSavedCommand(handle C.uint64_t, input *C.char) *C.char {
	e := instance(handle)
	if e == nil || input == nil {
		return nearbyError("invalid_argument", "Invalid saved-device command")
	}
	var r struct {
		Code        string            `json:"code"`
		Operation   string            `json:"operation"`
		Name        string            `json:"name"`
		Binding     string            `json:"binding"`
		Token       string            `json:"token"`
		Platform    string            `json:"platform"`
		Push        map[string]string `json:"push"`
		PeerID      string            `json:"peer_id"`
		RequestID   string            `json:"request_id"`
		Directory   string            `json:"directory"`
		Accept      bool              `json:"accept"`
		AutoReceive bool              `json:"auto_receive"`
		Paths       []string          `json:"paths"`
		Text        string            `json:"text"`
		Password    string            `json:"password"`
		Data        string            `json:"data"`
	}
	if json.Unmarshal([]byte(C.GoString(input)), &r) != nil {
		return nearbyError("invalid_argument", "Invalid saved-device JSON")
	}
	var err error
	result := map[string]any{"ok": true}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	if r.Operation == "initialize" {
		dir, dirErr := os.UserConfigDir()
		err = dirErr
		if err == nil {
			dir = filepath.Join(dir, "croc-nearby", "saved-devices")
			binding := r.Binding
			if binding == "" {
				binding, err = machineid.ID()
				account := os.Getenv("USER")
				if account == "" {
					account = os.Getenv("USERNAME")
				}
				binding += "/" + account
			}
			if err == nil {
				configureSavedDiscovery(e)
				err = e.EnableSavedDevices(dir, r.Name, binding, platformKeyring(dir))
				if err == nil && r.Directory != "" {
					err = e.SavedReceiveDirectory(r.Directory)
				}
				if err == nil {
					err = configureFCM(e)
				}
			}
		}
	} else {
		s := e.SavedStoreForHost()
		if s == nil {
			return nearbyError("saved_devices_unavailable", "Saved-device store is unavailable")
		}
		switch r.Operation {
		case "retry":
			result["request_id"], err = e.SavedRetry(ctx, r.RequestID)
		case "receive_directory":
			err = e.SavedReceiveDirectory(r.Directory)
		case "configure":
			err = e.SavedConfigure(r.Token, r.Platform)
		case "push":
			err = e.SavedReceivePush(r.Push)
		case "wake":
			e.WakeSavedDevices()
		case "pair":
			started, failure := e.SavedPair(r.Code)
			if failure != nil {
				err = errors.New(failure.Message)
			} else {
				result["transfer"] = started
			}
		case "send":
			result["request_id"], err = e.SavedSend(ctx, r.PeerID, r.Paths, r.Text)
		case "reply":
			err = e.SavedReply(ctx, r.RequestID, r.Directory, r.Accept)
		case "recover":
			err = e.SavedRecover(r.RequestID)
		case "published":
			err = e.ChatPublished(r.RequestID, r.Directory)
		case "publication_failed":
			err = e.ChatPublicationFailed(r.RequestID, r.Text)
		case "cancel":
			err = e.SavedCancel(ctx, r.RequestID)
		case "forget":
			err = e.SavedForget(r.PeerID)
		case "policy":
			err = s.Policy(r.PeerID, r.AutoReceive, r.Directory)
		case "backup":
			var raw []byte
			raw, err = s.Backup(r.Password)
			if err == nil {
				result["data"] = base64.StdEncoding.EncodeToString(raw)
			}
		case "restore":
			var raw []byte
			raw, err = base64.StdEncoding.DecodeString(r.Data)
			if err == nil {
				err = e.SavedRestore(r.Password, raw)
			}
		case "name":
			err = e.SavedRename(r.Name)
		default:
			err = errors.New("unknown saved-device operation")
		}
	}
	if err != nil {
		return nearbyError("saved_device_error", err.Error())
	}
	return output(result)
}

// Compile-time guarantee that the public host API never exposes peer keys.
var _ []savedpeer.View

var savedBackgroundHandle atomic.Uint64

//export CrocEngineSavedBackground
func CrocEngineSavedBackground(input *C.char) C.uint64_t {
	if input == nil {
		return 0
	}
	var cfg struct{ Home, Config, Cache, Name, Binding string }
	if json.Unmarshal([]byte(C.GoString(input)), &cfg) != nil || cfg.Home == "" || cfg.Binding == "" {
		return 0
	}
	raw, _ := json.Marshal(cfg)
	paths := C.CString(string(raw))
	defer C.free(unsafe.Pointer(paths))
	if CrocEngineConfigurePaths(paths) != 1 {
		return 0
	}
	runtimeCreationMu.Lock()
	defer runtimeCreationMu.Unlock()
	var handle C.uint64_t
	engines.Range(func(k, v any) bool { handle = C.uint64_t(k.(uint64)); return false })
	created := false
	if handle == 0 {
		handle = C.uint64_t(nextHandle.Add(1))
		engines.Store(uint64(handle), newRuntimeInstance())
		created = true
	}
	e := instance(handle)
	dir := filepath.Join(cfg.Config, "croc-nearby", "saved-devices")
	if e.SavedStoreForHost() == nil {
		configureSavedDiscovery(e)
		if err := e.EnableSavedDevices(dir, cfg.Name, cfg.Binding, platformKeyring(dir)); err != nil {
			if created {
				CrocEngineDestroy(handle)
			}
			return 0
		}
	}
	if err := e.SavedReceiveDirectory(filepath.Join(cfg.Home, "received")); err != nil {
		return 0
	}
	if created {
		savedBackgroundHandle.Store(uint64(handle))
	}
	if err := configureFCM(e); err != nil {
		return 0
	}
	e.WakeSavedDevices()
	return handle
}
