package readability

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"golang.org/x/net/html"
)

func TestSanitizeAndExtractPlainTextBlocksRawTextXSS(t *testing.T) {
	malicious := `<textarea><img src=x onerror=alert(1)></textarea><script>alert(2)</script><p>安全正文</p>`
	sanitized := SanitizeHTML(malicious)
	if strings.Contains(sanitized, "<img") || strings.Contains(sanitized, "<script") || !strings.Contains(sanitized, "<p>安全正文</p>") {
		t.Fatalf("unexpected sanitized html: %q", sanitized)
	}
	plain := ExtractPlainText(malicious)
	if plain != "安全正文" {
		t.Fatalf("expected rawtext tags skipped in ExtractPlainText, got %q", plain)
	}
}

func TestExtractFallbackHandlesShortGalleryPost(t *testing.T) {
	rawHTML := `<!doctype html><html><head><title>图集标题</title></head><body>
		<nav><a href="/home">首页</a></nav>
		<div class="post-content">
			<img src="/imgs/shot.webp" alt="预览">
			<p>短评一句</p>
			<script>evil()</script>
		</div>
		<footer>版权所有</footer>
	</body></html>`
	pageURL, _ := url.Parse("https://gallery.example.com/post/1")
	res, err := ExtractFromBytes([]byte(rawHTML), pageURL)
	if err != nil {
		t.Fatalf("expected fallback extraction to succeed, got %v", err)
	}
	if !strings.Contains(res.ContentHTML, `https://gallery.example.com/imgs/shot.webp`) || !strings.Contains(res.PlainText, "短评一句") {
		t.Fatalf("unexpected fallback result: %+v", res)
	}
	if strings.Contains(res.ContentHTML, "evil()") || strings.Contains(res.ContentHTML, "版权所有") {
		t.Fatalf("fallback failed to strip script/footer: %s", res.ContentHTML)
	}
}

func TestFetchAndExtractTypedErrorsAndHeaders(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.Header.Get("User-Agent"), "Chrome/") || r.Header.Get("Accept-Language") == "" {
			t.Fatalf("expected browser-like headers, got UA=%q Accept-Language=%q", r.Header.Get("User-Agent"), r.Header.Get("Accept-Language"))
		}
		switch r.URL.Path {
		case "/plain":
			w.Header().Set("Content-Type", "text/plain")
			w.WriteHeader(http.StatusOK)
		case "/waf521":
			w.WriteHeader(521)
		default:
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(`<html><body><article><img src="/a.jpg"><p>ok</p></article></body></html>`))
		}
	}))
	defer srv.Close()

	if _, err := FetchAndExtract(context.Background(), srv.URL+"/plain", "", true); !errors.Is(err, ErrNonHTMLResponse) {
		t.Fatalf("expected ErrNonHTMLResponse on text/plain, got %v", err)
	}

	_, err := FetchAndExtract(context.Background(), srv.URL+"/waf521", "", true)
	var upErr *UpstreamStatusError
	if !errors.As(err, &upErr) || upErr.StatusCode != 521 {
		t.Fatalf("expected UpstreamStatusError(521), got %v", err)
	}
}

func TestNormalizeImagesAndSiteSpecificExtraction(t *testing.T) {
	rawHTML := `<!doctype html><html><head><title>微信好文</title></head><body>
		<div id="js_content" class="rich_media_content">
			<p>第一段正文</p>
			<img data-src="/wx/pic1.jpg" src="data:image/gif;base64,R0lGODlhAQABAIAAAAAAAP///yH5BAEAAAAALAAAAAABAAEAAAIBRAA7" alt="图1"/>
			<img data-original="https://cdn.example.com/pic2.webp" srcset="/s1.jpg 1x, /s2.jpg 2x"/>
			<div class="qr_code_pc">扫码关注</div>
			<div class="related-posts">猜你喜欢广告</div>
		</div>
	</body></html>`
	pageURL, _ := url.Parse("https://mp.weixin.qq.com/s/demo123")
	res, err := ExtractFromBytes([]byte(rawHTML), pageURL)
	if err != nil {
		t.Fatalf("expected site-specific extraction to succeed, got %v", err)
	}
	if !strings.Contains(res.ContentHTML, `https://mp.weixin.qq.com/wx/pic1.jpg`) {
		t.Fatalf("expected data-src promoted and resolved, got: %s", res.ContentHTML)
	}
	if !strings.Contains(res.ContentHTML, `https://cdn.example.com/pic2.webp`) {
		t.Fatalf("expected data-original promoted, got: %s", res.ContentHTML)
	}
	if !strings.Contains(res.ContentHTML, `https://mp.weixin.qq.com/s2.jpg 2x`) {
		t.Fatalf("expected srcset preserved & resolved, got: %s", res.ContentHTML)
	}
	if strings.Contains(res.ContentHTML, "扫码关注") || strings.Contains(res.ContentHTML, "猜你喜欢") {
		t.Fatalf("expected noise boilerplate stripped, got: %s", res.ContentHTML)
	}
	if res.Title != "微信好文" {
		t.Fatalf("expected <head><title> preserved after NormalizeImages, got %q", res.Title)
	}
}

func TestSiteSpecificPriorityAndSrcsetSecurity(t *testing.T) {
	// Nested sspai HTML: outer class="content" wraps inner class="article-body"; rule must prefer article-body.
	sspaiHTML := `<!doctype html><html><head><title>少数派测试</title></head><body>
		<div class="content"><div class="nav-wrap">外层导航</div><div class="article-body"><p>核心正文段落</p></div></div>
	</body></html>`
	sspaiURL, _ := url.Parse("https://sspai.com/post/12345")
	res, err := ExtractFromBytes([]byte(sspaiHTML), sspaiURL)
	if err != nil {
		t.Fatalf("expected sspai extraction success, got %v", err)
	}
	if strings.Contains(res.ContentHTML, "外层导航") || !strings.Contains(res.ContentHTML, "核心正文段落") {
		t.Fatalf("expected inner article-body preferred over outer content, got: %s", res.ContentHTML)
	}

	// SanitizeHTML: drop unsafe 2nd+ srcset candidates & javascript poster while preserving commas inside CDN URLs.
	dirty := `<img src="https://ok.com/a.jpg" srcset="https://cdn.example.com/a.jpg?x-oss-process=image/resize,w_800 1x, //tracker.evil/leak 2x, data:image/svg+xml,<svg></svg> 3x"/><video poster="javascript:alert(1)" controls></video>`
	clean := SanitizeHTML(dirty)
	if !strings.Contains(clean, "x-oss-process=image/resize,w_800 1x") {
		t.Fatalf("expected CDN comma query preserved in srcset, got: %s", clean)
	}
	if strings.Contains(clean, "tracker.evil") || strings.Contains(clean, "data:image/svg+xml") {
		t.Fatalf("expected unsafe 2nd+ srcset candidates stripped, got: %s", clean)
	}
	if strings.Contains(clean, "javascript:") || strings.Contains(clean, "poster=") {
		t.Fatalf("expected unsafe video poster stripped, got: %s", clean)
	}
}

func TestCustomSelectorSameHostCookieStripAndRenderer(t *testing.T) {
	if err := ValidateSelector("article.main > p"); err != nil {
		t.Fatalf("expected valid selector, got %v", err)
	}
	if err := ValidateSelector("div[broken"); err == nil {
		t.Fatalf("expected invalid selector rejected")
	}
	if err := ValidateHeaderValue("ok=1; b=2", 128); err != nil {
		t.Fatalf("expected valid cookie header, got %v", err)
	}
	if err := ValidateHeaderValue("ok=1\r\nEvil: x", 128); err == nil {
		t.Fatalf("expected CRLF injection rejected")
	}

	// Custom selector takes priority over site-specific / fallback rules and ignores nested duplicate descendants.
	htmlDoc := `<!doctype html><html><head><title>Custom</title></head><body>
		<div class="noise-header">广告头</div>
		<section class="target-body"><div class="target-body"><p>只提目标选择器内部段落</p></div></section>
	</body></html>`
	pageURL, _ := url.Parse("https://example.org/p/1")
	res, err := ExtractFromBytesWithOptions([]byte(htmlDoc), pageURL, ExtractOptions{ScraperSelector: ".target-body"})
	if err != nil {
		t.Fatalf("expected selector extraction ok, got %v", err)
	}
	if strings.Contains(res.ContentHTML, "广告头") || strings.Count(res.ContentHTML, "只提目标选择器内部段落") != 1 {
		t.Fatalf("expected deduplicated selector output, got: %s", res.ContentHTML)
	}

	// Same-host Cookie attached; cross-host redirect strips Cookie!
	var thirdPartySawCookie bool
	thirdParty := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != "" {
			thirdPartySawCookie = true
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<html><body><article><p>Redirected third-party article content with enough length to pass readability extraction checks reliably.</p></article></body></html>`))
	}))
	defer thirdParty.Close()

	var originSawCookie, originSawUA bool
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") == "token=abc" {
			originSawCookie = true
		}
		if r.Header.Get("User-Agent") == "MyReader/1.0" {
			originSawUA = true
		}
		if r.URL.Path == "/redirect" {
			crossHostURL := strings.Replace(thirdParty.URL, "127.0.0.1", "localhost", 1)
			http.Redirect(w, r, crossHostURL+"/target", http.StatusFound)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<html><body><div class="picked"><p>Same-host cookie article text.</p></div></body></html>`))
	}))
	defer origin.Close()

	originURL, _ := url.Parse(origin.URL)
	ftRes, err := FetchAndExtractWithOptions(context.Background(), origin.URL+"/same", FetchOptions{
		AllowPrivate:       true,
		UserAgent:          "MyReader/1.0",
		Cookie:             "token=abc",
		AllowedCookieHosts: []string{originURL.Hostname()},
		ScraperSelector:    ".picked",
	})
	if err != nil || !originSawCookie || !originSawUA || !strings.Contains(ftRes.ContentHTML, "Same-host cookie article text") {
		t.Fatalf("expected same-host cookie/UA & selector ok, got err=%v cookie=%v ua=%v html=%v", err, originSawCookie, originSawUA, ftRes)
	}

	_, err = FetchAndExtractWithOptions(context.Background(), origin.URL+"/redirect", FetchOptions{
		AllowPrivate:       true,
		Cookie:             "token=abc",
		AllowedCookieHosts: []string{originURL.Hostname()},
	})
	if err != nil || thirdPartySawCookie {
		t.Fatalf("expected cross-host redirect to strip Cookie, err=%v sawCookie=%v", err, thirdPartySawCookie)
	}
}

func TestSanitizeHTMLRestrictsClassAttributes(t *testing.T) {
	in := `<div class="fixed inset-0 z-50 bg-white">spoof</div>` +
		`<span class="fixed inset-0 text-red-500">bad-span</span>` +
		`<pre class="hljs"><code class="language-go hljs">fmt.Println("hi")</code></pre>` +
		`<span class="hljs-keyword">func</span>` +
		`<code class="wp-block-code language-ts evil-class">const x = 1</code>`
	out := SanitizeHTML(in)
	for _, forbidden := range []string{"fixed", "inset-0", "z-50", "bg-white", "text-red-500", "wp-block-code", "evil-class"} {
		if strings.Contains(out, forbidden) {
			t.Fatalf("expected untrusted class %q stripped, got %q", forbidden, out)
		}
	}
	for _, allowed := range []string{`class="hljs"`, `class="language-go hljs"`, `class="hljs-keyword"`, `class="language-ts"`} {
		if !strings.Contains(out, allowed) {
			t.Fatalf("expected safe highlighting class %s preserved, got %q", allowed, out)
		}
	}
}

func TestCloneFilteredNodePreservesFragmentHref(t *testing.T) {
	doc, err := html.Parse(strings.NewReader(`<p><a href="#fn1">1</a> <a href="/about">About</a></p>`))
	if err != nil {
		t.Fatal(err)
	}
	pageURL, _ := url.Parse("https://example.com/blog/post")
	cloned := cloneFilteredNode(doc, pageURL)
	var out strings.Builder
	if err := html.Render(&out, cloned); err != nil {
		t.Fatal(err)
	}
	rendered := out.String()
	if !strings.Contains(rendered, `href="#fn1"`) {
		t.Fatalf("expected fragment href preserved, got %q", rendered)
	}
	if !strings.Contains(rendered, `href="https://example.com/about"`) {
		t.Fatalf("expected relative href resolved, got %q", rendered)
	}
}

func TestNormalizeImagesUnwrapsNoscriptAndExtraLazyAttrs(t *testing.T) {
	pageURL, _ := url.Parse("https://example.com/post/1")
	raw := `<img src="data:image/gif;base64,R0lGODlhAQABAIAAAP///wAAACH5BAEAAAAALAAAAAABAAEAAAICRAEAOw==">` +
		`<noscript><img src="/imgs/real.jpg" srcset="/imgs/real-2x.jpg 2x"></noscript>` +
		`<img src="https://example.com/post/1" data-orig-src="/imgs/healed.png">` +
		`<img data-hi-res-src="https://cdn.example.com/hires.webp">`
	got := NormalizeImages(raw, pageURL)
	clean := SanitizeHTML(got)
	for _, want := range []string{
		`src="https://example.com/imgs/real.jpg"`,
		`srcset="https://example.com/imgs/real-2x.jpg 2x"`,
		`src="https://example.com/imgs/healed.png"`,
		`src="https://cdn.example.com/hires.webp"`,
	} {
		if !strings.Contains(clean, want) {
			t.Fatalf("expected %s preserved after NormalizeImages+SanitizeHTML, got %q", want, clean)
		}
	}
	if strings.Contains(clean, "data:image/gif") {
		t.Fatalf("expected placeholder gif replaced by noscript image, got %q", clean)
	}
	// Verify normal filenames containing substrings like "pixel", "default", "empty", or "/lazy-" are NOT falsely treated as placeholders.
	for _, validURL := range []string{
		"https://cdn.example.com/google-pixel.jpg",
		"https://cdn.example.com/download.gif",
		"https://cdn.example.com/theme-default.png",
		"https://cdn.example.com/lazy-loading-guide.png",
		"https://cdn.example.com/non-empty.jpg",
	} {
		if isLazyPlaceholderURL(validURL) {
			t.Fatalf("expected %q NOT to be treated as a lazy placeholder", validURL)
		}
	}
	for _, fakeURL := range []string{
		"https://cdn.example.com/blank.gif",
		"https://cdn.example.com/default.png",
		"https://cdn.example.com/assets/lazy/img.png",
		"about:blank",
	} {
		if !isLazyPlaceholderURL(fakeURL) {
			t.Fatalf("expected %q to be treated as a lazy placeholder", fakeURL)
		}
	}
}
