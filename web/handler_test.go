package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestUIRouting(t *testing.T) {
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-API", "1")
		w.WriteHeader(http.StatusUnauthorized)
	})
	handler := serveUI(api, fstest.MapFS{
		"index.html":    {Data: []byte("<html>Chunkd</html>")},
		"assets/app.js": {Data: []byte("console.log('hello')")},
	})
	tests := []struct {
		method, path string
		status       int
		ctype        string
		api          bool
	}{
		{"GET", "/", 200, "text/html", false},
		{"HEAD", "/", 200, "text/html", false},
		{"GET", "/assets/app.js", 200, "javascript", false},
		{"GET", "/assets/missing.js", 404, "", false},
		{"GET", "/setup-token", 404, "", false},
		{"GET", "/assets/../index.html", 404, "", false},
		{"POST", "/", 405, "", false},
		{"GET", "/odata", 401, "", true},
		{"GET", "/odata/$metadata", 401, "", true},
		{"POST", "/odata/Login", 401, "", true},
	}
	for _, tc := range tests {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, nil))
			if w.Code != tc.status || (w.Header().Get("X-API") == "1") != tc.api || !strings.Contains(w.Header().Get("Content-Type"), tc.ctype) {
				t.Fatalf("unexpected response: %d %v %s", w.Code, w.Header(), w.Body)
			}
			if !tc.api && w.Header().Get("X-Content-Type-Options") != "nosniff" {
				t.Fatal("missing nosniff")
			}
		})
	}
}
