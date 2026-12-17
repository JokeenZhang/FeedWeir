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
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/feedweir/feedweir/internal/db"
	"github.com/feedweir/feedweir/internal/httputil"
	"github.com/feedweir/feedweir/internal/readability"
	"golang.org/x/net/html"
)

const (
	maxImageBytes        = 15 * 1024 * 1024
	DefaultMediaSignTTL  = 2 * time.Hour
	mediaHMACSecretKey   = "media_hmac_secret"
	assetURLCacheTTL     = 7 * 24 * time.Hour
	thumbMaxWidth        = 240
	thumbMaxPixels       = 36_000_000
	thumbCacheMaxBytes     = 8 * 1024 * 1024
	thumbCacheMaxAllowedMB = 64
	thumbCacheMaxEntries   = 512
	thumbSmallStaticMax    = 48 * 1024
	thumbDecodeConcurrency = 3
)

var (
	allowedImageMIMEs = map[string]string{
		"image/jpeg":               "jpg",
		"image/jpg":                "jpg",
		"image/png":                "png",
		"image/gif":                "gif",
		"image/webp":               "webp",
		"image/avif":               "avif",
		"image/x-icon":             "ico",
		"image/vnd.microsoft.icon": "ico",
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
	srcNRGBA := image.NewNRGBA(image.Rect(0, 0, srcW, srcH))
	draw.Draw(srcNRGBA, srcNRGBA.Bounds(), src, sb.Min, draw.Src)
	if dstW == srcW && dstH == srcH {
		return srcNRGBA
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
			for py := sy0; py < sy1; py++ {
				rowOff := py * srcNRGBA.Stride
				for px := sx0; px < sx1; px++ {
					off := rowOff + px*4
					a := uint64(srcNRGBA.Pix[off+3])
					sr += uint64(srcNRGBA.Pix[off]) * a
					sg += uint64(srcNRGBA.Pix[off+1]) * a
					sbSum += uint64(srcNRGBA.Pix[off+2]) * a
					sa += a
					cnt++
				}
			}
			dOff := y*dst.Stride + x*4
			if cnt == 0 {
				continue
			}
			avgA := uint8(sa / cnt)
			if sa > 0 {
				dst.Pix[dOff] = uint8(sr / sa)
				dst.Pix[dOff+1] = uint8(sg / sa)
				dst.Pix[dOff+2] = uint8(sbSum / sa)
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

// ProxyImage streams a remote image safely with SSRF protection and anti-hotlink Referer header.
func (s *Service) ProxyImage(w http.ResponseWriter, r *http.Request, proxyURL string) {
	rawURL := strings.TrimSpace(r.URL.Query().Get("url"))
	if rawURL == "" {
		http.Error(w, "missing url parameter", http.StatusBadRequest)
		return
	}

	// Never allow private/loopback IP access from the image proxy endpoint.
	var parsed *url.URL
	var err error
	if strings.TrimSpace(proxyURL) != "" {
		parsed, err = httputil.ValidateURLForProxy(rawURL, false)
	} else {
		parsed, err = httputil.ValidateURL(rawURL, false)
	}
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, httputil.ErrBlockedHost) {
			status = http.StatusForbidden
		}
		http.Error(w, err.Error(), status)
		return
	}

	wantThumb := r.URL.Query().Get("thumb") == "1"
	thumbCacheKey := "proxy:" + parsed.String()
	if wantThumb && s.serveCachedThumb(w, thumbCacheKey, "private, max-age=604800") {
		return
	}

	client, err := httputil.NewClient(httputil.ClientOptions{
		ProxyURL:       proxyURL,
		Timeout:        20 * time.Second,
		AllowPrivateIP: false,
	})
	if err != nil {
		http.Error(w, "proxy client error", http.StatusBadGateway)
		return
	}

	referer := strings.TrimSpace(r.URL.Query().Get("ref"))
	if referer == "" {
		referer = parsed.Scheme + "://" + parsed.Host + "/"
	}
	resp, err := doImageRequestWithRetry(r.Context(), client, parsed, referer, "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36", "image/avif,image/webp,image/apng,image/*,*/*;q=0.8", "", "")
	if err != nil {
		if errors.Is(err, httputil.ErrBlockedHost) {
			http.Error(w, err.Error(), http.StatusForbidden)
			return
		}
		http.Error(w, "upstream fetch failed", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 400 {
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
		http.Error(w, "failed reading upstream image", http.StatusBadGateway)
		return
	}
	sniffed := strings.ToLower(http.DetectContentType(prefixBuf[:n]))

	safeMIME := ""
	if _, ok := allowedImageMIMEs[mediaType]; ok {
		if mediaType == "image/avif" || strings.HasPrefix(sniffed, "image/") {
			safeMIME = mediaType
		}
	} else if (mediaType == "" || mediaType == "application/octet-stream") && allowedImageMIMEs[sniffed] != "" {
		safeMIME = sniffed
	}
	if safeMIME == "" {
		http.Error(w, "upstream response is not a safe raster image", http.StatusUnsupportedMediaType)
		return
	}

	if wantThumb {
		rawBytes, readThumbErr := readBoundedImageBytes(prefixBuf[:n], resp.Body, maxImageBytes)
		if readThumbErr != nil {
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
	_, _ = w.Write(prefixBuf[:n])
	if maxImageBytes > n {
		_, _ = io.Copy(w, io.LimitReader(resp.Body, int64(maxImageBytes-n)))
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
				return nil, "", false
			}
			rawBytes, readErr := io.ReadAll(io.LimitReader(f, maxImageBytes+1))
			_ = f.Close()
			if readErr != nil || len(rawBytes) == 0 || len(rawBytes) > maxImageBytes {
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
	writeMediaSecurityHeaders(w, "", "private, max-age=31536000, immutable")
	http.ServeFile(w, r, target)
}

// ArchiveEntryMedia downloads images referenced in an entry's HTML to local AssetsDir and rewrites URLs.
func (s *Service) ArchiveEntryMedia(ctx context.Context, entryID int64, proxyURL string, allowPrivate bool) (int, error) {
	return s.ArchiveEntryMediaWithFallback(ctx, entryID, proxyURL, "", allowPrivate)
}

// ArchiveEntryMediaWithFallback downloads images (img src, srcset, picture source, video poster, thumbnail)
// using primaryProxy and retrying with fallbackProxy if needed, rewriting URLs to /api/media/asset/...
func (s *Service) ArchiveEntryMediaWithFallback(ctx context.Context, entryID int64, primaryProxy, fallbackProxy string, allowPrivate bool) (int, error) {
	unlock, lockErr := s.acquireEntryLock(ctx, entryID)
	if lockErr != nil {
		return 0, lockErr
	}
	defer unlock()

	entry, err := s.store.GetEntry(ctx, entryID)
	if err != nil || entry == nil {
		return 0, fmt.Errorf("entry not found")
	}

	primaryProxy = strings.TrimSpace(primaryProxy)
	fallbackProxy = strings.TrimSpace(fallbackProxy)

	client, err := httputil.NewClient(httputil.ClientOptions{
		ProxyURL:       primaryProxy,
		Timeout:        20 * time.Second,
		AllowPrivateIP: allowPrivate,
	})
	if err != nil {
		return 0, err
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
	fetchLocal := func(rawURL string) (string, bool) {
		trimmed := strings.TrimSpace(rawURL)
		if strings.HasPrefix(trimmed, "/api/media/asset/") {
			return trimmed, true
		}
		if !isHTTPURL(trimmed) {
			return "", false
		}
		if cached, ok := urlCache[trimmed]; ok {
			return cached, cached != ""
		}
		localPath, ok := s.downloadAssetWithFallback(ctx, client, fallbackClient, trimmed, entry.URL, feedDir, allowPrivate, hasProxy)
		if ok {
			urlCache[trimmed] = localPath
			downloaded++
			return localPath, true
		}
		urlCache[trimmed] = ""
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
		return downloaded, err
	}
	defer func() { _ = tx.Rollback() }()

	changed := false
	if newContent != entry.ContentHTML {
		if res, err := tx.ExecContext(ctx, `
			UPDATE entries SET content_html = ?, is_media_archived = 1
			WHERE id = ? AND content_html = ?
		`, newContent, entryID, entry.ContentHTML); err != nil {
			return downloaded, err
		} else if n, _ := res.RowsAffected(); n > 0 {
			changed = true
		}
	}
	if newFulltext != entry.FulltextHTML {
		if res, err := tx.ExecContext(ctx, `
			UPDATE entries SET fulltext_html = ?, is_media_archived = 1
			WHERE id = ? AND fulltext_html = ?
		`, newFulltext, entryID, entry.FulltextHTML); err != nil {
			return downloaded, err
		} else if n, _ := res.RowsAffected(); n > 0 {
			changed = true
		}
	}
	if newThumb != entry.ThumbnailURL {
		if res, err := tx.ExecContext(ctx, `
			UPDATE entries SET thumbnail_url = ?, is_media_archived = 1
			WHERE id = ? AND thumbnail_url = ?
		`, newThumb, entryID, entry.ThumbnailURL); err != nil {
			return downloaded, err
		} else if n, _ := res.RowsAffected(); n > 0 {
			changed = true
		}
	}
	if downloaded > 0 {
		if res, err := tx.ExecContext(ctx, `UPDATE entries SET is_media_archived = 1 WHERE id = ? AND is_media_archived = 0`, entryID); err != nil {
			return downloaded, err
		} else if n, _ := res.RowsAffected(); n > 0 {
			changed = true
		}
	}
	if changed {
		if _, err := db.TouchEntriesSyncSeqTx(ctx, tx, []int64{entryID}); err != nil {
			return downloaded, err
		}
	}
	if err := tx.Commit(); err != nil {
		return downloaded, err
	}
	return downloaded, nil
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

	req, err := makeReq(referer)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	if referer != "" && (resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusBadRequest) {
		resp.Body.Close()
		retryReq, rErr := makeReq("")
		if rErr != nil {
			return nil, rErr
		}
		return client.Do(retryReq)
	}
	return resp, nil
}

func isHTTPURL(raw string) bool {
	lower := strings.ToLower(strings.TrimSpace(raw))
	return strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://")
}

func isLazyAttrKey(k string) bool {
	switch k {
	case "data-src", "data-original", "data-actualsrc", "data-lazy-src", "data-echo", "data-url":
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

func (s *Service) downloadAssetWithFallback(ctx context.Context, client, fallbackClient *http.Client, rawURL, referer, feedDir string, allowPrivate, hasProxy bool) (string, bool) {
	var parsed *url.URL
	var err error
	if hasProxy {
		parsed, err = httputil.ValidateURLForProxy(rawURL, allowPrivate)
	} else {
		parsed, err = httputil.ValidateURL(rawURL, allowPrivate)
	}
	if err != nil {
		return "", false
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
					now := time.Now()
					_ = os.Chtimes(diskPath, now, now)
					return entry.AssetPath, true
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
		referer = parsed.Scheme + "://" + parsed.Host + "/"
	}
	const ua = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
	const accept = "image/avif,image/webp,image/apng,image/*,*/*;q=0.8"

	resp, err := doImageRequestWithRetry(ctx, client, parsed, referer, ua, accept, condETag, condLastMod)
	if ((err != nil && !errors.Is(err, httputil.ErrBlockedHost)) || (resp != nil && resp.StatusCode >= 500)) && fallbackClient != nil {
		if resp != nil {
			resp.Body.Close()
		}
		resp, err = doImageRequestWithRetry(ctx, fallbackClient, parsed, referer, ua, accept, condETag, condLastMod)
	}
	if err != nil {
		return "", false
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotModified && cached != nil && cachedDiskPath != "" {
		now := time.Now().UTC()
		_ = os.Chtimes(cachedDiskPath, now, now)
		_ = s.store.UpsertAssetURLCache(ctx, db.AssetURLCacheEntry{
			SourceURL:    sourceURL,
			AssetPath:    cached.AssetPath,
			ETag:         strings.TrimSpace(resp.Header.Get("ETag")),
			LastModified: strings.TrimSpace(resp.Header.Get("Last-Modified")),
			VerifiedAt:   now,
		})
		return cached.AssetPath, true
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", false
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxImageBytes+1))
	if err != nil || len(data) == 0 || len(data) > maxImageBytes {
		return "", false
	}

	ext := detectSafeExtension(data, resp.Header.Get("Content-Type"))
	if ext == "" {
		return "", false
	}
	sum := sha256.Sum256(data)
	hexHash := hex.EncodeToString(sum[:])
	if feedDir == "" {
		feedDir = hexHash[:2]
	}
	filename := hexHash + "." + ext

	subDir := filepath.Join(s.store.AssetsDir, feedDir)
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		return "", false
	}
	target := filepath.Join(subDir, filename)
	if _, err := os.Stat(target); errors.Is(err, os.ErrNotExist) {
		tmp, tmpErr := os.CreateTemp(subDir, ".tmp-*")
		if tmpErr != nil {
			return "", false
		}
		tmpName := tmp.Name()
		if _, wErr := tmp.Write(data); wErr != nil {
			_ = tmp.Close()
			_ = os.Remove(tmpName)
			return "", false
		}
		if cErr := tmp.Close(); cErr != nil {
			_ = os.Remove(tmpName)
			return "", false
		}
		if chErr := os.Chmod(tmpName, 0o644); chErr != nil {
			_ = os.Remove(tmpName)
			return "", false
		}
		if rErr := os.Rename(tmpName, target); rErr != nil {
			_ = os.Remove(tmpName)
			return "", false
		}
	} else if err == nil {
		now := time.Now()
		_ = os.Chtimes(target, now, now)
	}
	assetURL := "/api/media/asset/" + feedDir + "/" + filename
	_ = s.store.UpsertAssetURLCache(ctx, db.AssetURLCacheEntry{
		SourceURL:    sourceURL,
		AssetPath:    assetURL,
		ETag:         strings.TrimSpace(resp.Header.Get("ETag")),
		LastModified: strings.TrimSpace(resp.Header.Get("Last-Modified")),
		VerifiedAt:   time.Now().UTC(),
	})
	return assetURL, true
}

func detectSafeExtension(data []byte, contentType string) string {
	mediaType, _, _ := mime.ParseMediaType(contentType)
	mediaType = strings.ToLower(strings.TrimSpace(mediaType))
	sniffed := strings.ToLower(http.DetectContentType(data))
	if ext, ok := allowedImageMIMEs[sniffed]; ok {
		return ext
	}
	if mediaType == "image/avif" {
		return "avif"
	}
	return ""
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
