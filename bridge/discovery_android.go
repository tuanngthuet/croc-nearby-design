package main

/*
#include <stdint.h>
*/
import "C"

import (
	"encoding/json"
	"sync/atomic"

	"github.com/schollz/croc/v11/src/discovery"
	"github.com/schollz/croc/v11/src/engine"
)

// Android supplies snapshots using public OS APIs. Go must never enumerate
// interfaces via restricted Netlink sockets in the untrusted app process.
var discoveryNetworks atomic.Value

//export CrocEngineDiscoveryNetworks
func CrocEngineDiscoveryNetworks(raw *C.char) {
	if raw == nil {
		return
	}
	var networks []discovery.NetworkInterface
	data := C.GoString(raw)
	if len(data) > 16384 || json.Unmarshal([]byte(data), &networks) != nil || len(networks) > 32 {
		return
	}
	discoveryNetworks.Store(networks)
}

func configureDiscovery(service *discovery.Service) {
	service.SetInterfaceProvider(func() ([]discovery.NetworkInterface, error) {
		if value := discoveryNetworks.Load(); value != nil {
			return value.([]discovery.NetworkInterface), nil
		}
		return nil, nil
	})
}

func configureSavedDiscovery(e *engine.Engine) {
	e.SavedDiscoveryInterfaces(func() ([]discovery.NetworkInterface, error) {
		if value := discoveryNetworks.Load(); value != nil {
			return value.([]discovery.NetworkInterface), nil
		}
		return nil, nil
	})
}
