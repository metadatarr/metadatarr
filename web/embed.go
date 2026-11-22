// Package web embeds the compiled SvelteKit frontend.
//
// Run `npm run build` in this directory (or `make web`) before building the
// Go binary; the build output lands in web/build.
package web

import (
	"embed"
	"io/fs"
)

//go:embed all:build
var build embed.FS

// FS returns the frontend files rooted at the build directory.
func FS() fs.FS {
	sub, err := fs.Sub(build, "build")
	if err != nil {
		panic(err)
	}
	return sub
}
