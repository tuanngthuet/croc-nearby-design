//go:build !android

package main

import "github.com/schollz/croc/v11/src/discovery"
import "github.com/schollz/croc/v11/src/engine"

func configureDiscovery(service *discovery.Service) {}
func configureSavedDiscovery(e *engine.Engine)      {}
