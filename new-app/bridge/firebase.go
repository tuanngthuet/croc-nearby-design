package main

import (
	"embed"
	"encoding/json"
	"errors"
	"github.com/schollz/croc/v11/src/engine"
	"github.com/schollz/croc/v11/src/fcmpush"
	"io/fs"
)

//go:embed firebase-config*.json
var firebaseFiles embed.FS

func configureFCM(e *engine.Engine) error {
	var cfg fcmpush.Config
	raw, err := firebaseFiles.ReadFile("firebase-config.json")
	if errors.Is(err, fs.ErrNotExist) {
		raw = []byte("{}")
	} else if err != nil {
		return err
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return err
	}
	return e.SavedConfigureFCM(cfg)
}
