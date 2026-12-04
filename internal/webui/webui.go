// Package webui embeds the UI. `make web` builds web/ into dist/ (gitignored);
// without a build, a committed placeholder page is served so `go build` and
// `go test` work without Node.
package webui

import (
	"embed"
	"io/fs"
)

//go:embed all:dist all:placeholder
var files embed.FS

// FS returns the built UI if present, otherwise the placeholder.
func FS() fs.FS {
	if _, err := fs.Stat(files, "dist/index.html"); err == nil {
		sub, _ := fs.Sub(files, "dist")
		return sub
	}
	sub, _ := fs.Sub(files, "placeholder")
	return sub
}

// Built reports whether a real UI build is embedded.
func Built() bool {
	_, err := fs.Stat(files, "dist/index.html")
	return err == nil
}
