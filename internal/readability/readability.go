package readability

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"
	"time"

	readabilitylib "codeberg.org/readeck/go-readability/v2"
	"github.com/andybalholm/cascadia"
	"github.com/feedweir/feedweir/internal/httputil"
	"github.com/microcosm-cc/bluemonday"
	"golang.org/x/net/html"
	"golang.org/x/net/html/charset"
)

const (
	maxPageBytes     = 10 * 1024 * 1024
	browserUserAgent = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
)

var (
	ErrNonHTMLResponse = errors.New("upstream response is not HTML")
	ErrEmptyContent    = errors.New("extracted empty article content")

	htmlTagRegexp        = regexp.MustCompile(`<[^>]+>`)
	safeCodeClassTokenRe = regexp.MustCompile(`(?i)^(?:(?:language|lang|hljs)-[A-Za-z0-9_+-]+|hljs)$`)
	ugcPolicy            = buildUGCPolicy()

	fallbackContentTokens = map[string]bool{
		"entry-content":      true,
		"post-content":       true,
		"article-content":    true,
		"markdown-body":      true,
		"post-body":          true,
		"article-body":       true,
		"rich_media_content": true,
		"content-body":       true,
		"single-content":     true,
	}
	fallbackSkipTags = map[string]bool{
		"script":   true,
		"style":    true,
		"nav":      true,
		"aside":    true,
		"footer":   true,
		"form":     true,
		"noscript": true,
		"template": true,
		"iframe":   true,
		"svg":      true,
	}
	noiseClassTokens = map[string]bool{
		"related-posts":  true,
		"share-buttons":  true,
		"post-copyright": true,
		"ad-banner":      true,
		"qrcode":         true,
		"recommend-box":  true,
		"comment-list":   true,
		"qr_code_pc":     true,
	}
	lazyImageAttrs = []string{
		"data-src",
		"data-original",
		"data-actualsrc",
		"data-lazy-src",
		"data-orig-src",
		"data-lazyload",
		"data-hi-res-src",
		"data-large-file",
		"data-medium-file",
		"data-full-src",
		"data-echo",
		"data-url",
	}
	siteExtractionRules = []struct {
		hostSuffix string
		tokens     []string
	}{
		{"mp.weixin.qq.com", []string{"js_content", "rich_media_content"}},
		{"sspai.com", []string{"article-body", "wangEditor-txt", "content"}},
		{"zhuanlan.zhihu.com", []string{"Post-RichText", "RichText"}},
		{"juejin.cn", []string{"markdown-body", "article-content"}},
		{"ruanyifeng.com", []string{"main-content", "asset-content"}},
		{"ifanr.com", []string{"c-article-content", "entry-content"}},
		{"tech.meituan.com", []string{"post-content"}},
	}
)

// UpstreamStatusError reports a non-2xx/3xx HTTP status returned by the upstream article server.
type UpstreamStatusError struct {
	StatusCode int
}

func (e *UpstreamStatusError) Error() string {
	return fmt.Sprintf("upstream returned status %d", e.StatusCode)
}

func buildUGCPolicy() *bluemonday.Policy {
	p := bluemonday.UGCPolicy()
	p.AllowImages()
	p.AllowAttrs("src", "srcset", "sizes", "alt", "title", "width", "height", "loading").OnElements("img")
	// Allow class on code/pre/span so mixed-token upstream classes reach sanitizeMediaAttrsHTML's token filter.
	// Never allow class on div or other container elements to prevent Tailwind UI redressing.
	p.AllowAttrs("class").OnElements("code", "pre", "span")
	p.AllowElements("figure", "figcaption", "picture", "source", "video", "audio", "hr", "kbd", "mark", "del", "ins", "sup", "sub", "details", "summary")
	p.AllowAttrs("src", "srcset", "sizes", "media", "type", "controls", "poster").OnElements("video", "audio", "source")
	p.AllowURLSchemes("http", "https", "mailto")
	p.RequireNoFollowOnLinks(true)
	p.AddTargetBlankToFullyQualifiedLinks(true)
	return p
}

// Result contains the extracted and sanitized article content.
type Result struct {
	Title       string
	ContentHTML string
	PlainText   string
	ImageURL    string
}

// SanitizeHTML cleans untrusted HTML content against XSS while keeping rich reading tags.
func SanitizeHTML(raw string) string {
	clean := ugcPolicy.Sanitize(raw)
	lower := strings.ToLower(clean)
	if !strings.Contains(lower, "srcset") && !strings.Contains(lower, "poster") && !strings.Contains(lower, "class=") {
		return clean
	}
	return sanitizeMediaAttrsHTML(clean)
}

func sanitizeMediaAttrsHTML(fragmentHTML string) string {
	doc, err := html.Parse(strings.NewReader(fragmentHTML))
	if err != nil {
		return fragmentHTML
	}
	changed := false
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			tag := strings.ToLower(n.Data)
			if tag == "img" || tag == "source" || tag == "video" || tag == "code" || tag == "pre" || tag == "span" {
				out := make([]html.Attribute, 0, len(n.Attr))
				for _, a := range n.Attr {
					k := strings.ToLower(a.Key)
					if (tag == "code" || tag == "pre" || tag == "span") && k == "class" {
						kept := make([]string, 0, 2)
						for _, tok := range strings.Fields(a.Val) {
							if safeCodeClassTokenRe.MatchString(tok) {
								kept = append(kept, tok)
							}
						}
						if len(kept) > 0 {
							joined := strings.Join(kept, " ")
							if joined != a.Val {
								changed = true
							}
							a.Val = joined
							out = append(out, a)
						} else {
							changed = true
						}
						continue
					}
					if (tag == "img" || tag == "source") && k == "srcset" {
						sanitized := sanitizeSrcsetAttr(a.Val)
						if sanitized != a.Val {
							changed = true
						}
						if sanitized != "" {
							a.Val = sanitized
							out = append(out, a)
						}
						continue
					}
					if tag == "video" && k == "poster" {
						if isSafeMediaURL(a.Val) {
							out = append(out, a)
						} else {
							changed = true
						}
						continue
					}
					out = append(out, a)
				}
				n.Attr = out
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	if !changed {
		return fragmentHTML
	}
	if body := findHTMLBody(doc); body != nil {
		var buf strings.Builder
		for ch := body.FirstChild; ch != nil; ch = ch.NextSibling {
			_ = html.Render(&buf, ch)
		}
		return buf.String()
	}
	return fragmentHTML
}

// ExtractPlainText strips HTML tags and skips raw-text containers like script/style/textarea.
func ExtractPlainText(rawHTML string) string {
	doc, err := html.Parse(strings.NewReader(rawHTML))
	if err != nil {
		return strings.TrimSpace(htmlTagRegexp.ReplaceAllString(rawHTML, " "))
	}
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			switch strings.ToLower(n.Data) {
			case "script", "style", "textarea", "title", "xmp", "noscript", "iframe", "svg":
				return
			}
		}
		if n.Type == html.TextNode {
			text := strings.TrimSpace(n.Data)
			if text != "" {
				if b.Len() > 0 {
					b.WriteByte(' ')
				}
				b.WriteString(text)
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	return b.String()
}

// ExtractOptions customizes HTML article extraction.
type ExtractOptions struct {
	ScraperSelector string
}

// FetchOptions customizes outbound article fetching and extraction.
type FetchOptions struct {
	ProxyURL           string
	AllowPrivate       bool
	UserAgent          string
	Cookie             string
	AllowedCookieHosts []string
	ScraperSelector    string
}

// ValidateSelector checks that a CSS selector string is syntactically valid or empty.
func ValidateSelector(raw string) error {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	if len(trimmed) > 512 {
		return errors.New("CSS 选择器长度不能超过 512 字节")
	}
	if _, err := cascadia.Compile(trimmed); err != nil {
		return fmt.Errorf("无效的 CSS 选择器: %w", err)
	}
	return nil
}

// ValidateHeaderValue prevents CRLF header injection and enforces maxBytes length.
func ValidateHeaderValue(raw string, maxBytes int) error {
	if len(raw) > maxBytes {
		return fmt.Errorf("请求头内容过长（上限 %d 字节）", maxBytes)
	}
	if strings.ContainsAny(raw, "\r\n\x00") {
		return errors.New("请求头不能包含换行符或空字符")
	}
	return nil
}

// HostMatchesAllowed reports whether host matches one of the explicitly allowed cookie hostnames.
func HostMatchesAllowed(host string, allowed []string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "" {
		return false
	}
	for _, item := range allowed {
		if strings.EqualFold(h, strings.TrimSpace(item)) {
			return true
		}
	}
	return false
}

// FetchAndExtract fetches a web page and extracts its readable main content.
func FetchAndExtract(ctx context.Context, rawURL string, proxyURL string, allowPrivate bool) (*Result, error) {
	return FetchAndExtractWithOptions(ctx, rawURL, FetchOptions{
		ProxyURL:     proxyURL,
		AllowPrivate: allowPrivate,
	})
}

// FetchAndExtractWithOptions fetches a web page with custom headers/same-host cookies and extracts main content.
func FetchAndExtractWithOptions(ctx context.Context, rawURL string, opts FetchOptions) (*Result, error) {
	var parsedURL *url.URL
	var err error
	if strings.TrimSpace(opts.ProxyURL) != "" {
		parsedURL, err = httputil.ValidateURLForProxy(rawURL, opts.AllowPrivate)
	} else {
		parsedURL, err = httputil.ValidateURL(rawURL, opts.AllowPrivate)
	}
	if err != nil {
		return nil, err
	}
	client, err := httputil.NewClient(httputil.ClientOptions{
		ProxyURL:       opts.ProxyURL,
		Timeout:        25 * time.Second,
		AllowPrivateIP: opts.AllowPrivate,
	})
	if err != nil {
		return nil, err
	}

	allowedCookieHosts := opts.AllowedCookieHosts
	if len(allowedCookieHosts) == 0 {
		allowedCookieHosts = []string{parsedURL.Hostname()}
	}
	baseRedirect := client.CheckRedirect
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if baseRedirect != nil {
			if err := baseRedirect(req, via); err != nil {
				return err
			}
		}
		if !HostMatchesAllowed(req.URL.Hostname(), allowedCookieHosts) {
			req.Header.Del("Cookie")
		}
		return nil
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, parsedURL.String(), nil)
	if err != nil {
		return nil, err
	}
	ua := strings.TrimSpace(opts.UserAgent)
	if ua == "" {
		ua = browserUserAgent
	}
	req.Header.Set("User-Agent", ua)
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9,en;q=0.8")
	req.Header.Set("Referer", parsedURL.Scheme+"://"+parsedURL.Host+"/")
	if cookie := strings.TrimSpace(opts.Cookie); cookie != "" && HostMatchesAllowed(parsedURL.Hostname(), allowedCookieHosts) {
		req.Header.Set("Cookie", cookie)
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 400 {
		return nil, &UpstreamStatusError{StatusCode: resp.StatusCode}
	}

	if ct := strings.TrimSpace(resp.Header.Get("Content-Type")); ct != "" {
		mediaType, _, parseErr := mime.ParseMediaType(ct)
		if parseErr != nil {
			mediaType = strings.ToLower(strings.TrimSpace(strings.Split(ct, ";")[0]))
		}
		switch strings.ToLower(mediaType) {
		case "", "text/html", "application/xhtml+xml", "application/xml", "text/xml":
		default:
			return nil, ErrNonHTMLResponse
		}
	}

	limited := io.LimitReader(resp.Body, maxPageBytes)
	utf8Reader, err := charset.NewReader(limited, resp.Header.Get("Content-Type"))
	if err != nil {
		utf8Reader = limited
	}
	bodyBytes, err := io.ReadAll(utf8Reader)
	if err != nil {
		return nil, err
	}
	if len(bytes.TrimSpace(bodyBytes)) == 0 {
		return nil, ErrEmptyContent
	}

	finalURL := parsedURL
	if resp.Request != nil && resp.Request.URL != nil {
		finalURL = resp.Request.URL
	}
	return ExtractFromBytesWithOptions(bodyBytes, finalURL, ExtractOptions{
		ScraperSelector: opts.ScraperSelector,
	})
}

// ContentRenderer abstracts an external HTML rendering backend (structurally matches integrations.ContentRenderer).
type ContentRenderer interface {
	Name() string
	RenderHTML(ctx context.Context, targetURL string, allowPrivate bool) ([]byte, error)
}

// HTTPRenderer implements ContentRenderer for Firecrawl-compatible or raw HTML endpoints.
type HTTPRenderer struct {
	URL   string
	Token string
}

var _ ContentRenderer = (*HTTPRenderer)(nil)

// NewHTTPRenderer constructs an HTTPRenderer targeting rendererURL with an optional bearer token.
func NewHTTPRenderer(rendererURL, rendererToken string) *HTTPRenderer {
	return &HTTPRenderer{
		URL:   strings.TrimSpace(rendererURL),
		Token: strings.TrimSpace(rendererToken),
	}
}

// Name returns the stable identifier for this renderer backend.
func (r *HTTPRenderer) Name() string {
	return "http-renderer"
}

// RenderHTML fetches rendered HTML for targetURL through the configured HTTP rendering service.
func (r *HTTPRenderer) RenderHTML(ctx context.Context, targetURL string, allowPrivate bool) ([]byte, error) {
	if r == nil || r.URL == "" {
		return nil, errors.New("renderer url is empty")
	}
	parsedRenderer, err := url.Parse(r.URL)
	if err != nil || (strings.ToLower(parsedRenderer.Scheme) != "http" && strings.ToLower(parsedRenderer.Scheme) != "https") || parsedRenderer.Host == "" {
		return nil, errors.New("invalid renderer url")
	}
	parsedTarget, err := httputil.ValidateURL(targetURL, allowPrivate)
	if err != nil {
		return nil, err
	}

	// Admin-configured sidecar URLs often live on localhost or Docker LAN DNS.
	client, err := httputil.NewClient(httputil.ClientOptions{
		Timeout:        35 * time.Second,
		AllowPrivateIP: true,
	})
	if err != nil {
		return nil, err
	}

	payload, _ := json.Marshal(map[string]any{
		"url":     parsedTarget.String(),
		"formats": []string{"html"},
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, parsedRenderer.String(), bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if r.Token != "" {
		req.Header.Set("Authorization", "Bearer "+r.Token)
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 400 {
		return nil, &UpstreamStatusError{StatusCode: resp.StatusCode}
	}
	bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, maxPageBytes))
	if err != nil {
		return nil, err
	}
	if len(bytes.TrimSpace(bodyBytes)) == 0 {
		return nil, ErrEmptyContent
	}

	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	trimmed := bytes.TrimSpace(bodyBytes)
	htmlBytes := bodyBytes
	if strings.Contains(ct, "application/json") || (len(trimmed) > 0 && trimmed[0] == '{') {
		var fc struct {
			HTML string `json:"html"`
			Data struct {
				HTML    string `json:"html"`
				RawHTML string `json:"rawHtml"`
			} `json:"data"`
		}
		if jErr := json.Unmarshal(trimmed, &fc); jErr == nil {
			picked := strings.TrimSpace(fc.Data.HTML)
			if picked == "" {
				picked = strings.TrimSpace(fc.Data.RawHTML)
			}
			if picked == "" {
				picked = strings.TrimSpace(fc.HTML)
			}
			if picked != "" {
				htmlBytes = []byte(picked)
			}
		}
	}
	return htmlBytes, nil
}

// FetchViaContentRenderer fetches rendered HTML through any pluggable ContentRenderer and extracts article content.
func FetchViaContentRenderer(ctx context.Context, renderer ContentRenderer, targetURL string, opts FetchOptions) (*Result, error) {
	if renderer == nil {
		return nil, errors.New("content renderer is nil")
	}
	parsedTarget, err := httputil.ValidateURL(targetURL, opts.AllowPrivate)
	if err != nil {
		return nil, err
	}
	htmlBytes, err := renderer.RenderHTML(ctx, parsedTarget.String(), opts.AllowPrivate)
	if err != nil {
		return nil, err
	}
	if len(bytes.TrimSpace(htmlBytes)) == 0 {
		return nil, ErrEmptyContent
	}
	return ExtractFromBytesWithOptions(htmlBytes, parsedTarget, ExtractOptions{
		ScraperSelector: opts.ScraperSelector,
	})
}

// FetchViaRenderer fetches a page via an optional admin-configured external renderer (Firecrawl-compatible or raw HTML).
func FetchViaRenderer(ctx context.Context, rendererURL, rendererToken, targetURL string, opts FetchOptions) (*Result, error) {
	return FetchViaContentRenderer(ctx, NewHTTPRenderer(rendererURL, rendererToken), targetURL, opts)
}

// NormalizeImages promotes lazy-loading image attributes (data-src, data-original, etc.)
// to standard src/srcset attributes and resolves relative URLs against pageURL.
func NormalizeImages(rawHTML string, pageURL *url.URL) string {
	if strings.TrimSpace(rawHTML) == "" {
		return rawHTML
	}
	doc, err := html.Parse(strings.NewReader(rawHTML))
	if err != nil {
		return rawHTML
	}
	changed := false
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			tag := strings.ToLower(n.Data)
			if tag == "img" {
				if normalizeImgNode(n, pageURL) {
					changed = true
				}
			} else if tag == "source" {
				if normalizeSourceNode(n, pageURL) {
					changed = true
				}
			} else if tag == "video" {
				if normalizeVideoPosterNode(n, pageURL) {
					changed = true
				}
			} else if tag == "noscript" {
				if unwrapNoscriptImages(n, pageURL) {
					changed = true
				}
			}
		}
		for c := n.FirstChild; c != nil; {
			next := c.NextSibling
			walk(c)
			c = next
		}
	}
	walk(doc)
	if !changed {
		return rawHTML
	}
	if isFullHTMLDocument(rawHTML) {
		var buf strings.Builder
		if err := html.Render(&buf, doc); err == nil {
			return buf.String()
		}
		return rawHTML
	}
	for c := doc.FirstChild; c != nil; c = c.NextSibling {
		if body := findHTMLBody(c); body != nil {
			var buf strings.Builder
			for ch := body.FirstChild; ch != nil; ch = ch.NextSibling {
				_ = html.Render(&buf, ch)
			}
			return buf.String()
		}
	}
	return rawHTML
}

func isFullHTMLDocument(rawHTML string) bool {
	sample := rawHTML
	if len(sample) > 2048 {
		sample = sample[:2048]
	}
	lower := strings.ToLower(sample)
	return strings.Contains(lower, "<html") || strings.Contains(lower, "<head") || strings.Contains(lower, "<body")
}

func findHTMLBody(n *html.Node) *html.Node {
	if n == nil {
		return nil
	}
	if n.Type == html.ElementNode && strings.EqualFold(n.Data, "body") {
		return n
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if b := findHTMLBody(c); b != nil {
			return b
		}
	}
	return nil
}

func isLazyPlaceholderURL(raw string) bool {
	s := strings.TrimSpace(strings.ToLower(raw))
	if s == "" || s == "about:blank" || strings.HasPrefix(s, "data:") {
		return true
	}
	parsedPath := s
	if u, err := url.Parse(s); err == nil && u.Path != "" {
		parsedPath = strings.ToLower(u.Path)
	}
	if strings.Contains(parsedPath, "/lazy/") {
		return true
	}
	base := path.Base(parsedPath)
	for _, exactOrPrefix := range []string{
		"blank.", "spacer.", "placeholder", "loading.", "load.gif",
		"grey.gif", "gray.gif", "1x1.", "default.png", "default.jpg",
		"default.gif", "default.webp", "transparent.", "empty.", "pixel.", "spinner",
	} {
		if base == exactOrPrefix || strings.HasPrefix(base, exactOrPrefix) {
			return true
		}
	}
	return false
}

func getAttrVal(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if strings.EqualFold(a.Key, key) {
			return strings.TrimSpace(a.Val)
		}
	}
	return ""
}

func setAttrVal(n *html.Node, key, val string) {
	for i := range n.Attr {
		if strings.EqualFold(n.Attr[i].Key, key) {
			n.Attr[i].Val = val
			return
		}
	}
	n.Attr = append(n.Attr, html.Attribute{Key: key, Val: val})
}

func findPrevNonWhitespaceSibling(n *html.Node) *html.Node {
	for p := n.PrevSibling; p != nil; p = p.PrevSibling {
		if p.Type == html.TextNode && strings.TrimSpace(p.Data) == "" {
			continue
		}
		return p
	}
	return nil
}

// unwrapNoscriptImages rescues real <img> fallbacks nested inside <noscript> (common on WordPress lazy-loaders)
// before Bluemonday strips <noscript> containers.
func unwrapNoscriptImages(noscript *html.Node, pageURL *url.URL) bool {
	if noscript == nil || noscript.Parent == nil {
		return false
	}
	var imgs []*html.Node
	var collect func(*html.Node)
	collect = func(cur *html.Node) {
		for c := cur.FirstChild; c != nil; c = c.NextSibling {
			// golang.org/x/net/html defaults to scripting=true and parses <noscript> contents as raw text.
			if c.Type == html.TextNode && strings.Contains(strings.ToLower(c.Data), "<img") {
				if fragDoc, err := html.Parse(strings.NewReader(c.Data)); err == nil {
					collect(fragDoc)
				}
				continue
			}
			if c.Type == html.ElementNode && strings.EqualFold(c.Data, "img") {
				normalizeImgNode(c, pageURL)
				src := getAttrVal(c, "src")
				srcset := getAttrVal(c, "srcset")
				if (src != "" && !isLazyPlaceholderURL(src)) || srcset != "" {
					imgs = append(imgs, c)
				}
				continue
			}
			collect(c)
		}
	}
	collect(noscript)
	if len(imgs) == 0 {
		return false
	}

	changed := false
	prev := findPrevNonWhitespaceSibling(noscript)
	if prev != nil && prev.Type == html.ElementNode && strings.EqualFold(prev.Data, "img") {
		prevSrc := getAttrVal(prev, "src")
		first := imgs[0]
		firstSrc := getAttrVal(first, "src")
		if (isLazyPlaceholderURL(prevSrc) || (pageURL != nil && prevSrc == pageURL.String())) && (firstSrc != "" || getAttrVal(first, "srcset") != "") {
			if firstSrc != "" {
				setAttrVal(prev, "src", firstSrc)
			}
			if firstSrcset := getAttrVal(first, "srcset"); firstSrcset != "" && getAttrVal(prev, "srcset") == "" {
				setAttrVal(prev, "srcset", firstSrcset)
			}
			imgs = imgs[1:]
			changed = true
		} else if prevSrc != "" && prevSrc == firstSrc {
			imgs = imgs[1:]
		}
	}

	for _, img := range imgs {
		if img.Parent != nil {
			img.Parent.RemoveChild(img)
		}
		noscript.Parent.InsertBefore(img, noscript)
		changed = true
	}
	return changed
}

func resolveMaybeRelativeURL(raw string, pageURL *url.URL) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || pageURL == nil {
		return trimmed
	}
	if ref, err := url.Parse(trimmed); err == nil {
		return pageURL.ResolveReference(ref).String()
	}
	return trimmed
}

func isASCIIWhitespace(ch byte) bool {
	return ch == ' ' || ch == '\t' || ch == '\n' || ch == '\r' || ch == '\f'
}

// SplitSrcsetCandidates splits an HTML srcset attribute into individual candidates while preserving commas inside CDN query/path parameters.
func SplitSrcsetCandidates(raw string) []string {
	var parts []string
	start := 0
	seenSpaceInCand := false
	for i := 0; i < len(raw); i++ {
		ch := raw[i]
		if isASCIIWhitespace(ch) {
			if strings.TrimSpace(raw[start:i]) != "" {
				seenSpaceInCand = true
			}
			continue
		}
		if ch != ',' {
			continue
		}
		rest := strings.TrimLeft(raw[i+1:], " \t\r\n\f")
		nextHasSpace := i+1 < len(raw) && isASCIIWhitespace(raw[i+1])
		lowerRest := strings.ToLower(rest)
		looksLikeNewURL := strings.HasPrefix(lowerRest, "http://") ||
			strings.HasPrefix(lowerRest, "https://") ||
			strings.HasPrefix(lowerRest, "//") ||
			strings.HasPrefix(lowerRest, "data:") ||
			strings.HasPrefix(lowerRest, "javascript:")
		if seenSpaceInCand || nextHasSpace || looksLikeNewURL {
			if seg := strings.TrimSpace(raw[start:i]); seg != "" {
				parts = append(parts, seg)
			}
			start = i + 1
			seenSpaceInCand = false
		}
	}
	if seg := strings.TrimSpace(raw[start:]); seg != "" {
		parts = append(parts, seg)
	}
	return parts
}

func isSafeMediaURL(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return false
	}
	if strings.HasPrefix(trimmed, "/api/media/asset/") || strings.HasPrefix(trimmed, "/api/media/proxy?") {
		return true
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	return (scheme == "http" || scheme == "https") && u.Host != ""
}

func sanitizeSrcsetAttr(raw string) string {
	parts := SplitSrcsetCandidates(raw)
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		fields := strings.Fields(part)
		if len(fields) == 0 {
			continue
		}
		if !isSafeMediaURL(fields[0]) {
			continue
		}
		out = append(out, strings.Join(fields, " "))
	}
	return strings.Join(out, ", ")
}

func resolveSrcsetAttr(raw string, pageURL *url.URL) string {
	parts := SplitSrcsetCandidates(raw)
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		fields := strings.Fields(part)
		if len(fields) == 0 {
			continue
		}
		resolved := resolveMaybeRelativeURL(fields[0], pageURL)
		if !isSafeMediaURL(resolved) {
			continue
		}
		fields[0] = resolved
		out = append(out, strings.Join(fields, " "))
	}
	return strings.Join(out, ", ")
}

func normalizeImgNode(n *html.Node, pageURL *url.URL) bool {
	changed := false
	srcIdx := -1
	srcVal := ""
	lazyVal := ""
	srcsetIdx := -1
	srcsetVal := ""
	lazySrcset := ""

	for i, a := range n.Attr {
		k := strings.ToLower(a.Key)
		switch k {
		case "src":
			srcIdx = i
			srcVal = strings.TrimSpace(a.Val)
		case "srcset":
			srcsetIdx = i
			srcsetVal = strings.TrimSpace(a.Val)
		case "data-srcset":
			if lazySrcset == "" {
				lazySrcset = strings.TrimSpace(a.Val)
			}
		}
	}
	for _, key := range lazyImageAttrs {
		for _, a := range n.Attr {
			if strings.EqualFold(a.Key, key) {
				v := strings.TrimSpace(a.Val)
				if v != "" && !isLazyPlaceholderURL(v) {
					lazyVal = v
					break
				}
			}
		}
		if lazyVal != "" {
			break
		}
	}

	srcIsSelfPage := pageURL != nil && srcVal != "" && srcVal == pageURL.String()
	if lazyVal != "" && (isLazyPlaceholderURL(srcVal) || srcIsSelfPage) {
		resolved := resolveMaybeRelativeURL(lazyVal, pageURL)
		if srcIdx >= 0 {
			n.Attr[srcIdx].Val = resolved
		} else {
			n.Attr = append(n.Attr, html.Attribute{Key: "src", Val: resolved})
		}
		changed = true
	} else if srcIdx >= 0 && srcVal != "" {
		resolved := resolveMaybeRelativeURL(srcVal, pageURL)
		if resolved != n.Attr[srcIdx].Val {
			n.Attr[srcIdx].Val = resolved
			changed = true
		}
	}

	if lazySrcset != "" && srcsetVal == "" {
		resolved := resolveSrcsetAttr(lazySrcset, pageURL)
		n.Attr = append(n.Attr, html.Attribute{Key: "srcset", Val: resolved})
		changed = true
	} else if srcsetIdx >= 0 && srcsetVal != "" {
		resolved := resolveSrcsetAttr(srcsetVal, pageURL)
		if resolved != n.Attr[srcsetIdx].Val {
			n.Attr[srcsetIdx].Val = resolved
			changed = true
		}
	}
	return changed
}

func normalizeSourceNode(n *html.Node, pageURL *url.URL) bool {
	changed := false
	srcsetIdx := -1
	srcsetVal := ""
	lazySrcset := ""
	for i, a := range n.Attr {
		k := strings.ToLower(a.Key)
		if k == "src" && strings.TrimSpace(a.Val) != "" {
			resolved := resolveMaybeRelativeURL(a.Val, pageURL)
			if resolved != a.Val {
				n.Attr[i].Val = resolved
				changed = true
			}
		} else if k == "srcset" {
			srcsetIdx = i
			srcsetVal = strings.TrimSpace(a.Val)
		} else if k == "data-srcset" && lazySrcset == "" {
			lazySrcset = strings.TrimSpace(a.Val)
		}
	}
	if lazySrcset != "" && srcsetVal == "" {
		n.Attr = append(n.Attr, html.Attribute{Key: "srcset", Val: resolveSrcsetAttr(lazySrcset, pageURL)})
		changed = true
	} else if srcsetIdx >= 0 && srcsetVal != "" {
		resolved := resolveSrcsetAttr(srcsetVal, pageURL)
		if resolved != n.Attr[srcsetIdx].Val {
			n.Attr[srcsetIdx].Val = resolved
			changed = true
		}
	}
	return changed
}

func normalizeVideoPosterNode(n *html.Node, pageURL *url.URL) bool {
	if pageURL == nil {
		return false
	}
	changed := false
	for i, a := range n.Attr {
		if strings.EqualFold(a.Key, "poster") && strings.TrimSpace(a.Val) != "" {
			resolved := resolveMaybeRelativeURL(a.Val, pageURL)
			if resolved != a.Val {
				n.Attr[i].Val = resolved
				changed = true
			}
		}
	}
	return changed
}

// ExtractFromBytes parses readable content from HTML bytes with the given base URL.
func ExtractFromBytes(bodyBytes []byte, pageURL *url.URL) (*Result, error) {
	return ExtractFromBytesWithOptions(bodyBytes, pageURL, ExtractOptions{})
}

// ExtractFromBytesWithOptions parses readable content from HTML bytes honoring per-feed CSS selector priority.
func ExtractFromBytesWithOptions(bodyBytes []byte, pageURL *url.URL, opts ExtractOptions) (*Result, error) {
	if len(bytes.TrimSpace(bodyBytes)) == 0 {
		return nil, ErrEmptyContent
	}

	normalizedHTML := NormalizeImages(string(bodyBytes), pageURL)
	normBytes := []byte(normalizedHTML)

	var title, cleanHTML, imgURL string
	if strings.TrimSpace(opts.ScraperSelector) != "" {
		if selHTML, selTitle := extractByCSSSelector(normBytes, pageURL, opts.ScraperSelector); hasMeaningfulContent(selHTML) {
			cleanHTML = selHTML
			title = selTitle
		}
	}
	if !hasMeaningfulContent(cleanHTML) {
		if siteHTML, siteTitle := extractSiteSpecificHTML(normBytes, pageURL); hasMeaningfulContent(siteHTML) {
			cleanHTML = siteHTML
			title = siteTitle
		}
	}

	if !hasMeaningfulContent(cleanHTML) {
		article, err := readabilitylib.FromReader(bytes.NewReader(normBytes), pageURL)
		if err == nil {
			if title == "" {
				title = strings.TrimSpace(article.Title())
			}
			imgURL = strings.TrimSpace(article.ImageURL())
			var htmlBuf bytes.Buffer
			if renderErr := article.RenderHTML(&htmlBuf); renderErr == nil {
				cleanHTML = SanitizeHTML(htmlBuf.String())
			}
		}
	}

	if !hasMeaningfulContent(cleanHTML) {
		fbHTML, fbTitle := extractFallbackContentHTML(normBytes, pageURL)
		if hasMeaningfulContent(fbHTML) {
			cleanHTML = fbHTML
		}
		if title == "" && fbTitle != "" {
			title = fbTitle
		}
	}

	if !hasMeaningfulContent(cleanHTML) {
		return nil, ErrEmptyContent
	}

	return &Result{
		Title:       title,
		ContentHTML: cleanHTML,
		PlainText:   ExtractPlainText(cleanHTML),
		ImageURL:    imgURL,
	}, nil
}

func extractByCSSSelector(bodyBytes []byte, pageURL *url.URL, selectorRaw string) (string, string) {
	sel, err := cascadia.Compile(strings.TrimSpace(selectorRaw))
	if err != nil {
		return "", ""
	}
	doc, err := html.Parse(bytes.NewReader(bodyBytes))
	if err != nil {
		return "", ""
	}
	var pageTitle string
	var findTitle func(*html.Node)
	findTitle = func(n *html.Node) {
		if pageTitle != "" {
			return
		}
		if n.Type == html.ElementNode && strings.EqualFold(n.Data, "title") && n.FirstChild != nil && n.FirstChild.Type == html.TextNode {
			pageTitle = strings.TrimSpace(n.FirstChild.Data)
			return
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			findTitle(c)
		}
	}
	findTitle(doc)

	matches := cascadia.QueryAll(doc, sel)
	if len(matches) == 0 {
		return "", pageTitle
	}
	matchedSet := make(map[*html.Node]bool, len(matches))
	for _, m := range matches {
		matchedSet[m] = true
	}
	var buf bytes.Buffer
	for _, m := range matches {
		// Skip descendants whose ancestor is already matched to avoid duplicate content.
		hasMatchedAncestor := false
		for p := m.Parent; p != nil; p = p.Parent {
			if matchedSet[p] {
				hasMatchedAncestor = true
				break
			}
		}
		if hasMatchedAncestor {
			continue
		}
		cloned := cloneFilteredNode(m, pageURL)
		if cloned == nil {
			continue
		}
		_ = html.Render(&buf, cloned)
	}
	clean := SanitizeHTML(buf.String())
	if hasMeaningfulContent(clean) {
		return clean, pageTitle
	}
	return "", pageTitle
}

func extractSiteSpecificHTML(bodyBytes []byte, pageURL *url.URL) (string, string) {
	if pageURL == nil {
		return "", ""
	}
	host := strings.ToLower(pageURL.Hostname())
	var ruleTokens []string
	for _, rule := range siteExtractionRules {
		if host == rule.hostSuffix || strings.HasSuffix(host, "."+rule.hostSuffix) {
			ruleTokens = rule.tokens
			break
		}
	}
	if len(ruleTokens) == 0 {
		return "", ""
	}
	doc, err := html.Parse(bytes.NewReader(bodyBytes))
	if err != nil {
		return "", ""
	}
	var pageTitle string
	var allNodes []*html.Node
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			tag := strings.ToLower(n.Data)
			if tag == "title" && pageTitle == "" && n.FirstChild != nil && n.FirstChild.Type == html.TextNode {
				pageTitle = strings.TrimSpace(n.FirstChild.Data)
			}
			allNodes = append(allNodes, n)
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	for _, token := range ruleTokens {
		single := []string{token}
		for _, cand := range allNodes {
			if !hasAnyAttrToken(cand, single) {
				continue
			}
			cloned := cloneFilteredNode(cand, pageURL)
			if cloned == nil {
				continue
			}
			var buf bytes.Buffer
			if err := html.Render(&buf, cloned); err != nil {
				continue
			}
			clean := SanitizeHTML(buf.String())
			if hasMeaningfulContent(clean) {
				return clean, pageTitle
			}
		}
	}
	return "", pageTitle
}

func hasAnyAttrToken(n *html.Node, targets []string) bool {
	for _, attr := range n.Attr {
		k := strings.ToLower(attr.Key)
		if k != "class" && k != "id" {
			continue
		}
		for _, tok := range strings.Fields(attr.Val) {
			for _, want := range targets {
				if tok == want || strings.EqualFold(tok, want) {
					return true
				}
			}
		}
	}
	return false
}

func hasMeaningfulContent(cleanHTML string) bool {
	if strings.TrimSpace(cleanHTML) == "" {
		return false
	}
	if ExtractPlainText(cleanHTML) != "" {
		return true
	}
	return strings.Contains(strings.ToLower(cleanHTML), "<img")
}

func extractFallbackContentHTML(bodyBytes []byte, pageURL *url.URL) (string, string) {
	doc, err := html.Parse(bytes.NewReader(bodyBytes))
	if err != nil {
		return "", ""
	}

	var pageTitle string
	var articleNodes []*html.Node
	var mainNodes []*html.Node
	var tokenNodes []*html.Node

	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			tag := strings.ToLower(n.Data)
			if tag == "title" && pageTitle == "" && n.FirstChild != nil && n.FirstChild.Type == html.TextNode {
				pageTitle = strings.TrimSpace(n.FirstChild.Data)
			}
			switch tag {
			case "article":
				articleNodes = append(articleNodes, n)
			case "main":
				mainNodes = append(mainNodes, n)
			case "div", "section":
				if hasFallbackToken(n) {
					tokenNodes = append(tokenNodes, n)
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)

	tiers := [][]*html.Node{articleNodes, mainNodes, tokenNodes}
	for _, tier := range tiers {
		for _, candidate := range tier {
			cloned := cloneFilteredNode(candidate, pageURL)
			if cloned == nil {
				continue
			}
			var buf bytes.Buffer
			if err := html.Render(&buf, cloned); err != nil {
				continue
			}
			clean := SanitizeHTML(buf.String())
			if hasMeaningfulContent(clean) {
				return clean, pageTitle
			}
		}
	}
	return "", pageTitle
}

func hasFallbackToken(n *html.Node) bool {
	for _, attr := range n.Attr {
		k := strings.ToLower(attr.Key)
		if k != "class" && k != "id" {
			continue
		}
		for _, tok := range strings.Fields(strings.ToLower(attr.Val)) {
			if fallbackContentTokens[tok] {
				return true
			}
		}
	}
	return false
}

func isNoiseNode(n *html.Node) bool {
	for _, attr := range n.Attr {
		k := strings.ToLower(attr.Key)
		if k != "class" && k != "id" {
			continue
		}
		for _, tok := range strings.Fields(strings.ToLower(attr.Val)) {
			if noiseClassTokens[tok] {
				return true
			}
		}
	}
	return false
}

func cloneFilteredNode(n *html.Node, pageURL *url.URL) *html.Node {
	if n == nil {
		return nil
	}
	if n.Type == html.ElementNode && (fallbackSkipTags[strings.ToLower(n.Data)] || isNoiseNode(n)) {
		return nil
	}
	cp := &html.Node{
		Type:     n.Type,
		DataAtom: n.DataAtom,
		Data:     n.Data,
		Attr:     append([]html.Attribute(nil), n.Attr...),
	}
	if cp.Type == html.ElementNode && pageURL != nil {
		for i := range cp.Attr {
			k := strings.ToLower(cp.Attr[i].Key)
			if k == "src" || k == "href" || k == "poster" {
				raw := strings.TrimSpace(cp.Attr[i].Val)
				// Preserve fragment-only anchor hrefs (e.g. #fn1) instead of expanding them into full URLs.
				if raw != "" && !(k == "href" && strings.HasPrefix(raw, "#")) {
					if ref, err := url.Parse(raw); err == nil {
						cp.Attr[i].Val = pageURL.ResolveReference(ref).String()
					}
				}
			}
		}
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if childCopy := cloneFilteredNode(c, pageURL); childCopy != nil {
			cp.AppendChild(childCopy)
		}
	}
	return cp
}
