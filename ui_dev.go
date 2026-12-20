//go:build !ui

// Package singprobe separates development API builds from UI-embedded releases.
package singprobe

import (
	"io/fs"
	"os"
)

// Assets serves a local Vite build if present. Otherwise use the Vite dev proxy.
func Assets() fs.FS {
	if _, err := os.Stat("web/dist/index.html"); err == nil {
		return os.DirFS("web/dist")
	}
	return nil
}
