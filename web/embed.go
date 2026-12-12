// Package web embeds the built UI. "npm run build" in this directory writes it to dist/ui;
// without that build the server does not start (ui.ErrNoUI). The Dockerfile always builds it.
package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

// The translation files, also for the commit messages of the server (prompt 6.2, 8): a new
// language is one more file, without a change of code.
//
//go:embed src/locales/*.json
var localeFiles embed.FS

// Locales returns the translation files, one per language: en.json, de.json, …
func Locales() fs.FS {
	sub, err := fs.Sub(localeFiles, "src/locales")
	if err != nil {
		panic(err) // fs.Sub fails only for an invalid path, and "src/locales" is valid
	}
	return sub
}

// UI returns the files of the built UI.
func UI() fs.FS {
	sub, err := fs.Sub(dist, "dist/ui")
	if err != nil {
		panic(err) // fs.Sub fails only for an invalid path, and "dist/ui" is valid
	}
	return sub
}
