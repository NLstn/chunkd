//go:build embedui

package web

import (
	"embed"
	"io/fs"
	"net/http"
)

//go:embed dist/index.html dist/assets
var assets embed.FS

func WithUI(api http.Handler) http.Handler {
	dist, err := fs.Sub(assets, "dist")
	if err != nil {
		panic(err)
	}
	return serveUI(api, dist)
}
