// Package web embeds the built single-page app (web/dist, produced by `npm run build`).
package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

// FS returns the built page with dist/ as its root.
func FS() (fs.FS, error) { return fs.Sub(dist, "dist") }
