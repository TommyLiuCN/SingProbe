//go:build ui

// Package singprobe provides the Vite production assets for the control plane.
package singprobe

import (
	"embed"
	"io/fs"
)

//go:embed web/dist
var files embed.FS

func Assets() fs.FS {
	ui, err := fs.Sub(files, "web/dist")
	if err != nil {
		panic(err)
	}
	return ui
}
