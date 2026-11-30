//go:build !linux && !android && !windows

package main

import "github.com/schollz/croc/v11/src/engine"

func installWiFiDirect(*engine.Engine) {}
func wifiDirectStatus() string         { return "unavailable" }
func wifiDirectHostStatus() string     { return "unavailable" }
func wifiDirectNameStatus() string     { return "unavailable" }
