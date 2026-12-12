// Package web embeds the built UI. "npm run build" in this directory writes it to dist/ui;
// without that build the server does not start (ui.ErrNoUI). The Dockerfile always builds it.
package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

// UI returns the files of the built UI.
func UI() fs.FS {
	sub, err := fs.Sub(dist, "dist/ui")
	if err != nil {
		panic(err) // fs.Sub fails only for an invalid path, and "dist/ui" is valid
	}
	return sub
}
