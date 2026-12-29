// Package web holds the built frontend (npm run build).
package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

// Files is the build output, with index.html at its root.
var Files, _ = fs.Sub(dist, "dist")
