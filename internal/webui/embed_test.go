package webui

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHandlerCacheControlHeaders(t *testing.T) {
	h := Handler()
	for _, p := range []string{"/", "/index.html", "/sw.js", "/manifest.webmanifest"} {
		req := httptest.NewRequest(http.MethodGet, p, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if p == "/index.html" {
			if rec.Code != http.StatusOK && rec.Code != http.StatusMovedPermanently {
				t.Fatalf("GET %s expected 200 or 301, got %d", p, rec.Code)
			}
		} else if rec.Code != http.StatusOK {
			t.Fatalf("GET %s expected 200, got %d", p, rec.Code)
		}
		if got := rec.Header().Get("Cache-Control"); got != "no-cache" {
			t.Fatalf("GET %s expected Cache-Control=no-cache, got %q", p, got)
		}
	}
}
