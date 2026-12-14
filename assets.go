// Package deckel exposes the templates and static assets embedded in the
// binary.
package deckel

import (
	"embed"
	"io/fs"
)

// The generated static/css/styles.css may or may not exist at build time;
// directory patterns embed whatever is present.
//
//go:embed all:templates all:static
var assets embed.FS

// Templates returns the embedded template tree (layouts/, pages/, ...).
func Templates() fs.FS { return mustSub("templates") }

// Static returns the embedded static asset tree (css/, js/, ...).
func Static() fs.FS { return mustSub("static") }

func mustSub(dir string) fs.FS {
	sub, err := fs.Sub(assets, dir)
	if err != nil {
		panic(err)
	}
	return sub
}
