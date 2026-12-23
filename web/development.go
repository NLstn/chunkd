//go:build !embedui

package web

import "net/http"

// WithUI leaves the API unchanged when Vite serves the development UI.
func WithUI(api http.Handler) http.Handler { return api }
