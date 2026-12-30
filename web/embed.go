// Package web holds the UI. It is plain HTML, CSS and ES modules with no build
// step, embedded into the binary so the release is a single exe.
package web

import (
	"embed"
	"io/fs"
)

//go:embed static
var files embed.FS

// Static is the UI's file tree, rooted at static/.
func Static() fs.FS {
	sub, err := fs.Sub(files, "static")
	if err != nil {
		panic(err) // static/ is embedded at build time, so this cannot happen
	}
	return sub
}
