package media

import (
	"bytes"
	"container/list"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	_ "image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/feedweir/feedweir/internal/applog"
	"github.com/feedweir/feedweir/internal/db"
	"github.com/feedweir/feedweir/internal/httputil"
	"github.com/feedweir/feedweir/internal/readability"
	"golang.org/x/net/html"
)

// ArchiveStats summarizes a single entry's media localization run.
type ArchiveStats struct {
	Downloaded      int
	Failed          int
	Skipped         int
	FirstFailedHost string
	FirstReason     string
}

const (
	maxImageBytes          = 15 * 1024 * 1024
	DefaultMediaSignTTL    = 2 * time.Hour
	mediaHMACSecretKey     = "media_hmac_secret"
	assetURLCacheTTL       = 7 * 24 * time.Hour
	thumbMaxWidth          = 240
	thumbMaxPixels         = 20_000_000
	thumbCacheMaxBytes     = 4 * 1024 * 1024
	thumbCacheMaxAllowedMB = 64
	thumbCacheMaxEntries   = 256
	thumbSmallStaticMax    = 48 * 1024
	thumbDecodeConcurrency = 2
)

var (
	allowedImageMIMEs = map[string]string{
		"image/jpeg":               "jpg",
		"image/jpg":                "jpg",
		"image/pjpeg":              "jpg",
		"image/png":                "png",
		"image/x-png":              "png",
		"image/gif":                "gif",
		"image/webp":               "webp",
		"image/avif":               "avif",
		"image/bmp":                "bmp",
		"image/x-icon":             "ico",
		"image/vnd.microsoft.icon": "ico",
	}
	blockedMediaContentTypes = map[string]bool{
		"text/html":              true,
		"application/xhtml+xml":  true,
		"image/svg+xml":          true,
		"text/javascript":        true,
		"application/javascript": true,
		"text/xml":               true,
		"application/xml":        true,
	}
)

type thumbCacheItem struct {
	key         string
	data        []byte
	contentType string
}

type thumbLRU struct {
	mu       sync.Mutex
	maxBytes int
	maxItems int
	curBytes int
	ll       *list.List
	items    map[string]*list.Element
}

func newThumbLRU(maxBytes, maxItems int) *thumbLRU {
	return &thumbLRU{
		maxBytes: maxBytes,
		maxItems: maxItems,
		ll:       list.New(),
		items:    make(map[string]*list.Element),
	}
}

func (c *thumbLRU) Get(key string) ([]byte, string, bool) {
	if c == nil {
		return nil, "", false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.maxBytes <= 0 {
		return nil, "", false
	}
	if el, ok := c.items[key]; ok {
		c.ll.MoveToFront(el)
		item := el.Value.(*thumbCacheItem)
		return item.data, item.contentType, true
	}
	return nil, "", false
}

func (c *thumbLRU) Set(key string, data []byte, contentType string) {
	if c == nil || len(data) == 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.maxBytes <= 0 || len(data) > c.maxBytes {
		return
	}
	if el, ok := c.items[key]; ok {
		old := el.Value.(*thumbCacheItem)
		c.curBytes -= len(old.data)
		old.data = data
		old.contentType = contentType
		c.curBytes += len(data)
		c.ll.MoveToFront(el)
	} else {
		el := c.ll.PushFront(&thumbCacheItem{key: key, data: data, contentType: contentType})
		c.items[key] = el
		c.curBytes += len(data)
	}
	c.evictLocked()
}

func (c *thumbLRU) SetMaxBytes(maxBytes int) {
	if c == nil {
		return
	}
	if maxBytes < 0 {
		maxBytes = 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.maxBytes = maxBytes
	if c.maxBytes == 0 {
		c.ll.Init()
		c.items = make(map[string]*list.Element)
		c.curBytes = 0
		return
	}
	c.evictLocked()
}

func (c *thumbLRU) evictLocked() {
	for (c.curBytes > c.maxBytes || c.ll.Len() > c.maxItems) && c.ll.Len() > 0 {
		back := c.ll.Back()
		if back == nil {
			break
		}
		c.ll.Remove(back)
		evicted := back.Value.(*thumbCacheItem)
		delete(c.items, evicted.key)
		c.curBytes -= len(evicted.data)
	}
}

type thumbFlight struct {
	done           chan struct{}
	data           []byte
	contentType    string
	ok             bool
	leaderCanceled bool
}

type entryLock struct {
	ch   chan struct{}
	refs int
}

// Service handles anti-hotlink image proxying and offline asset archiving.
type Service struct {
	store         *db.Store
	thumbCache    *thumbLRU
	thumbSem      chan struct{}
	thumbFlightMu sync.Mutex
	thumbFlights  map[string]*thumbFlight
	entryLockMu   sync.Mutex
	entryLocks    map[int64]*entryLock
}

// NewService constructs a media service backed by Store.
func NewService(store *db.Store) *Service {
	return &Service{
		store:        store,
		thumbCache:   newThumbLRU(thumbCacheMaxBytes, thumbCacheMaxEntries),
		thumbSem:     make(chan struct{}, thumbDecodeConcurrency),
		thumbFlights: make(map[string]*thumbFlight),
		entryLocks:   make(map[int64]*entryLock),
	}
}

func (s *Service) acquireEntryLock(ctx context.Context, entryID int64) (func(), error) {
	if s == nil || entryID <= 0 {
		return func() {}, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.entryLockMu.Lock()
	if s.entryLocks == nil {
		s.entryLocks = make(map[int64]*entryLock)
	}
	lk, ok := s.entryLocks[entryID]
	if !ok {
		lk = &entryLock{ch: make(chan struct{}, 1)}
		s.entryLocks[entryID] = lk
	}
	lk.refs++
	s.entryLockMu.Unlock()

	releaseRef := func() {
		s.entryLockMu.Lock()
		lk.refs--
		if lk.refs == 0 && s.entryLocks[entryID] == lk {
			delete(s.entryLocks, entryID)
		}
		s.entryLockMu.Unlock()
	}

	select {
	case lk.ch <- struct{}{}:
		return func() {
			<-lk.ch
			releaseRef()
		}, nil
	case <-ctx.Done():
		releaseRef()
		return nil, ctx.Err()
	}
}

// SetThumbCacheMaxMB dynamically adjusts the in-memory thumbnail LRU budget (0 disables caching).
func (s *Service) SetThumbCacheMaxMB(mb int) {
	if s == nil || s.thumbCache == nil {
		return
	}
	if mb < 0 {
		mb = 0
	}
	if mb > thumbCacheMaxAllowedMB {
		mb = thumbCacheMaxAllowedMB
	}
	s.thumbCache.SetMaxBytes(mb * 1024 * 1024)
}

func buildThumbnail(raw []byte, safeMIME string, maxWidth int) ([]byte, string, bool) {
	if len(raw) == 0 || len(raw) > maxImageBytes || maxWidth <= 0 {
		return nil, "", false
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		return nil, "", false
	}
	if int64(cfg.Width)*int64(cfg.Height) > thumbMaxPixels {
		return nil, "", false
	}
	if safeMIME != "image/gif" && format != "gif" && cfg.Width <= maxWidth && len(raw) <= thumbSmallStaticMax {
		return nil, "", false
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, "", false
	}
	bounds := img.Bounds()
	srcW := bounds.Dx()
	srcH := bounds.Dy()
	if srcW <= 0 || srcH <= 0 {
		return nil, "", false
	}
	dstW := srcW
	dstH := srcH
	if dstW > maxWidth {
		dstH = (srcH*maxWidth + srcW/2) / srcW
		if dstH < 1 {
			dstH = 1
		}
		dstW = maxWidth
	}
	dst := downsampleNRGBA(img, dstW, dstH)
	var out bytes.Buffer
	if format == "png" && hasTransparency(dst) {
		if err := png.Encode(&out, dst); err == nil && out.Len() < len(raw) {
			return out.Bytes(), "image/png", true
		}
		out.Reset()
	}
	opaque := image.NewRGBA(image.Rect(0, 0, dstW, dstH))
	draw.Draw(opaque, opaque.Bounds(), &image.Uniform{C: color.White}, image.Point{}, draw.Src)
	draw.Draw(opaque, opaque.Bounds(), dst, image.Point{}, draw.Over)
	if err := jpeg.Encode(&out, opaque, &jpeg.Options{Quality: 80}); err != nil {
		return nil, "", false
	}
	if format != "gif" && safeMIME != "image/gif" && out.Len() >= len(raw) {
		return nil, "", false
	}
	return out.Bytes(), "image/jpeg", true
}

func downsampleNRGBA(src image.Image, dstW, dstH int) *image.NRGBA {
	sb := src.Bounds()
	srcW := sb.Dx()
	srcH := sb.Dy()
	if dstW == srcW && dstH == srcH {
		if nrgba, ok := src.(*image.NRGBA); ok && nrgba.Rect.Min == (image.Point{}) {
			return nrgba
		}
		out := image.NewNRGBA(image.Rect(0, 0, srcW, srcH))
		draw.Draw(out, out.Bounds(), src, sb.Min, draw.Src)
		return out
	}

	// Read pixels directly from src without allocating a full-resolution NRGBA copy.
	ycbcrImg, isYCbCr := src.(*image.YCbCr)
	rgbaImg, isRGBA := src.(*image.RGBA)
	nrgbaImg, isNRGBA := src.(*image.NRGBA)
	grayImg, isGray := src.(*image.Gray)

	clampU8 := func(v uint64) uint8 {
		if v > 255 {
			return 255
		}
		return uint8(v)
	}

	dst := image.NewNRGBA(image.Rect(0, 0, dstW, dstH))
	for y := 0; y < dstH; y++ {
		sy0 := (y * srcH) / dstH
		sy1 := ((y + 1) * srcH) / dstH
		if sy1 <= sy0 {
			sy1 = sy0 + 1
		}
		if sy1 > srcH {
			sy1 = srcH
		}
		for x := 0; x < dstW; x++ {
			sx0 := (x * srcW) / dstW
			sx1 := ((x + 1) * srcW) / dstW
			if sx1 <= sx0 {
				sx1 = sx0 + 1
			}
			if sx1 > srcW {
				sx1 = srcW
			}
			var sr, sg, sbSum, sa, cnt uint64
			switch {
			case isYCbCr:
				for py := sy0; py < sy1; py++ {
					ay := sb.Min.Y + py
					for px := sx0; px < sx1; px++ {
						ax := sb.Min.X + px
						yi := ycbcrImg.YOffset(ax, ay)
						ci := ycbcrImg.COffset(ax, ay)
						r, g, b := color.YCbCrToRGB(ycbcrImg.Y[yi], ycbcrImg.Cb[ci], ycbcrImg.Cr[ci])
						sr += uint64(r) * 255
						sg += uint64(g) * 255
						sbSum += uint64(b) * 255
						sa += 255
						cnt++
					}
				}
			case isNRGBA:
				for py := sy0; py < sy1; py++ {
					rowOff := py * nrgbaImg.Stride
					for px := sx0; px < sx1; px++ {
						off := rowOff + px*4
						a := uint64(nrgbaImg.Pix[off+3])
						sr += uint64(nrgbaImg.Pix[off]) * a
						sg += uint64(nrgbaImg.Pix[off+1]) * a
						sbSum += uint64(nrgbaImg.Pix[off+2]) * a
						sa += a
						cnt++
					}
				}
			case isRGBA:
				for py := sy0; py < sy1; py++ {
					rowOff := py * rgbaImg.Stride
					for px := sx0; px < sx1; px++ {
						off := rowOff + px*4
						a := uint64(rgbaImg.Pix[off+3])
						sr += uint64(rgbaImg.Pix[off]) * 255
						sg += uint64(rgbaImg.Pix[off+1]) * 255
						sbSum += uint64(rgbaImg.Pix[off+2]) * 255
						sa += a
						cnt++
					}
				}
			case isGray:
				for py := sy0; py < sy1; py++ {
					rowOff := py * grayImg.Stride
					for px := sx0; px < sx1; px++ {
						gv := uint64(grayImg.Pix[rowOff+px]) * 255
						sr += gv
						sg += gv
						sbSum += gv
						sa += 255
						cnt++
					}
				}
			default:
				for py := sy0; py < sy1; py++ {
					ay := sb.Min.Y + py
					for px := sx0; px < sx1; px++ {
						r16, g16, b16, a16 := src.At(sb.Min.X+px, ay).RGBA()
						a := uint64(a16 >> 8)
						sr += uint64(r16>>8) * 255
						sg += uint64(g16>>8) * 255
						sbSum += uint64(b16>>8) * 255
						sa += a
						cnt++
					}
				}
			}
			dOff := y*dst.Stride + x*4
			if cnt == 0 {
				continue
			}
			avgA := clampU8(sa / cnt)
			if sa > 0 {
				dst.Pix[dOff] = clampU8(sr / sa)
				dst.Pix[dOff+1] = clampU8(sg / sa)
				dst.Pix[dOff+2] = clampU8(sbSum / sa)
			}
			dst.Pix[dOff+3] = avgA
		}
	}
	return dst
}

func hasTransparency(img *image.NRGBA) bool {
	for y := 0; y < img.Rect.Dy(); y++ {
		off := y * img.Stride
		for x := 0; x < img.Rect.Dx(); x++ {
			if img.Pix[off+x*4+3] < 250 {
				return true
			}
		}
	}
	return false
}

func writeMediaSecurityHeaders(w http.ResponseWriter, contentType, cacheControl string) {
	if contentType != "" {
		w.Header().Set("Content-Type", contentType)
	}
	w.Header().Set("Cache-Control", cacheControl)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
}

func (s *Service) serveCachedThumb(w http.ResponseWriter, key, cacheControl string) bool {
	if cachedBytes, cachedCT, ok := s.thumbCache.Get(key); ok {
		writeMediaSecurityHeaders(w, cachedCT, cacheControl)
		_, _ = w.Write(cachedBytes)
		return true
	}
	return false
}

func (s *Service) getOrBuildThumbnail(ctx context.Context, key string, loadAndCheck func() ([]byte, string, bool)) ([]byte, string, bool) {
	if cachedBytes, cachedCT, ok := s.thumbCache.Get(key); ok {
		return cachedBytes, cachedCT, true
	}

	for attempt := 0; attempt < 2; attempt++ {
		if ctx.Err() != nil {
			return nil, "", false
		}
		s.thumbFlightMu.Lock()
		if s.thumbFlights == nil {
			s.thumbFlights = make(map[string]*thumbFlight)
		}
		if existing, ok := s.thumbFlights[key]; ok {
			s.thumbFlightMu.Unlock()
			select {
			case <-existing.done:
				if existing.leaderCanceled && ctx.Err() == nil {
					continue
				}
				return existing.data, existing.contentType, existing.ok
			case <-ctx.Done():
				return nil, "", false
			}
		}
		flight := &thumbFlight{done: make(chan struct{})}
		s.thumbFlights[key] = flight
		s.thumbFlightMu.Unlock()

		s.runThumbFlight(ctx, key, flight, loadAndCheck)
		return flight.data, flight.contentType, flight.ok
	}
	return nil, "", false
}

func (s *Service) runThumbFlight(ctx context.Context, key string, flight *thumbFlight, loadAndCheck func() ([]byte, string, bool)) {
	defer func() {
		s.thumbFlightMu.Lock()
		delete(s.thumbFlights, key)
		s.thumbFlightMu.Unlock()
		close(flight.done)
	}()

	if cachedBytes, cachedCT, ok := s.thumbCache.Get(key); ok {
		flight.data = cachedBytes
		flight.contentType = cachedCT
		flight.ok = true
		return
	}

	if s.thumbSem != nil {
		select {
		case s.thumbSem <- struct{}{}:
			defer func() { <-s.thumbSem }()
		case <-ctx.Done():
			flight.leaderCanceled = true
			return
		}
	}
	if ctx.Err() != nil {
		flight.leaderCanceled = true
		return
	}

	rawBytes, safeMIME, ok := loadAndCheck()
	if !ok {
		return
	}
	thumbBytes, thumbCT, ok := buildThumbnail(rawBytes, safeMIME, thumbMaxWidth)
	if !ok {
		return
	}
	s.thumbCache.Set(key, thumbBytes, thumbCT)
	flight.data = thumbBytes
	flight.contentType = thumbCT
	flight.ok = true
}

func redactedPathExt(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return ""
	}
	ext := strings.ToLower(path.Ext(u.Path))
	if len(ext) < 2 || len(ext) > 9 || ext[0] != '.' {
		return ""
	}
	for i := 1; i < len(ext); i++ {
		c := ext[i]
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')) {
			return ""
		}
	}
	return ext
}

func isAVIFPrefix(data []byte) bool {
	if len(data) < 12 || string(data[4:8]) != "ftyp" {
		return false
	}
	boxSize := int(data[0])<<24 | int(data[1])<<16 | int(data[2])<<8 | int(data[3])
	limit := len(data)
	if boxSize >= 12 && boxSize < limit {
		limit = boxSize
	}
	if limit > 64 {
		limit = 64
	}
	// Major brand sits at offset 8; compatible brands follow at 4-byte aligned offsets starting at 16.
	if limit >= 12 {
		major := string(data[8:12])
		if major == "avif" || major == "avis" {
			return true
		}
	}
	for off := 16; off+4 <= limit; off += 4 {
		brand := string(data[off : off+4])
		if brand == "avif" || brand == "avis" {
			return true
		}
	}
	return false
}

func normalizeRasterMIME(m string) string {
	switch m {
	case "image/jpg", "image/pjpeg":
		return "image/jpeg"
	case "image/x-png":
		return "image/png"
	default:
		return m
	}
}

func parseSafeMediaType(contentType string) string {
	mt, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		mt = strings.Split(contentType, ";")[0]
	}
	return strings.ToLower(strings.TrimSpace(mt))
}

func detectSafeRasterImage(data []byte, contentType string) (string, string) {
	mediaType := parseSafeMediaType(contentType)
	if blockedMediaContentTypes[mediaType] {
		return "", ""
	}
	if isAVIFPrefix(data) {
		return "image/avif", "avif"
	}
	sniffed := strings.ToLower(http.DetectContentType(data))
	if ext, ok := allowedImageMIMEs[sniffed]; ok {
		return normalizeRasterMIME(sniffed), ext
	}
	// Accept declared AVIF even when the prefix is shorter than expected, provided header is not blocked.
	if mediaType == "image/avif" {
		return "image/avif", "avif"
	}
	return "", ""
}

func imageFallbackReferer(target *url.URL) string {
	if target == nil {
		return ""
	}
	h := strings.ToLower(target.Hostname())
	switch {
	case strings.HasSuffix(h, ".sinaimg.cn"):
		return "https://weibo.com/"
	case strings.HasSuffix(h, ".hdslb.com"):
		return "https://www.bilibili.com/"
	case strings.HasSuffix(h, ".qpic.cn"), strings.HasSuffix(h, ".qlogo.cn"):
		return "https://mp.weixin.qq.com/"
	case strings.HasSuffix(h, ".zhimg.com"):
		return "https://www.zhihu.com/"
	case strings.HasSuffix(h, ".byteimg.com"):
		return "https://juejin.cn/"
	default:
		return target.Scheme + "://" + target.Host + "/"
	}
}

func shouldRetryRefererStatus(statusCode int) bool {
	switch statusCode {
	case http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden,
		http.StatusNotFound, http.StatusPreconditionFailed, http.StatusTeapot:
		return true
	default:
		return false
	}
}

func shouldRetryMediaProxyWithFallback(err error, statusCode int) bool {
	if errors.Is(err, httputil.ErrBlockedHost) || errors.Is(err, context.Canceled) {
		return false
	}
	if err != nil {
		return true
	}
	switch statusCode {
	case http.StatusUnauthorized, http.StatusForbidden,
		http.StatusPreconditionFailed, http.StatusTeapot,
		http.StatusTooManyRequests, http.StatusUnavailableForLegalReasons:
		return true
	default:
		return statusCode >= 500 && statusCode <= 599
	}
}

// ProxyImage streams a remote image safely with SSRF protection and anti-hotlink Referer header.
func (s *Service) ProxyImage(w http.ResponseWriter, r *http.Request, proxyURL string) {
	s.ProxyImageWithFallback(w, r, proxyURL, "")
}

// ProxyImageWithFallback streams a remote image using primaryProxy and retries once via fallbackProxy
// when a direct request fails with a retryable network error or anti-hotlink / 429 / 5xx status.
func (s *Service) ProxyImageWithFallback(w http.ResponseWriter, r *http.Request, primaryProxy, fallbackProxy string) {
	rawURL := strings.TrimSpace(r.URL.Query().Get("url"))
	if rawURL == "" {
		applog.L("media").Warn("media proxy failed", "req_id", applog.RequestID(r.Context()), "status", http.StatusBadRequest, "reason", "missing url parameter")
		http.Error(w, "missing url parameter", http.StatusBadRequest)
		return
	}
	redactedHost := applog.RedactURL(rawURL)
	pathExt := redactedPathExt(rawURL)
	primaryProxy = strings.TrimSpace(primaryProxy)
	fallbackProxy = strings.TrimSpace(fallbackProxy)
	hasAnyProxy := primaryProxy != "" || fallbackProxy != ""

	// Never allow private/loopback IP access from the image proxy endpoint.
	var parsed *url.URL
	var err error
	if hasAnyProxy {
		parsed, err = httputil.ValidateURLForProxy(rawURL, false)
	} else {
		parsed, err = httputil.ValidateURL(rawURL, false)
	}
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, httputil.ErrBlockedHost) {
			status = http.StatusForbidden
		}
		applog.L("media").Warn("media proxy failed",
			"req_id", applog.RequestID(r.Context()),
			"host", redactedHost,
			"path_ext", pathExt,
			"via_proxy", primaryProxy != "",
			"status", status,
			"reason", applog.RedactError(err),
		)
		http.Error(w, err.Error(), status)
		return
	}

	wantThumb := r.URL.Query().Get("thumb") == "1"
	thumbCacheKey := "proxy:" + parsed.String()
	if wantThumb && s.serveCachedThumb(w, thumbCacheKey, "private, max-age=604800") {
		return
	}

	const ua = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
	const accept = "image/avif,image/webp,image/apng,image/*,*/*;q=0.8"
	referer := strings.TrimSpace(r.URL.Query().Get("ref"))
	if referer == "" {
		referer = imageFallbackReferer(parsed)
	}
	refererHost := applog.RedactURL(referer)

	doAttempt := func(pURL string, timeout time.Duration) (*http.Response, error) {
		client, cErr := httputil.NewClient(httputil.ClientOptions{
			ProxyURL:       pURL,
			Timeout:        timeout,
			AllowPrivateIP: false,
		})
		if cErr != nil {
			return nil, cErr
		}
		return doImageRequestWithRetry(r.Context(), client, parsed, referer, ua, accept, "", "")
	}

	usedProxy := primaryProxy != ""
	initialTimeout := 20 * time.Second
	if primaryProxy == "" && fallbackProxy != "" {
		// Fail over faster when a direct connection stalls on a blocked host and a fallback proxy is available.
		initialTimeout = 10 * time.Second
	}
	resp, err := doAttempt(primaryProxy, initialTimeout)
	if primaryProxy == "" && fallbackProxy != "" {
		status := 0
		if resp != nil {
			status = resp.StatusCode
		}
		if shouldRetryMediaProxyWithFallback(err, status) {
			applog.L("media").Info("media proxy direct fetch failed, retrying via proxy",
				"req_id", applog.RequestID(r.Context()),
				"host", redactedHost,
				"path_ext", pathExt,
				"referer_host", refererHost,
				"proxy_host", applog.RedactURL(fallbackProxy),
				"direct_status", status,
				"direct_error", applog.RedactError(err),
			)
			if resp != nil {
				resp.Body.Close()
			}
			usedProxy = true
			resp, err = doAttempt(fallbackProxy, 20*time.Second)
		}
	}
	if err != nil {
		status := http.StatusBadGateway
		msg := "upstream fetch failed"
		if errors.Is(err, httputil.ErrBlockedHost) {
			status = http.StatusForbidden
			msg = err.Error()
		}
		applog.L("media").Warn("media proxy failed",
			"req_id", applog.RequestID(r.Context()),
			"host", redactedHost,
			"path_ext", pathExt,
			"referer_host", refererHost,
			"via_proxy", usedProxy,
			"status", status,
			"reason", applog.RedactError(err),
		)
		http.Error(w, msg, status)
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 400 {
		applog.L("media").Warn("media proxy failed",
			"req_id", applog.RequestID(r.Context()),
			"host", redactedHost,
			"path_ext", pathExt,
			"referer_host", refererHost,
			"via_proxy", usedProxy,
			"status", http.StatusBadGateway,
			"upstream_status", resp.StatusCode,
		)
		http.Error(w, fmt.Sprintf("upstream status %d", resp.StatusCode), http.StatusBadGateway)
		return
	}

	// Strictly validate raster image MIME types to block HTML/SVG same-origin XSS.
	rawCT := resp.Header.Get("Content-Type")
	mediaType, _, _ := mime.ParseMediaType(rawCT)
	mediaType = strings.ToLower(strings.TrimSpace(mediaType))

	var prefixBuf [512]byte
	n, readErr := io.ReadFull(resp.Body, prefixBuf[:])
	if readErr != nil && readErr != io.EOF && readErr != io.ErrUnexpectedEOF {
		applog.L("media").Warn("media proxy failed",
			"req_id", applog.RequestID(r.Context()),
			"host", redactedHost,
			"path_ext", pathExt,
			"referer_host", refererHost,
			"via_proxy", usedProxy,
			"status", http.StatusBadGateway,
			"reason", "read upstream prefix failed",
			"error", applog.RedactError(readErr),
		)
		http.Error(w, "failed reading upstream image", http.StatusBadGateway)
		return
	}
	sniffed := strings.ToLower(http.DetectContentType(prefixBuf[:n]))

	safeMIME, _ := detectSafeRasterImage(prefixBuf[:n], rawCT)
	if safeMIME == "" {
		applog.L("media").Warn("media proxy failed",
			"req_id", applog.RequestID(r.Context()),
			"host", redactedHost,
			"path_ext", pathExt,
			"referer_host", refererHost,
			"via_proxy", usedProxy,
			"status", http.StatusUnsupportedMediaType,
			"reason", "non-raster content-type",
			"content_type", mediaType,
			"sniffed", sniffed,
		)
		http.Error(w, "upstream response is not a safe raster image", http.StatusUnsupportedMediaType)
		return
	}

	if resp.ContentLength > maxImageBytes {
		applog.L("media").Warn("media proxy failed",
			"req_id", applog.RequestID(r.Context()),
			"host", redactedHost,
			"path_ext", pathExt,
			"referer_host", refererHost,
			"via_proxy", usedProxy,
			"status", http.StatusRequestEntityTooLarge,
			"reason", "image exceeds max size",
			"content_length", resp.ContentLength,
		)
		http.Error(w, "image exceeds maximum allowed size", http.StatusRequestEntityTooLarge)
		return
	}

	if wantThumb {
		rawBytes, readThumbErr := readBoundedImageBytes(prefixBuf[:n], resp.Body, maxImageBytes)
		if readThumbErr != nil {
			applog.L("media").Warn("media proxy failed",
				"req_id", applog.RequestID(r.Context()),
				"host", redactedHost,
				"path_ext", pathExt,
				"referer_host", refererHost,
				"via_proxy", usedProxy,
				"status", http.StatusBadGateway,
				"reason", "upstream read failed",
				"error", applog.RedactError(readThumbErr),
			)
			http.Error(w, "upstream read failed", http.StatusBadGateway)
			return
		}
		if r.Context().Err() != nil {
			return
		}
		if thumbBytes, thumbCT, ok := s.getOrBuildThumbnail(r.Context(), thumbCacheKey, func() ([]byte, string, bool) {
			return rawBytes, safeMIME, true
		}); ok {
			writeMediaSecurityHeaders(w, thumbCT, "private, max-age=604800")
			_, _ = w.Write(thumbBytes)
			return
		}
		if r.Context().Err() != nil {
			return
		}
		writeMediaSecurityHeaders(w, safeMIME, "private, max-age=604800")
		_, _ = w.Write(rawBytes)
		return
	}

	writeMediaSecurityHeaders(w, safeMIME, "private, max-age=604800")
	_, wErr := w.Write(prefixBuf[:n])
	var written int64
	var copyErr error
	truncated := false
	if wErr == nil && maxImageBytes > n {
		remaining := int64(maxImageBytes - n)
		written, copyErr = io.Copy(w, io.LimitReader(resp.Body, remaining))
		if copyErr == nil && written == remaining {
			var probe [1]byte
			pn, probeErr := resp.Body.Read(probe[:])
			if pn > 0 {
				truncated = true
			} else if probeErr != nil && probeErr != io.EOF {
				copyErr = probeErr
			}
		}
	}
	if (wErr != nil && r.Context().Err() == nil) || (copyErr != nil && r.Context().Err() == nil) || truncated {
		firstErr := wErr
		if firstErr == nil {
			firstErr = copyErr
		}
		applog.L("media").Warn("media proxy stream incomplete",
			"req_id", applog.RequestID(r.Context()),
			"host", redactedHost,
			"path_ext", pathExt,
			"referer_host", refererHost,
			"via_proxy", usedProxy,
			"bytes_written", int64(n)+written,
			"truncated", truncated,
			"error", applog.RedactError(firstErr),
		)
	}
}

func readBoundedImageBytes(prefix []byte, body io.Reader, maxTotal int) ([]byte, error) {
	var buf bytes.Buffer
	buf.Write(prefix)
	if maxTotal > len(prefix) {
		if _, err := io.Copy(&buf, io.LimitReader(body, int64(maxTotal-len(prefix)))); err != nil {
			return nil, err
		}
	}
	return buf.Bytes(), nil
}

// ServeAsset serves an archived offline image from /data/assets safely.
func (s *Service) ServeAsset(w http.ResponseWriter, r *http.Request, prefix, filename string) {
	if s == nil || s.store == nil || s.store.AssetsDir == "" {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	rel := prefix + "/" + filename
	if !db.IsValidAssetRelPath(rel) {
		http.Error(w, "invalid asset path", http.StatusBadRequest)
		return
	}
	absDir, err := filepath.Abs(s.store.AssetsDir)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	target := filepath.Join(absDir, prefix, filename)
	checkRel, err := filepath.Rel(absDir, target)
	if err != nil || strings.HasPrefix(checkRel, "..") {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.URL.Query().Get("thumb") == "1" {
		thumbBytes, thumbCT, ok := s.getOrBuildThumbnail(r.Context(), rel, func() ([]byte, string, bool) {
			f, openErr := os.Open(target)
			if openErr != nil {
				applog.L("media").Warn("media asset thumbnail open failed", "asset_rel", rel, "error", applog.RedactError(openErr))
				return nil, "", false
			}
			rawBytes, readErr := io.ReadAll(io.LimitReader(f, maxImageBytes+1))
			_ = f.Close()
			if readErr != nil || len(rawBytes) == 0 || len(rawBytes) > maxImageBytes {
				if r.Context().Err() == nil {
					applog.L("media").Warn("media asset thumbnail read failed", "asset_rel", rel, "bytes", len(rawBytes), "error", applog.RedactError(readErr))
				}
				return nil, "", false
			}
			sniffed := strings.ToLower(http.DetectContentType(rawBytes))
			return rawBytes, sniffed, true
		})
		if ok {
			writeMediaSecurityHeaders(w, thumbCT, "private, max-age=31536000, immutable")
			_, _ = w.Write(thumbBytes)
			return
		}
		if r.Context().Err() != nil {
			return
		}
	}
	info, statErr := os.Stat(target)
	if statErr != nil || info.IsDir() {
		applog.L("media").Warn("media asset missing on disk",
			"req_id", applog.RequestID(r.Context()),
			"asset_rel", rel,
			"error", applog.RedactError(statErr),
		)
		http.NotFound(w, r)
		return
	}
	writeMediaSecurityHeaders(w, "", "private, max-age=31536000, immutable")
	http.ServeFile(w, r, target)
}

// ArchiveEntryMedia downloads images referenced in an entry's HTML to local AssetsDir and rewrites URLs.
func (s *Service) ArchiveEntryMedia(ctx context.Context, entryID int64, proxyURL string, allowPrivate bool) (int, error) {
	return s.ArchiveEntryMediaWithFallback(ctx, entryID, proxyURL, "", allowPrivate)
}

// HasUnarchivedExternalMedia reports whether content/fulltext HTML or thumbnail still references
// any unlocalized http(s) image URL that could be backfilled.
func HasUnarchivedExternalMedia(contentHTML, fulltextHTML, thumbnailURL string) bool {
	if isHTTPURL(thumbnailURL) {
		return true
	}
	hasHTTP := func(s string) bool {
		if s == "" {
			return false
		}
		lower := strings.ToLower(s)
		return strings.Contains(lower, "http://") || strings.Contains(lower, "https://")
	}
	if !hasHTTP(contentHTML) && !hasHTTP(fulltextHTML) {
		return false
	}
	checkHTML := func(rawHTML string) bool {
		if !hasHTTP(rawHTML) {
			return false
		}
		doc, err := html.Parse(strings.NewReader(rawHTML))
		if err != nil {
			return false
		}
		found := false
		var walk func(*html.Node)
		walk = func(n *html.Node) {
			if found {
				return
			}
			if n.Type == html.ElementNode {
				tag := strings.ToLower(n.Data)
				switch tag {
				case "img":
					for _, a := range n.Attr {
						k := strings.ToLower(a.Key)
						if k == "src" || isLazyAttrKey(k) {
							if isHTTPURL(a.Val) {
								found = true
								return
							}
						} else if k == "srcset" {
							for _, part := range readability.SplitSrcsetCandidates(a.Val) {
								fields := strings.Fields(part)
								if len(fields) > 0 && isHTTPURL(fields[0]) {
									found = true
									return
								}
							}
						}
					}
				case "source":
					if n.Parent != nil && strings.EqualFold(n.Parent.Data, "picture") {
						for _, a := range n.Attr {
							k := strings.ToLower(a.Key)
							if k == "src" && isHTTPURL(a.Val) {
								found = true
								return
							}
							if k == "srcset" {
								for _, part := range readability.SplitSrcsetCandidates(a.Val) {
									fields := strings.Fields(part)
									if len(fields) > 0 && isHTTPURL(fields[0]) {
										found = true
										return
									}
								}
							}
						}
					}
				case "video":
					for _, a := range n.Attr {
						if strings.EqualFold(a.Key, "poster") && isHTTPURL(a.Val) {
							found = true
							return
						}
					}
				}
			}
			for c := n.FirstChild; c != nil && !found; c = c.NextSibling {
				walk(c)
			}
		}
		walk(doc)
		return found
	}
	return checkHTML(contentHTML) || checkHTML(fulltextHTML)
}

// ArchiveEntryMediaWithFallback downloads images (img src, srcset, picture source, video poster, thumbnail)
// using primaryProxy and retrying with fallbackProxy if needed, rewriting URLs to /api/media/asset/...
func (s *Service) ArchiveEntryMediaWithFallback(ctx context.Context, entryID int64, primaryProxy, fallbackProxy string, allowPrivate bool) (int, error) {
	stats, err := s.ArchiveEntryMediaDetailed(ctx, entryID, primaryProxy, fallbackProxy, allowPrivate)
	return stats.Downloaded, err
}

// ArchiveEntryMediaDetailed downloads images for entryID and returns per-entry download/failure statistics.
func (s *Service) ArchiveEntryMediaDetailed(ctx context.Context, entryID int64, primaryProxy, fallbackProxy string, allowPrivate bool) (ArchiveStats, error) {
	var stats ArchiveStats
	unlock, lockErr := s.acquireEntryLock(ctx, entryID)
	if lockErr != nil {
		return stats, lockErr
	}
	defer unlock()

	entry, err := s.store.GetEntry(ctx, entryID)
	if err != nil || entry == nil {
		return stats, fmt.Errorf("entry not found")
	}

	primaryProxy = strings.TrimSpace(primaryProxy)
	fallbackProxy = strings.TrimSpace(fallbackProxy)

	client, err := httputil.NewClient(httputil.ClientOptions{
		ProxyURL:       primaryProxy,
		Timeout:        20 * time.Second,
		AllowPrivateIP: allowPrivate,
	})
	if err != nil {
		return stats, err
	}

	var fallbackClient *http.Client
	if fallbackProxy != "" && fallbackProxy != primaryProxy {
		fallbackClient, _ = httputil.NewClient(httputil.ClientOptions{
			ProxyURL:       fallbackProxy,
			Timeout:        20 * time.Second,
			AllowPrivateIP: allowPrivate,
		})
	}

	hasProxy := primaryProxy != "" || fallbackProxy != ""
	feedDir := db.ResolveFeedAssetDir(s.store.AssetsDir, entry.FeedID, entry.FeedTitle)
	downloaded := 0
	urlCache := make(map[string]string)
	failedSeen := make(map[string]struct{})
	// Pin every asset path referenced during this archive run until after tx.Commit() so concurrent GC cannot delete it.
	var unpins []func()
	defer func() {
		for _, fn := range unpins {
			fn()
		}
	}()
	pinAsset := func(assetURL string) {
		if unpin := s.store.PinAssetInFlight(assetURL); unpin != nil {
			unpins = append(unpins, unpin)
		}
	}
	fetchLocal := func(rawURL string) (string, bool) {
		trimmed := strings.TrimSpace(rawURL)
		if strings.HasPrefix(trimmed, "/api/media/asset/") {
			pinAsset(trimmed)
			stats.Skipped++
			return trimmed, true
		}
		if !isHTTPURL(trimmed) {
			return "", false
		}
		if cached, ok := urlCache[trimmed]; ok {
			return cached, cached != ""
		}
		localPath, ok, failReason := s.downloadAssetWithFallback(ctx, client, fallbackClient, trimmed, entry.URL, feedDir, allowPrivate, hasProxy, pinAsset)
		if ok {
			urlCache[trimmed] = localPath
			downloaded++
			stats.Downloaded++
			return localPath, true
		}
		urlCache[trimmed] = ""
		if _, seen := failedSeen[trimmed]; !seen {
			failedSeen[trimmed] = struct{}{}
			stats.Failed++
			if stats.FirstFailedHost == "" {
				stats.FirstFailedHost = applog.RedactURL(trimmed)
				stats.FirstReason = failReason
			}
		}
		return "", false
	}

	rewriteSrcset := func(rawSrcset string, stripFailedExternal bool) (string, bool) {
		parts := readability.SplitSrcsetCandidates(rawSrcset)
		out := make([]string, 0, len(parts))
		changed := false
		for _, part := range parts {
			fields := strings.Fields(part)
			if len(fields) == 0 {
				continue
			}
			u := fields[0]
			if strings.HasPrefix(u, "/api/media/asset/") {
				pinAsset(u)
				out = append(out, strings.Join(fields, " "))
				continue
			}
			if isHTTPURL(u) {
				if localPath, ok := fetchLocal(u); ok {
					fields[0] = localPath
					out = append(out, strings.Join(fields, " "))
					changed = true
					continue
				}
				if stripFailedExternal {
					changed = true
					continue
				}
			}
			out = append(out, strings.Join(fields, " "))
		}
		return strings.Join(out, ", "), changed
	}

	rewriteHTML := func(rawHTML string) string {
		if strings.TrimSpace(rawHTML) == "" {
			return rawHTML
		}
		doc, err := html.Parse(strings.NewReader(rawHTML))
		if err != nil {
			return rawHTML
		}
		changed := false

		// First pass: localize <img> elements and record whether each <img> has a local src.
		var walkImgs func(*html.Node)
		walkImgs = func(n *html.Node) {
			if n.Type == html.ElementNode && strings.EqualFold(n.Data, "img") {
				srcIdx := -1
				srcVal := ""
				lazyVal := ""
				srcsetIdx := -1
				srcsetVal := ""
				for i, a := range n.Attr {
					k := strings.ToLower(a.Key)
					if k == "src" {
						srcIdx = i
						srcVal = strings.TrimSpace(a.Val)
					} else if k == "srcset" {
						srcsetIdx = i
						srcsetVal = strings.TrimSpace(a.Val)
					} else if isLazyAttrKey(k) && lazyVal == "" {
						v := strings.TrimSpace(a.Val)
						if isHTTPURL(v) {
							lazyVal = v
						}
					}
				}
				targetURL := srcVal
				if !isHTTPURL(targetURL) && !strings.HasPrefix(targetURL, "/api/media/asset/") {
					targetURL = lazyVal
				}
				imgLocalized := strings.HasPrefix(targetURL, "/api/media/asset/")
				if isHTTPURL(targetURL) {
					if localPath, ok := fetchLocal(targetURL); ok {
						if srcIdx >= 0 {
							n.Attr[srcIdx].Val = localPath
						} else {
							n.Attr = append(n.Attr, html.Attribute{Key: "src", Val: localPath})
						}
						changed = true
						imgLocalized = true
					}
				}
				if srcsetIdx >= 0 && srcsetVal != "" {
					if nextSrcset, sc := rewriteSrcset(srcsetVal, imgLocalized); sc {
						changed = true
						if nextSrcset == "" {
							n.Attr = append(n.Attr[:srcsetIdx], n.Attr[srcsetIdx+1:]...)
						} else {
							n.Attr[srcsetIdx].Val = nextSrcset
						}
					}
				}
			}
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				walkImgs(c)
			}
		}
		walkImgs(doc)

		// Second pass: localize <picture> <source> and <video poster>.
		var walkMedia func(*html.Node)
		walkMedia = func(n *html.Node) {
			if n.Type == html.ElementNode {
				tag := strings.ToLower(n.Data)
				if tag == "source" && n.Parent != nil && strings.EqualFold(n.Parent.Data, "picture") {
					hasLocalizedSiblingImg := pictureHasLocalizedImg(n.Parent)
					out := make([]html.Attribute, 0, len(n.Attr))
					for _, a := range n.Attr {
						k := strings.ToLower(a.Key)
						if k == "src" {
							v := strings.TrimSpace(a.Val)
							if isHTTPURL(v) {
								if localPath, ok := fetchLocal(v); ok {
									a.Val = localPath
									changed = true
								} else if hasLocalizedSiblingImg {
									changed = true
									continue
								}
							}
						} else if k == "srcset" && strings.TrimSpace(a.Val) != "" {
							if nextSrcset, sc := rewriteSrcset(a.Val, hasLocalizedSiblingImg); sc {
								changed = true
								if nextSrcset == "" {
									continue
								}
								a.Val = nextSrcset
							}
						}
						out = append(out, a)
					}
					n.Attr = out
				} else if tag == "video" {
					for i, a := range n.Attr {
						if strings.EqualFold(a.Key, "poster") && isHTTPURL(a.Val) {
							if localPath, ok := fetchLocal(a.Val); ok {
								n.Attr[i].Val = localPath
								changed = true
							}
						}
					}
				}
			}
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				walkMedia(c)
			}
		}
		walkMedia(doc)

		if !changed {
			return rawHTML
		}
		var buf strings.Builder
		if body := findBody(doc); body != nil {
			for c := body.FirstChild; c != nil; c = c.NextSibling {
				_ = html.Render(&buf, c)
			}
			return buf.String()
		}
		return rawHTML
	}

	newContent := rewriteHTML(entry.ContentHTML)
	newFulltext := rewriteHTML(entry.FulltextHTML)
	newThumb := entry.ThumbnailURL
	if isHTTPURL(newThumb) {
		if localPath, ok := fetchLocal(newThumb); ok {
			newThumb = localPath
		}
	}

	// Update each field conditionally inside a single transaction so concurrent fulltext extraction is never overwritten and sync_seq advances atomically.
	tx, err := s.store.DB.BeginTx(ctx, nil)
	if err != nil {
		return stats, err
	}
	defer func() { _ = tx.Rollback() }()

	changed := false
	if newContent != entry.ContentHTML {
		if res, err := tx.ExecContext(ctx, `
			UPDATE entries SET content_html = ?, is_media_archived = 1
			WHERE id = ? AND content_html = ?
		`, newContent, entryID, entry.ContentHTML); err != nil {
			return stats, err
		} else if n, _ := res.RowsAffected(); n > 0 {
			changed = true
		}
	}
	if newFulltext != entry.FulltextHTML {
		if res, err := tx.ExecContext(ctx, `
			UPDATE entries SET fulltext_html = ?, is_media_archived = 1
			WHERE id = ? AND fulltext_html = ?
		`, newFulltext, entryID, entry.FulltextHTML); err != nil {
			return stats, err
		} else if n, _ := res.RowsAffected(); n > 0 {
			changed = true
		}
	}
	if newThumb != entry.ThumbnailURL {
		if res, err := tx.ExecContext(ctx, `
			UPDATE entries SET thumbnail_url = ?, is_media_archived = 1
			WHERE id = ? AND thumbnail_url = ?
		`, newThumb, entryID, entry.ThumbnailURL); err != nil {
			return stats, err
		} else if n, _ := res.RowsAffected(); n > 0 {
			changed = true
		}
	}
	if downloaded > 0 {
		if res, err := tx.ExecContext(ctx, `UPDATE entries SET is_media_archived = 1 WHERE id = ? AND is_media_archived = 0`, entryID); err != nil {
			return stats, err
		} else if n, _ := res.RowsAffected(); n > 0 {
			changed = true
		}
	}
	if changed {
		if _, err := db.TouchEntriesSyncSeqTx(ctx, tx, []int64{entryID}); err != nil {
			return stats, err
		}
	}
	if err := tx.Commit(); err != nil {
		return stats, err
	}
	if stats.Failed > 0 {
		applog.L("media").Warn("entry media archive completed with failures",
			"entry_id", entryID,
			"feed_id", entry.FeedID,
			"downloaded", stats.Downloaded,
			"failed", stats.Failed,
			"first_failed_host", stats.FirstFailedHost,
			"first_reason", stats.FirstReason,
		)
	}
	return stats, nil
}

func isAllowedMediaPath(p string, q url.Values) bool {
	if p == "/api/media/proxy" {
		return strings.TrimSpace(q.Get("url")) != ""
	}
	if strings.HasPrefix(p, "/api/media/asset/") {
		rel := strings.TrimPrefix(p, "/api/media/asset/")
		return db.IsValidAssetRelPath(rel)
	}
	return false
}

func computeMediaHMAC(secret, path, canonicalQuery string, userID, exp int64) []byte {
	mac := hmac.New(sha256.New, []byte(secret))
	fmt.Fprintf(mac, "GET|%s|%s|%d|%d", path, canonicalQuery, userID, exp)
	return mac.Sum(nil)
}

// SignMediaPath signs a relative /api/media/proxy or /api/media/asset/... path for short-lived read-only access.
func (s *Service) SignMediaPath(ctx context.Context, userID int64, rawPath string, ttl time.Duration) (string, int64, error) {
	if userID <= 0 {
		return "", 0, fmt.Errorf("invalid user id")
	}
	u, err := url.Parse(strings.TrimSpace(rawPath))
	if err != nil || u.Scheme != "" || u.Host != "" {
		return "", 0, fmt.Errorf("invalid relative media path")
	}
	q := u.Query()
	q.Del("uid")
	q.Del("exp")
	q.Del("sig")
	if !isAllowedMediaPath(u.Path, q) {
		return "", 0, fmt.Errorf("unsupported media path")
	}
	if ttl <= 0 {
		ttl = DefaultMediaSignTTL
	}
	secret, err := s.store.GetOrCreateInternalSecret(ctx, mediaHMACSecretKey)
	if err != nil {
		return "", 0, err
	}
	exp := time.Now().UTC().Add(ttl).Unix()
	canonicalQuery := q.Encode()
	sig := hex.EncodeToString(computeMediaHMAC(secret, u.Path, canonicalQuery, userID, exp))

	q.Set("uid", strconv.FormatInt(userID, 10))
	q.Set("exp", strconv.FormatInt(exp, 10))
	q.Set("sig", sig)
	return u.EscapedPath() + "?" + q.Encode(), exp, nil
}

// VerifyMediaRequest checks a signed GET/HEAD media request and returns the embedded userID if valid.
func (s *Service) VerifyMediaRequest(ctx context.Context, r *http.Request) (int64, bool) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return 0, false
	}
	q := r.URL.Query()
	uidStr := strings.TrimSpace(q.Get("uid"))
	expStr := strings.TrimSpace(q.Get("exp"))
	sigHex := strings.TrimSpace(q.Get("sig"))
	if uidStr == "" || expStr == "" || sigHex == "" {
		return 0, false
	}
	uid, err := strconv.ParseInt(uidStr, 10, 64)
	if err != nil || uid <= 0 {
		return 0, false
	}
	exp, err := strconv.ParseInt(expStr, 10, 64)
	if err != nil || time.Now().UTC().Unix() > exp {
		return 0, false
	}
	sigBytes, err := hex.DecodeString(sigHex)
	if err != nil || len(sigBytes) != sha256.Size {
		return 0, false
	}

	q.Del("uid")
	q.Del("exp")
	q.Del("sig")
	if !isAllowedMediaPath(r.URL.Path, q) {
		return 0, false
	}
	secret, err := s.store.GetOrCreateInternalSecret(ctx, mediaHMACSecretKey)
	if err != nil {
		return 0, false
	}
	expected := computeMediaHMAC(secret, r.URL.Path, q.Encode(), uid, exp)
	if !hmac.Equal(sigBytes, expected) {
		return 0, false
	}
	return uid, true
}

func doImageRequestWithRetry(ctx context.Context, client *http.Client, target *url.URL, referer, ua, accept, etag, lastMod string) (*http.Response, error) {
	makeReq := func(ref string) (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
		if err != nil {
			return nil, err
		}
		if ref != "" {
			req.Header.Set("Referer", ref)
		}
		if ua != "" {
			req.Header.Set("User-Agent", ua)
		}
		if accept != "" {
			req.Header.Set("Accept", accept)
		}
		if etag != "" {
			req.Header.Set("If-None-Match", etag)
		}
		if lastMod != "" {
			req.Header.Set("If-Modified-Since", lastMod)
		}
		return req, nil
	}

	candidates := make([]string, 0, 3)
	addCandidate := func(ref string) {
		for _, existing := range candidates {
			if existing == ref {
				return
			}
		}
		candidates = append(candidates, ref)
	}
	addCandidate(referer)
	addCandidate("")
	addCandidate(imageFallbackReferer(target))

	var lastResp *http.Response
	for i, ref := range candidates {
		req, err := makeReq(ref)
		if err != nil {
			return nil, err
		}
		resp, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		if i < len(candidates)-1 && shouldRetryRefererStatus(resp.StatusCode) {
			resp.Body.Close()
			continue
		}
		lastResp = resp
		break
	}
	return lastResp, nil
}

func isHTTPURL(raw string) bool {
	lower := strings.ToLower(strings.TrimSpace(raw))
	return strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://")
}

func isLazyAttrKey(k string) bool {
	switch k {
	case "data-src", "data-original", "data-actualsrc", "data-lazy-src",
		"data-orig-src", "data-lazyload", "data-hi-res-src",
		"data-large-file", "data-medium-file", "data-full-src",
		"data-echo", "data-url":
		return true
	default:
		return false
	}
}

func pictureHasLocalizedImg(pic *html.Node) bool {
	for c := pic.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode && strings.EqualFold(c.Data, "img") {
			for _, a := range c.Attr {
				if strings.EqualFold(a.Key, "src") && strings.HasPrefix(strings.TrimSpace(a.Val), "/api/media/asset/") {
					return true
				}
			}
		}
	}
	return false
}

func (s *Service) resolveCachedAssetDiskPath(assetPath string) (string, bool) {
	if !strings.HasPrefix(assetPath, "/api/media/asset/") || s.store == nil || s.store.AssetsDir == "" {
		return "", false
	}
	rel := strings.TrimPrefix(assetPath, "/api/media/asset/")
	if !db.IsValidAssetRelPath(rel) {
		return "", false
	}
	absRoot, err := filepath.Abs(s.store.AssetsDir)
	if err != nil {
		return "", false
	}
	target := filepath.Join(absRoot, filepath.FromSlash(rel))
	checkRel, err := filepath.Rel(absRoot, target)
	if err != nil || strings.HasPrefix(checkRel, "..") {
		return "", false
	}
	if _, statErr := os.Stat(target); statErr != nil {
		return "", false
	}
	return target, true
}

func (s *Service) downloadAssetWithFallback(ctx context.Context, client, fallbackClient *http.Client, rawURL, referer, feedDir string, allowPrivate, hasProxy bool, onPin func(assetPath string)) (string, bool, string) {
	var parsed *url.URL
	var err error
	if hasProxy {
		parsed, err = httputil.ValidateURLForProxy(rawURL, allowPrivate)
	} else {
		parsed, err = httputil.ValidateURL(rawURL, allowPrivate)
	}
	if err != nil {
		applog.L("media").Warn("media archive image failed",
			"host", applog.RedactURL(rawURL),
			"path_ext", redactedPathExt(rawURL),
			"reason", "validate_url",
			"error", applog.RedactError(err),
		)
		return "", false, "validate_url"
	}
	sourceURL := parsed.String()
	expectedPrefix := "/api/media/asset/" + feedDir + "/"

	var cached *db.AssetURLCacheEntry
	var cachedDiskPath string
	var condETag, condLastMod string
	if entry, cErr := s.store.GetAssetURLCache(ctx, sourceURL); cErr == nil && entry != nil {
		if strings.HasPrefix(entry.AssetPath, expectedPrefix) {
			if diskPath, ok := s.resolveCachedAssetDiskPath(entry.AssetPath); ok {
				if !entry.VerifiedAt.IsZero() && time.Since(entry.VerifiedAt) < assetURLCacheTTL {
					if onPin != nil {
						onPin(entry.AssetPath)
					}
					now := time.Now()
					_ = os.Chtimes(diskPath, now, now)
					return entry.AssetPath, true, ""
				}
				cached = entry
				cachedDiskPath = diskPath
				condETag = entry.ETag
				condLastMod = entry.LastModified
			} else {
				s.store.DeleteAssetURLCacheByURL(ctx, sourceURL)
			}
		}
	}

	if referer == "" {
		referer = imageFallbackReferer(parsed)
	}
	const ua = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
	const accept = "image/avif,image/webp,image/apng,image/*,*/*;q=0.8"

	resp, err := doImageRequestWithRetry(ctx, client, parsed, referer, ua, accept, condETag, condLastMod)
	if fallbackClient != nil {
		status := 0
		if resp != nil {
			status = resp.StatusCode
		}
		if shouldRetryMediaProxyWithFallback(err, status) {
			if resp != nil {
				resp.Body.Close()
			}
			resp, err = doImageRequestWithRetry(ctx, fallbackClient, parsed, referer, ua, accept, condETag, condLastMod)
		}
	}
	if err != nil {
		applog.L("media").Warn("media archive image failed",
			"host", applog.RedactURL(sourceURL),
			"path_ext", redactedPathExt(sourceURL),
			"reason", "http_error",
			"error", applog.RedactError(err),
		)
		return "", false, "http_error"
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotModified && cached != nil && cachedDiskPath != "" {
		if onPin != nil {
			onPin(cached.AssetPath)
		}
		now := time.Now().UTC()
		_ = os.Chtimes(cachedDiskPath, now, now)
		_ = s.store.UpsertAssetURLCache(ctx, db.AssetURLCacheEntry{
			SourceURL:    sourceURL,
			AssetPath:    cached.AssetPath,
			ETag:         strings.TrimSpace(resp.Header.Get("ETag")),
			LastModified: strings.TrimSpace(resp.Header.Get("Last-Modified")),
			VerifiedAt:   now,
		})
		return cached.AssetPath, true, ""
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		reason := fmt.Sprintf("http_status_%d", resp.StatusCode)
		applog.L("media").Warn("media archive image failed",
			"host", applog.RedactURL(sourceURL),
			"path_ext", redactedPathExt(sourceURL),
			"reason", reason,
			"upstream_status", resp.StatusCode,
		)
		return "", false, reason
	}

	// Sniff first 512 bytes before streaming the rest to disk to reject non-images early.
	var prefixBuf [512]byte
	nPrefix, readErr := io.ReadFull(resp.Body, prefixBuf[:])
	if readErr != nil && readErr != io.EOF && readErr != io.ErrUnexpectedEOF {
		applog.L("media").Warn("media archive image failed",
			"host", applog.RedactURL(sourceURL),
			"path_ext", redactedPathExt(sourceURL),
			"reason", "read_error",
			"error", applog.RedactError(readErr),
		)
		return "", false, "read_error"
	}
	if nPrefix == 0 {
		applog.L("media").Warn("media archive image failed",
			"host", applog.RedactURL(sourceURL),
			"path_ext", redactedPathExt(sourceURL),
			"reason", "read_error",
			"error", "empty response body",
		)
		return "", false, "read_error"
	}
	rawCT := resp.Header.Get("Content-Type")
	ext := detectSafeExtension(prefixBuf[:nPrefix], rawCT)
	if ext == "" {
		applog.L("media").Warn("media archive image failed",
			"host", applog.RedactURL(sourceURL),
			"path_ext", redactedPathExt(sourceURL),
			"reason", "unsupported_mime",
			"content_type", parseSafeMediaType(rawCT),
			"sniffed", strings.ToLower(http.DetectContentType(prefixBuf[:nPrefix])),
		)
		return "", false, "unsupported_mime"
	}

	logArchiveDiskOrReadErr := func(reason string, cause error, bytes int64) {
		applog.L("media").Warn("media archive image failed",
			"host", applog.RedactURL(sourceURL),
			"path_ext", redactedPathExt(sourceURL),
			"reason", reason,
			"bytes", bytes,
			"error", applog.RedactError(cause),
		)
	}

	tmpDir := s.store.AssetsDir
	if feedDir != "" {
		tmpDir = filepath.Join(s.store.AssetsDir, feedDir)
	}
	if err := os.MkdirAll(tmpDir, 0o755); err != nil {
		logArchiveDiskOrReadErr("disk_write_error", err, 0)
		return "", false, "disk_write_error"
	}
	tmp, tmpErr := os.CreateTemp(tmpDir, ".tmp-*")
	if tmpErr != nil {
		logArchiveDiskOrReadErr("disk_write_error", tmpErr, 0)
		return "", false, "disk_write_error"
	}
	tmpName := tmp.Name()
	cleanupTmp := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}

	hasher := sha256.New()
	mw := io.MultiWriter(tmp, hasher)
	var totalBytes int64
	wn, wErr := mw.Write(prefixBuf[:nPrefix])
	if wErr != nil {
		cleanupTmp()
		logArchiveDiskOrReadErr("disk_write_error", wErr, totalBytes)
		return "", false, "disk_write_error"
	}
	totalBytes += int64(wn)

	if readErr == nil && maxImageBytes+1 > nPrefix {
		buf := make([]byte, 32*1024)
		copied, cErr := io.CopyBuffer(mw, io.LimitReader(resp.Body, int64(maxImageBytes+1-nPrefix)), buf)
		if cErr != nil {
			cleanupTmp()
			logArchiveDiskOrReadErr("read_error", cErr, totalBytes+copied)
			return "", false, "read_error"
		}
		totalBytes += copied
	}
	if totalBytes == 0 || totalBytes > maxImageBytes {
		cleanupTmp()
		logArchiveDiskOrReadErr("read_error", fmt.Errorf("invalid image size: %d", totalBytes), totalBytes)
		return "", false, "read_error"
	}
	if cErr := tmp.Close(); cErr != nil {
		_ = os.Remove(tmpName)
		logArchiveDiskOrReadErr("disk_write_error", cErr, totalBytes)
		return "", false, "disk_write_error"
	}

	hexHash := hex.EncodeToString(hasher.Sum(nil))
	if feedDir == "" {
		feedDir = hexHash[:2]
	}
	filename := hexHash + "." + ext

	subDir := filepath.Join(s.store.AssetsDir, feedDir)
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		_ = os.Remove(tmpName)
		logArchiveDiskOrReadErr("disk_write_error", err, totalBytes)
		return "", false, "disk_write_error"
	}
	assetURL := "/api/media/asset/" + feedDir + "/" + filename
	// Pin before moving the temp file into its final asset path so GC cannot reap it before UpsertAssetURLCache or commit.
	if onPin != nil {
		onPin(assetURL)
	}
	target := filepath.Join(subDir, filename)
	if _, statErr := os.Stat(target); errors.Is(statErr, os.ErrNotExist) {
		if chErr := os.Chmod(tmpName, 0o644); chErr != nil {
			_ = os.Remove(tmpName)
			logArchiveDiskOrReadErr("disk_write_error", chErr, totalBytes)
			return "", false, "disk_write_error"
		}
		if rErr := os.Rename(tmpName, target); rErr != nil {
			_ = os.Remove(tmpName)
			logArchiveDiskOrReadErr("disk_write_error", rErr, totalBytes)
			return "", false, "disk_write_error"
		}
	} else if statErr == nil {
		_ = os.Remove(tmpName)
		now := time.Now()
		_ = os.Chtimes(target, now, now)
	} else {
		_ = os.Remove(tmpName)
		logArchiveDiskOrReadErr("disk_write_error", statErr, totalBytes)
		return "", false, "disk_write_error"
	}
	_ = s.store.UpsertAssetURLCache(ctx, db.AssetURLCacheEntry{
		SourceURL:    sourceURL,
		AssetPath:    assetURL,
		ETag:         strings.TrimSpace(resp.Header.Get("ETag")),
		LastModified: strings.TrimSpace(resp.Header.Get("Last-Modified")),
		VerifiedAt:   time.Now().UTC(),
	})
	return assetURL, true, ""
}

func detectSafeExtension(data []byte, contentType string) string {
	_, ext := detectSafeRasterImage(data, contentType)
	return ext
}

func findBody(n *html.Node) *html.Node {
	if n.Type == html.ElementNode && n.Data == "body" {
		return n
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if b := findBody(c); b != nil {
			return b
		}
	}
	return nil
}
