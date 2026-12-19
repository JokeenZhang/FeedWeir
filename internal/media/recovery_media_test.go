package media

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/feedweir/feedweir/internal/applog"
)

func TestHasUnarchivedExternalMedia(t *testing.T) {
	if HasUnarchivedExternalMedia(`<p>no images here https://example.com/link</p>`, "", "") {
		t.Fatalf("plain anchor URL should not be treated as unarchived media")
	}
	if HasUnarchivedExternalMedia(`<p><img src="/api/media/asset/feed-1_demo/`+string(bytes.Repeat([]byte("a"), 64))+`.png"></p>`, "", "") {
		t.Fatalf("localized asset should not be treated as unarchived media")
	}
	if !HasUnarchivedExternalMedia(`<p><img src="https://cdn.example.com/a.png"></p>`, "", "") {
		t.Fatalf("external img src must be detected")
	}
	if !HasUnarchivedExternalMedia("", `<picture><source srcset="https://cdn.example.com/b.webp 2x"></picture>`, "") {
		t.Fatalf("external picture source srcset must be detected")
	}
	if !HasUnarchivedExternalMedia("", "", "https://cdn.example.com/thumb.jpg") {
		t.Fatalf("external thumbnail URL must be detected")
	}
}

func TestProxyImageWithFallbackLogsAndRetries(t *testing.T) {
	var logs bytes.Buffer
	applog.Init("info", "text", &logs)
	t.Cleanup(func() { applog.Init("info", "text", nil) })

	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{R: 15, G: 118, B: 110, A: 255})
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatal(err)
	}

	var proxyHits atomic.Int32
	fakeProxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxyHits.Add(1)
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(pngBuf.Bytes())
	}))
	defer fakeProxy.Close()

	// Note: ProxyImage enforces SSRF blocking on loopback targets even with proxy, so verify
	// retryable status helper directly plus blocked-host warning log + 403 status.
	if !shouldRetryMediaProxyWithFallback(nil, http.StatusForbidden) {
		t.Fatalf("expected 403 to trigger fallback retry")
	}
	if !shouldRetryMediaProxyWithFallback(nil, http.StatusBadGateway) {
		t.Fatalf("expected 502 to trigger fallback retry")
	}
	if shouldRetryMediaProxyWithFallback(nil, http.StatusNotFound) {
		t.Fatalf("expected 404 not to trigger fallback retry")
	}

	svc := NewService(nil)
	req := httptest.NewRequest(http.MethodGet, "/api/media/proxy?url=http://127.0.0.1/secret.png", nil)
	rec := httptest.NewRecorder()
	svc.ProxyImageWithFallback(rec, req, "", fakeProxy.URL)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 SSRF block for loopback URL, got %d", rec.Code)
	}
	if proxyHits.Load() != 0 {
		t.Fatalf("SSRF-blocked request must not reach fallback proxy")
	}
	if !bytes.Contains(logs.Bytes(), []byte("media proxy failed")) {
		t.Fatalf("expected warning log for failed media proxy request, got: %s", logs.String())
	}
}
