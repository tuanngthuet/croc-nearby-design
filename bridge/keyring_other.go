//go:build !linux && !android && !windows

package main

import "github.com/schollz/croc/v11/src/engine"

func platformKeyring(string) engine.IdentityKeyring { return nil }
