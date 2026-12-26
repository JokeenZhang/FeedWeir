package fetcher

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/feedweir/feedweir/internal/applog"
	"github.com/feedweir/feedweir/internal/db"
	"github.com/feedweir/feedweir/internal/httputil"
	"github.com/feedweir/feedweir/internal/media"
	"github.com/feedweir/feedweir/internal/readability"
	"github.com/mmcdole/gofeed"
	"golang.org/x/net/html"
)

const (
	maxFeedBytes         = 10 * 1024 * 1024
	mediaArchiveWorkers  = 2
	mediaArchiveQueueCap = 256
	crossFeedDedupWindow = 7 * 24 * time.Hour
)

type mediaArchiveJob struct {
	entryID      int64
	feedUseProxy bool
}

// ProxyPolicy describes dynamic outbound proxy routing state (e.g. from built-in Clash).
type ProxyPolicy struct {
	ProxyURL       string
	RouteAll       bool
	DirectOverride bool
}

// DiscoveredFeed describes an automatically detected feed endpoint.
type DiscoveredFeed struct {
	Title       string `json:"title"`
	FeedURL     string `json:"feed_url"`
	SiteURL     string `json:"site_url"`
	Description string `json:"description"`
}

// Service handles feed discovery, fetching, and scheduled background updates.
type Service struct {
	store                *db.Store
	media                *media.Service
	defaultProxy         string
	dynamicProxyFn       func() string
	routeAllFn           func() bool
	proxyPolicyFn        func() ProxyPolicy
	defaultRendererURL   string
	defaultRendererToken string
	allowPrivate         bool
	dailyHook            func(context.Context)
	schedRefreshHooks    ScheduledRefreshHooks
	bgMu                 sync.RWMutex
	bgCtx                context.Context
	mediaMu              sync.Mutex
	mediaQueue           []mediaArchiveJob
	mediaPending         map[int64]struct{}
	mediaWorkers         int
	schedWG              sync.WaitGroup
	mediaWG              sync.WaitGroup
	webhookWG            sync.WaitGroup
	lastShrinkUnix       atomic.Int64
}

// NewService constructs a fetcher Service.
func NewService(store *db.Store, defaultProxy string, allowPrivate bool) *Service {
	svc := &Service{
		store:        store,
		defaultProxy: defaultProxy,
		allowPrivate: allowPrivate,
		bgCtx:        context.Background(),
		mediaPending: make(map[int64]struct{}),
	}
	svc.lastShrinkUnix.Store(time.Now().Unix())
	return svc
}

// ScheduledRefreshHooks receives per-user progress updates during background scheduled refreshes.
type ScheduledRefreshHooks struct {
	OnStart    func(userID int64, total int)
	OnItemDone func(userID int64, inserted int, err error)
	OnFinish   func(userID int64)
}

// SetScheduledRefreshHooks registers optional callbacks for reporting scheduled refresh progress per user.
func (s *Service) SetScheduledRefreshHooks(hooks ScheduledRefreshHooks) {
	s.bgMu.Lock()
	s.schedRefreshHooks = hooks
	s.bgMu.Unlock()
}

// SetRendererDefaults configures optional fallback external renderer defaults from environment config.
func (s *Service) SetRendererDefaults(rendererURL, rendererToken string) {
	s.defaultRendererURL = strings.TrimSpace(rendererURL)
	s.defaultRendererToken = strings.TrimSpace(rendererToken)
}

// SetDynamicProxyPolicy registers a unified dynamic proxy policy callback (e.g. built-in Mihomo).
func (s *Service) SetDynamicProxyPolicy(fn func() ProxyPolicy) {
	s.bgMu.Lock()
	s.proxyPolicyFn = fn
	s.bgMu.Unlock()
}

// SetDynamicProxy registers a runtime proxy callback (e.g. built-in Mihomo) evaluated before static proxy_url.
func (s *Service) SetDynamicProxy(fn func() string) {
	s.bgMu.Lock()
	s.dynamicProxyFn = fn
	s.bgMu.Unlock()
}

// SetDynamicRouteAll registers a callback reporting whether built-in Clash should route all fetcher traffic via rules.
func (s *Service) SetDynamicRouteAll(fn func() bool) {
	s.bgMu.Lock()
	s.routeAllFn = fn
	s.bgMu.Unlock()
}

func (s *Service) resolveDynamicPolicy() ProxyPolicy {
	s.bgMu.RLock()
	policyFn := s.proxyPolicyFn
	proxyFn := s.dynamicProxyFn
	routeAllFn := s.routeAllFn
	s.bgMu.RUnlock()
	if policyFn != nil {
		p := policyFn()
		p.ProxyURL = strings.TrimSpace(p.ProxyURL)
		return p
	}
	var policy ProxyPolicy
	if proxyFn != nil {
		policy.ProxyURL = strings.TrimSpace(proxyFn())
	}
	if routeAllFn != nil {
		policy.RouteAll = routeAllFn()
	}
	return policy
}

// SetDailyMaintenanceHook registers an optional daily maintenance callback (e.g., per-user WebDAV backups).
func (s *Service) SetDailyMaintenanceHook(fn func(context.Context)) {
	s.bgMu.Lock()
	s.dailyHook = fn
	s.bgMu.Unlock()
}

func (s *Service) effectiveRenderer(ctx context.Context) (string, string) {
	rURL := strings.TrimSpace(s.store.GetSetting(ctx, "renderer_url"))
	if rURL == "" {
		rURL = s.defaultRendererURL
	}
	rTok := strings.TrimSpace(s.store.GetSetting(ctx, "renderer_token"))
	if rTok == "" {
		rTok = s.defaultRendererToken
	}
	return rURL, rTok
}

// ShouldRetryWithProxy reports whether a direct fetch failure should be retried once via the global proxy.
func ShouldRetryWithProxy(err error, statusCode int) bool {
	if errors.Is(err, httputil.ErrBlockedHost) {
		return false
	}
	if statusCode == http.StatusForbidden || statusCode == http.StatusTooManyRequests || (statusCode >= 500 && statusCode <= 599) {
		return true
	}
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return true
	}
	var upErr *readability.UpstreamStatusError
	if errors.As(err, &upErr) {
		c := upErr.StatusCode
		if c == http.StatusForbidden || c == http.StatusTooManyRequests || (c >= 500 && c <= 599) {
			return true
		}
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "eof") ||
		strings.Contains(msg, "connection reset") ||
		strings.Contains(msg, "connection refused") ||
		strings.Contains(msg, "no such host") ||
		strings.Contains(msg, "network is unreachable") ||
		strings.Contains(msg, "no route to host") ||
		strings.Contains(msg, "i/o timeout") ||
		strings.Contains(msg, "handshake timeout") ||
		strings.Contains(msg, "broken pipe") ||
		strings.Contains(msg, "tls:") ||
		strings.Contains(msg, "x509:")
}

func computeBackoffDuration(intervalMin, errorCount int, retryAfter string) time.Duration {
	if intervalMin <= 0 {
		intervalMin = 30
	}
	base := time.Duration(intervalMin) * time.Minute
	shift := errorCount
	if shift < 0 {
		shift = 0
	}
	if shift > 6 {
		shift = 6
	}
	backoff := base << shift
	const maxBackoff = 24 * time.Hour
	if backoff > maxBackoff || backoff <= 0 {
		backoff = maxBackoff
	}
	if ra := strings.TrimSpace(retryAfter); ra != "" {
		var raDur time.Duration
		if secs, err := strconv.Atoi(ra); err == nil && secs > 0 {
			raDur = time.Duration(secs) * time.Second
		} else if t, err := http.ParseTime(ra); err == nil {
			raDur = time.Until(t)
		}
		if raDur > backoff {
			if raDur > maxBackoff {
				raDur = maxBackoff
			}
			backoff = raDur
		}
	}
	return backoff
}

func BuildAllowedCookieHosts(rawURLs ...string) []string {
	var hosts []string
	seen := make(map[string]struct{})
	for _, raw := range rawURLs {
		u, err := url.Parse(strings.TrimSpace(raw))
		if err != nil {
			continue
		}
		h := strings.ToLower(strings.TrimSpace(u.Hostname()))
		if h == "" {
			continue
		}
		if _, ok := seen[h]; !ok {
			seen[h] = struct{}{}
			hosts = append(hosts, h)
		}
	}
	return hosts
}

// SetMediaService attaches the media service used for automatic image localization.
func (s *Service) SetMediaService(m *media.Service) {
	s.media = m
}

func (s *Service) backgroundContext() context.Context {
	s.bgMu.RLock()
	ctx := s.bgCtx
	s.bgMu.RUnlock()
	if ctx == nil {
		return context.Background()
	}
	return ctx
}

func (s *Service) enqueueMediaArchive(entryID int64, feedUseProxy bool) {
	if s.media == nil || entryID <= 0 {
		return
	}
	parentCtx := s.backgroundContext()
	if parentCtx.Err() != nil {
		return
	}
	s.mediaMu.Lock()
	if s.mediaPending == nil {
		s.mediaPending = make(map[int64]struct{})
	}
	if _, exists := s.mediaPending[entryID]; exists {
		s.mediaMu.Unlock()
		return
	}
	if len(s.mediaQueue) >= mediaArchiveQueueCap {
		s.mediaMu.Unlock()
		applog.L("media").Warn("media archive queue full, dropping job", "entry_id", entryID, "queue_cap", mediaArchiveQueueCap)
		return
	}
	s.mediaPending[entryID] = struct{}{}
	s.mediaQueue = append(s.mediaQueue, mediaArchiveJob{
		entryID:      entryID,
		feedUseProxy: feedUseProxy,
	})
	if s.mediaWorkers < mediaArchiveWorkers {
		s.mediaWorkers++
		s.mediaWG.Add(1)
		go s.runMediaWorker()
	}
	s.mediaMu.Unlock()
}

func (s *Service) runMediaWorker() {
	defer func() {
		if rec := recover(); rec != nil {
			applog.L("media").Error("media worker panic recovered", "panic", fmt.Sprint(rec))
			s.mediaMu.Lock()
			if s.mediaWorkers > 0 {
				s.mediaWorkers--
			}
			s.mediaMu.Unlock()
		}
		s.mediaWG.Done()
	}()
	for {
		parentCtx := s.backgroundContext()
		s.mediaMu.Lock()
		if parentCtx.Err() != nil {
			for _, qj := range s.mediaQueue {
				delete(s.mediaPending, qj.entryID)
			}
			s.mediaQueue = nil
			s.mediaWorkers--
			s.mediaMu.Unlock()
			return
		}
		if len(s.mediaQueue) == 0 {
			s.mediaWorkers--
			isLast := s.mediaWorkers == 0
			s.mediaMu.Unlock()
			if isLast {
				s.ReleaseIdleMemory(parentCtx)
			}
			return
		}
		job := s.mediaQueue[0]
		copy(s.mediaQueue, s.mediaQueue[1:])
		s.mediaQueue[len(s.mediaQueue)-1] = mediaArchiveJob{}
		s.mediaQueue = s.mediaQueue[:len(s.mediaQueue)-1]
		if len(s.mediaQueue) == 0 {
			s.mediaQueue = nil
		}
		s.mediaMu.Unlock()

		func() {
			defer func() {
				if rec := recover(); rec != nil {
					applog.L("media").Error("media archive job panic recovered", "entry_id", job.entryID, "panic", fmt.Sprint(rec))
				}
				s.mediaMu.Lock()
				delete(s.mediaPending, job.entryID)
				s.mediaMu.Unlock()
			}()
			jobCtx, cancel := context.WithTimeout(parentCtx, 45*time.Second)
			defer cancel()
			feedProxy, globalProxy := s.resolveProxy(jobCtx, job.feedUseProxy)
			if _, err := s.media.ArchiveEntryMediaWithFallback(jobCtx, job.entryID, feedProxy, globalProxy, s.allowPrivate); err != nil && parentCtx.Err() == nil {
				applog.L("media").Warn("background media archive failed", "entry_id", job.entryID, "error", applog.RedactError(err))
			}
		}()
	}
}

func (s *Service) resolveProxy(ctx context.Context, feedUseProxy bool) (initialProxy, fallbackProxy string) {
	policy := s.resolveDynamicPolicy()
	if policy.DirectOverride {
		return "", ""
	}
	globalProxy := policy.ProxyURL
	if globalProxy == "" {
		globalProxy = strings.TrimSpace(s.store.GetSetting(ctx, "proxy_url"))
	}
	if globalProxy == "" {
		globalProxy = s.defaultProxy
	}
	if feedUseProxy || policy.RouteAll {
		return globalProxy, globalProxy
	}
	return "", globalProxy
}

// DiscoverFeed checks if rawURL is a feed or extracts <link rel="alternate"> feeds from an HTML page.
func (s *Service) DiscoverFeed(ctx context.Context, rawURL string, useProxy bool) ([]DiscoveredFeed, error) {
	proxyURL, globalProxy := s.resolveProxy(ctx, useProxy)
	var parsed *url.URL
	var err error
	if proxyURL != "" || globalProxy != "" {
		parsed, err = httputil.ValidateURLForProxy(rawURL, s.allowPrivate)
	} else {
		parsed, err = httputil.ValidateURL(rawURL, s.allowPrivate)
	}
	if err != nil {
		return nil, err
	}

	doDiscoverReq := func(pURL string) (*http.Response, error) {
		client, err := httputil.NewClient(httputil.ClientOptions{
			ProxyURL:       pURL,
			Timeout:        20 * time.Second,
			AllowPrivateIP: s.allowPrivate,
		})
		if err != nil {
			return nil, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String(), nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", "FeedWeir/1.0 (+https://github.com/feedweir/feedweir)")
		return client.Do(req)
	}

	resp, err := doDiscoverReq(proxyURL)
	if proxyURL == "" && globalProxy != "" {
		status := 0
		if resp != nil {
			status = resp.StatusCode
		}
		if ShouldRetryWithProxy(err, status) {
			if resp != nil {
				resp.Body.Close()
			}
			resp, err = doDiscoverReq(globalProxy)
		}
	}
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 400 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxFeedBytes))
	if err != nil {
		return nil, err
	}

	finalURL := parsed
	if resp.Request != nil && resp.Request.URL != nil {
		finalURL = resp.Request.URL
	}

	// 1. Try parsing directly as RSS/Atom/JSON Feed
	fp := gofeed.NewParser()
	if feed, err := fp.Parse(bytes.NewReader(body)); err == nil && feed != nil && (feed.Title != "" || len(feed.Items) > 0) {
		siteURL := strings.TrimSpace(feed.Link)
		if siteURL == "" {
			siteURL = finalURL.Scheme + "://" + finalURL.Host
		}
		return []DiscoveredFeed{{
			Title:       fallbackStr(strings.TrimSpace(feed.Title), finalURL.Host),
			FeedURL:     finalURL.String(),
			SiteURL:     siteURL,
			Description: strings.TrimSpace(feed.Description),
		}}, nil
	}

	// 2. Parse HTML <link rel="alternate">
	doc, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("failed to parse HTML or feed")
	}

	var results []DiscoveredFeed
	seen := make(map[string]bool)
	pageTitle := ""

	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && n.Data == "title" && n.FirstChild != nil && pageTitle == "" {
			pageTitle = strings.TrimSpace(n.FirstChild.Data)
		}
		if n.Type == html.ElementNode && n.Data == "link" {
			var rel, typ, href, title string
			for _, a := range n.Attr {
				switch strings.ToLower(a.Key) {
				case "rel":
					rel = strings.ToLower(a.Val)
				case "type":
					typ = strings.ToLower(a.Val)
				case "href":
					href = strings.TrimSpace(a.Val)
				case "title":
					title = strings.TrimSpace(a.Val)
				}
			}
			if strings.Contains(rel, "alternate") && href != "" &&
				(strings.Contains(typ, "rss") || strings.Contains(typ, "atom") || strings.Contains(typ, "feed+json") || strings.Contains(typ, "xml")) {
				if refURL, err := url.Parse(href); err == nil {
					resolved := finalURL.ResolveReference(refURL).String()
					if !seen[resolved] {
						seen[resolved] = true
						results = append(results, DiscoveredFeed{
							Title:   fallbackStr(title, fallbackStr(pageTitle, finalURL.Host)),
							FeedURL: resolved,
							SiteURL: finalURL.Scheme + "://" + finalURL.Host,
						})
					}
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)

	if len(results) == 0 {
		return nil, fmt.Errorf("no RSS/Atom/JSON feed found at %s", rawURL)
	}
	return results, nil
}

// FetchOptions controls per-fetch behavior overrides.
type FetchOptions struct {
	IgnoreCache bool
}

// FetchFeed fetches a single feed by ID, updates ETag/Last-Modified/backoff, upserts new entries, and optionally fetches fulltext.
func (s *Service) FetchFeed(ctx context.Context, feedID int64) (int, error) {
	return s.FetchFeedWithOptions(ctx, feedID, FetchOptions{})
}

// FetchFeedWithOptions fetches a single feed by ID with optional cache-bypass behavior.
func (s *Service) FetchFeedWithOptions(ctx context.Context, feedID int64, opts FetchOptions) (int, error) {
	var feed db.Feed
	var folderID sql.NullInt64
	var autoFT, useProxy int
	err := s.store.DB.QueryRowContext(ctx, `
		SELECT id, user_id, folder_id, title, feed_url, site_url, icon_url, etag, last_modified,
		       auto_fulltext, use_proxy, refresh_interval_min, error_count,
		       scraper_selector, user_agent, request_cookie, last_fetched_at
		FROM feeds WHERE id = ?
	`, feedID).Scan(
		&feed.ID, &feed.UserID, &folderID, &feed.Title, &feed.FeedURL, &feed.SiteURL, &feed.IconURL,
		&feed.ETag, &feed.LastModified, &autoFT, &useProxy, &feed.RefreshIntervalMin, &feed.ErrorCount,
		&feed.ScraperSelector, &feed.UserAgent, &feed.RequestCookie, &feed.LastFetchedAt,
	)
	if err != nil {
		return 0, err
	}
	if folderID.Valid {
		v := folderID.Int64
		feed.FolderID = &v
	}
	if db.IsVirtualFeedURL(feed.FeedURL) {
		return 0, nil
	}
	feed.AutoFulltext = autoFT != 0
	feed.UseProxy = useProxy != 0

	proxyURL, globalProxy := s.resolveProxy(ctx, feed.UseProxy)
	var parsed *url.URL
	if proxyURL != "" || globalProxy != "" {
		parsed, err = httputil.ValidateURLForProxy(feed.FeedURL, s.allowPrivate)
	} else {
		parsed, err = httputil.ValidateURL(feed.FeedURL, s.allowPrivate)
	}
	if err != nil {
		s.recordFeedError(ctx, feed.ID, feed.FeedURL, feed.RefreshIntervalMin, feed.ErrorCount, err, "", proxyURL != "")
		return 0, err
	}
	allowedCookieHosts := BuildAllowedCookieHosts(feed.FeedURL, feed.SiteURL)
	ua := strings.TrimSpace(feed.UserAgent)
	if ua == "" {
		ua = "FeedWeir/1.0 (+https://github.com/feedweir/feedweir)"
	}

	doFetchReq := func(pURL string) (*http.Response, error) {
		client, cErr := httputil.NewClient(httputil.ClientOptions{
			ProxyURL:       pURL,
			Timeout:        25 * time.Second,
			AllowPrivateIP: s.allowPrivate,
		})
		if cErr != nil {
			return nil, cErr
		}
		baseRedirect := client.CheckRedirect
		client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
			if baseRedirect != nil {
				if rErr := baseRedirect(req, via); rErr != nil {
					return rErr
				}
			}
			if !readability.HostMatchesAllowed(req.URL.Hostname(), allowedCookieHosts) {
				req.Header.Del("Cookie")
			}
			return nil
		}
		req, rErr := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String(), nil)
		if rErr != nil {
			return nil, rErr
		}
		req.Header.Set("User-Agent", ua)
		if cookie := strings.TrimSpace(feed.RequestCookie); cookie != "" && readability.HostMatchesAllowed(parsed.Hostname(), allowedCookieHosts) {
			req.Header.Set("Cookie", cookie)
		}
		if !opts.IgnoreCache {
			if feed.ETag != "" {
				req.Header.Set("If-None-Match", feed.ETag)
			}
			if feed.LastModified != "" {
				req.Header.Set("If-Modified-Since", feed.LastModified)
			}
		}
		return client.Do(req)
	}

	resp, err := doFetchReq(proxyURL)
	usedProxyURL := proxyURL
	if proxyURL == "" && globalProxy != "" {
		status := 0
		if resp != nil {
			status = resp.StatusCode
		}
		if ShouldRetryWithProxy(err, status) {
			applog.L("fetcher").Info("direct feed fetch failed, retrying via proxy",
				"feed_id", feed.ID,
				"host", applog.RedactURL(feed.FeedURL),
				"proxy_host", applog.RedactURL(globalProxy),
				"direct_status", status,
				"direct_error", applog.RedactError(err),
			)
			if resp != nil {
				resp.Body.Close()
			}
			usedProxyURL = globalProxy
			resp, err = doFetchReq(globalProxy)
		}
	}
	if err != nil {
		s.recordFeedError(ctx, feed.ID, feed.FeedURL, feed.RefreshIntervalMin, feed.ErrorCount, err, "", usedProxyURL != "")
		return 0, err
	}
	defer resp.Body.Close()

	intervalMin := feed.RefreshIntervalMin
	if intervalMin <= 0 {
		intervalMin = 30
	}
	nextNormal := time.Now().UTC().Add(time.Duration(intervalMin) * time.Minute)

	if resp.StatusCode == http.StatusNotModified {
		_, _ = s.store.DB.ExecContext(ctx, `
			UPDATE feeds SET last_fetched_at = CURRENT_TIMESTAMP, next_fetch_at = ?, last_error = '', error_count = 0, updated_at = CURRENT_TIMESTAMP
			WHERE id = ?
		`, nextNormal, feed.ID)
		return 0, nil
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 400 {
		fetchErr := fmt.Errorf("HTTP %d", resp.StatusCode)
		s.recordFeedError(ctx, feed.ID, feed.FeedURL, intervalMin, feed.ErrorCount, fetchErr, resp.Header.Get("Retry-After"), usedProxyURL != "")
		return 0, fetchErr
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxFeedBytes))
	if err != nil {
		s.recordFeedError(ctx, feed.ID, feed.FeedURL, intervalMin, feed.ErrorCount, err, "", usedProxyURL != "")
		return 0, err
	}

	fp := gofeed.NewParser()
	parsedFeed, err := fp.Parse(bytes.NewReader(body))
	if err != nil {
		s.recordFeedError(ctx, feed.ID, feed.FeedURL, intervalMin, feed.ErrorCount, err, "", usedProxyURL != "")
		return 0, err
	}

	newETag := strings.TrimSpace(resp.Header.Get("ETag"))
	newLastMod := strings.TrimSpace(resp.Header.Get("Last-Modified"))
	siteURL := httputil.SafeExternalURL(feed.SiteURL)
	if siteURL == "" && parsedFeed.Link != "" {
		siteURL = httputil.SafeExternalURL(parsedFeed.Link)
	}
	iconURL := httputil.SafeExternalURL(feed.IconURL)
	if iconURL == "" && parsedFeed.Image != nil {
		iconURL = httputil.SafeExternalURL(parsedFeed.Image.URL)
	}
	desc := strings.TrimSpace(parsedFeed.Description)

	insertedCount := 0
	autoArchivedCount := 0
	droppedByRuleCount := 0
	dedupMarkedCount := 0
	crossFeedDedupEnabled := s.store.GetUserSetting(ctx, feed.UserID, "cross_feed_dedup_enabled") == "true"
	var insertedIDs []int64
	var pinnedMediaIDs []int64
	ruleHitCounts := make(map[int64]int64)
	var pendingWebhooks []pendingWebhookDelivery
	var newFulltextQueue []struct {
		id  int64
		url string
	}

	// Load enabled per-feed archive rules once per fetch so low-info entries are folded immediately on ingest.
	var compiledArchiveRules []db.CompiledArchiveRule
	if rawRules, rErr := s.store.ListEnabledFeedArchiveRules(ctx, feed.UserID, feed.ID); rErr != nil {
		applog.L("fetcher").Warn("failed to load feed archive rules", "feed_id", feed.ID, "user_id", feed.UserID, "error", applog.RedactError(rErr))
	} else if len(rawRules) > 0 {
		compiledArchiveRules = db.CompileArchiveRules(rawRules)
	}

	// Load enabled ingest rules matching global, folder, or single-feed scope.
	var compiledIngestRules []db.CompiledIngestRule
	if rawIngestRules, irErr := s.store.ListApplicableIngestRules(ctx, feed.UserID, feed.FolderID, feed.ID); irErr != nil {
		applog.L("fetcher").Warn("failed to load ingest rules", "feed_id", feed.ID, "user_id", feed.UserID, "error", applog.RedactError(irErr))
	} else if len(rawIngestRules) > 0 {
		compiledIngestRules = db.CompileIngestRules(rawIngestRules)
	}

	baseFallback := siteURL
	if baseFallback == "" {
		baseFallback = parsed.Scheme + "://" + parsed.Host
	}

	// Only cap entries on the very first fetch (last_fetched_at == nil) so subsequent updates stay complete.
	items := parsedFeed.Items
	if feed.LastFetchedAt == nil && len(items) > 0 {
		if maxInitial, convErr := strconv.Atoi(strings.TrimSpace(s.store.GetSetting(ctx, "initial_fetch_max_entries"))); convErr == nil && maxInitial > 0 && len(items) > maxInitial {
			sorted := make([]*gofeed.Item, len(items))
			copy(sorted, items)
			itemTime := func(it *gofeed.Item) time.Time {
				if it.PublishedParsed != nil {
					return it.PublishedParsed.UTC()
				}
				if it.UpdatedParsed != nil {
					return it.UpdatedParsed.UTC()
				}
				return time.Time{}
			}
			sort.SliceStable(sorted, func(i, j int) bool {
				ti, tj := itemTime(sorted[i]), itemTime(sorted[j])
				if ti.Equal(tj) {
					return false
				}
				return ti.After(tj)
			})
			items = sorted[:maxInitial]
		}
	}

	// Load pruned GUID tombstones so retention-pruned entries still present in upstream RSS XML do not resurrect as unread.
	prunedGUIDs, prunedErr := s.store.ListPrunedGUIDsForFeed(ctx, feed.ID)
	if prunedErr != nil {
		applog.L("fetcher").Warn("failed to load pruned entry guids", "feed_id", feed.ID, "user_id", feed.UserID, "error", applog.RedactError(prunedErr))
	}
	fetchNow := time.Now().UTC()

	for itemIdx, item := range items {
		if ctx.Err() != nil {
			return insertedCount, ctx.Err()
		}
		guid := strings.TrimSpace(item.GUID)
		if guid == "" {
			guid = strings.TrimSpace(item.Link)
		}
		if guid == "" {
			guid = strings.TrimSpace(item.Title)
		}
		if guid == "" {
			continue
		}
		if _, wasPruned := prunedGUIDs[guid]; wasPruned {
			continue
		}

		title := fallbackStr(strings.TrimSpace(item.Title), "(无标题)")
		rawEntryURL := httputil.SafeExternalURL(resolveLink(baseFallback, item.Link))
		entryURL := rawEntryURL
		if rawEntryURL != "" {
			if normURL, nErr := db.NormalizeClipURL(rawEntryURL); nErr == nil {
				entryURL = normURL
			}
		}
		// Skip duplicate items when an upstream feed rotates tracking query parameters with a new GUID.
		if entryURL != "" && entryURL != rawEntryURL {
			var dupExists int
			if qErr := s.store.DB.QueryRowContext(ctx,
				`SELECT 1 FROM entries WHERE user_id = ? AND feed_id = ? AND url = ? LIMIT 1`,
				feed.UserID, feed.ID, entryURL,
			).Scan(&dupExists); qErr == nil && dupExists == 1 {
				continue
			}
		}
		author := extractAuthor(item)

		rawContent := item.Content
		if strings.TrimSpace(rawContent) == "" {
			rawContent = item.Description
		}
		resolvedBase := entryURL
		if resolvedBase == "" {
			resolvedBase = baseFallback
		}
		rawContent = resolveHTMLRelativeURLs(rawContent, resolvedBase)
		if baseParsed, err := url.Parse(resolvedBase); err == nil {
			rawContent = readability.NormalizeImages(rawContent, baseParsed)
		}
		cleanContent := readability.SanitizeHTML(rawContent)
		plain := readability.ExtractPlainText(cleanContent)
		summary := buildSummary(item.Description, plain)

		thumb := httputil.SafeExternalURL(resolveLink(resolvedBase, extractThumbnail(item, cleanContent)))
		encURL, encType, encLen := extractEnclosure(item)
		encURL = httputil.SafeExternalURL(resolveLink(resolvedBase, encURL))

		var pub time.Time
		if item.PublishedParsed != nil {
			pub = item.PublishedParsed.UTC()
		} else if item.UpdatedParsed != nil {
			pub = item.UpdatedParsed.UTC()
		} else {
			// Preserve top-to-bottom feed order when upstream items omit publication dates.
			pub = fetchNow.Add(-time.Duration(itemIdx) * time.Second)
		}
		// Clamp erroneous future timestamps so broken feeds cannot permanently pin items at top or escape retention pruning.
		if pub.After(fetchNow.Add(5 * time.Minute)) {
			pub = fetchNow
		}

		matchInput := db.ArchiveMatchInput{
			Title:        title,
			Summary:      summary,
			PlainContent: plain,
			Author:       author,
			URL:          entryURL,
		}

		autoArchived := false
		autoMarkRead := false
		if len(compiledArchiveRules) > 0 {
			autoArchived, autoMarkRead, _ = db.MatchCompiledArchiveRules(compiledArchiveRules, matchInput)
		}

		var ruleRes db.IngestRuleEvalResult
		if len(compiledIngestRules) > 0 {
			ruleRes = db.EvaluateIngestRules(compiledIngestRules, matchInput)
			if ruleRes.Drop {
				for _, rid := range ruleRes.MatchedRuleIDs {
					ruleHitCounts[rid]++
				}
				droppedByRuleCount++
				continue
			}
		}

		nowUTC := time.Now().UTC()
		finalArchived := (autoArchived || ruleRes.Archive) && !ruleRes.ReadLater && !ruleRes.PinMedia
		var archivedAtArg any
		isReadInt := 0
		var readUpdatedAtArg any
		isReadLaterInt := 0
		var readLaterUpdatedAtArg any
		isMediaPinnedInt := 0
		if finalArchived {
			archivedAtArg = nowUTC
		}
		if ruleRes.MarkRead || (autoArchived && autoMarkRead) {
			isReadInt = 1
			readUpdatedAtArg = nowUTC
		}
		if ruleRes.ReadLater {
			isReadLaterInt = 1
			readLaterUpdatedAtArg = nowUTC
		}
		if ruleRes.PinMedia {
			isMediaPinnedInt = 1
		}

		canonHash := db.CanonicalEntryDedupHash(entryURL)
		tx, txErr := s.store.DB.BeginTx(ctx, nil)
		if txErr != nil {
			continue
		}
		res, err := tx.ExecContext(ctx, `
			INSERT OR IGNORE INTO entries(
				user_id, feed_id, guid, title, url, author, summary, content_html,
				thumbnail_url, enclosure_url, enclosure_type, enclosure_length, published_at,
				is_read, read_updated_at, is_read_later, read_later_updated_at, is_media_pinned, archived_at,
				canonical_url_hash
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`, feed.UserID, feed.ID, guid, title, entryURL, author, summary, cleanContent, thumb, encURL, encType, encLen, pub,
			isReadInt, readUpdatedAtArg, isReadLaterInt, readLaterUpdatedAtArg, isMediaPinnedInt, archivedAtArg, canonHash)
		if err != nil {
			_ = tx.Rollback()
			continue
		}
		affected, _ := res.RowsAffected()
		var entryID int64
		var dedupMatchedEntryID int64
		if affected > 0 {
			entryID, _ = res.LastInsertId()
			// Check cross-feed strict URL duplicate strictly inside the same single-connection tx
			// and only after confirming a new row was inserted (zero wasted queries on existing GUIDs).
			if crossFeedDedupEnabled && isReadInt == 0 && canonHash != "" && !ruleRes.ReadLater && !ruleRes.PinMedia && len(ruleRes.Tags) == 0 {
				cutoffStr := nowUTC.Add(-crossFeedDedupWindow).Format("2006-01-02 15:04:05")
				var matchedID int64
				dupErr := tx.QueryRowContext(ctx, `
					SELECT e.id
					FROM entries e
					INNER JOIN feeds f ON f.id = e.feed_id
					INNER JOIN feeds cur ON cur.id = ?
					WHERE cur.user_id = ?
					  AND cur.unsubscribed_at IS NULL
					  AND cur.archived_at IS NULL
					  AND cur.feed_url NOT LIKE 'feedweir://%'
					  AND e.user_id = ?
					  AND f.user_id = ?
					  AND e.canonical_url_hash = ?
					  AND e.feed_id != ?
					  AND e.archived_at IS NULL
					  AND f.unsubscribed_at IS NULL
					  AND f.archived_at IS NULL
					  AND `+db.ExcludeVirtualFeedAliasSQL+`
					  AND replace(substr(e.created_at, 1, 19), 'T', ' ') >= ?
					LIMIT 1
				`, feed.ID, feed.UserID, feed.UserID, feed.UserID, canonHash, feed.ID, cutoffStr).Scan(&matchedID)
				if dupErr != nil && !errors.Is(dupErr, sql.ErrNoRows) {
					applog.L("fetcher").Warn("cross-feed dedup query failed", "feed_id", feed.ID, "user_id", feed.UserID, "error", applog.RedactError(dupErr))
					_ = tx.Rollback()
					continue
				}
				if matchedID > 0 {
					if _, uErr := tx.ExecContext(ctx, `
						UPDATE entries SET is_read = 1, read_updated_at = ?
						WHERE id = ? AND user_id = ?
					`, nowUTC, entryID, feed.UserID); uErr != nil {
						applog.L("fetcher").Warn("cross-feed dedup update failed", "feed_id", feed.ID, "user_id", feed.UserID, "entry_id", entryID, "error", applog.RedactError(uErr))
						_ = tx.Rollback()
						continue
					}
					dedupMatchedEntryID = matchedID
				}
			}
			if len(ruleRes.Tags) > 0 {
				if _, tErr := db.AttachTagsTx(ctx, tx, feed.UserID, entryID, ruleRes.Tags); tErr != nil {
					applog.L("fetcher").Warn("failed to attach ingest rule tags", "feed_id", feed.ID, "user_id", feed.UserID, "error", applog.RedactError(tErr))
					_ = tx.Rollback()
					continue
				}
			}
			if _, seqErr := db.TouchEntriesSyncSeqTx(ctx, tx, []int64{entryID}); seqErr != nil {
				_ = tx.Rollback()
				continue
			}
			if ftsErr := db.SyncEntryFTSTx(ctx, tx, entryID, title, summary, plain, ""); ftsErr != nil {
				_ = tx.Rollback()
				continue
			}
		}
		if cErr := tx.Commit(); cErr != nil {
			_ = tx.Rollback()
			continue
		}
		if affected > 0 {
			insertedCount++
			if dedupMatchedEntryID > 0 {
				dedupMarkedCount++
				applog.L("fetcher").Info("cross-feed duplicate marked read",
					"user_id", feed.UserID,
					"feed_id", feed.ID,
					"entry_id", entryID,
					"matched_entry_id", dedupMatchedEntryID,
				)
			}
			for _, rid := range ruleRes.MatchedRuleIDs {
				ruleHitCounts[rid]++
			}
			for _, wh := range ruleRes.Webhooks {
				pendingWebhooks = append(pendingWebhooks, pendingWebhookDelivery{
					target: wh,
					payload: WebhookEntryPayload{
						Event:       "entry.ingested",
						RuleName:    wh.RuleName,
						FeedTitle:   feed.Title,
						EntryID:     entryID,
						Title:       title,
						URL:         entryURL,
						Summary:     summary,
						Author:      author,
						PublishedAt: pub,
					},
				})
			}
			if finalArchived {
				// Auto-archived low-info entries skip auto-fulltext and background media localization.
				autoArchivedCount++
			} else {
				insertedIDs = append(insertedIDs, entryID)
				if ruleRes.PinMedia {
					pinnedMediaIDs = append(pinnedMediaIDs, entryID)
				}
				if feed.AutoFulltext && entryURL != "" {
					newFulltextQueue = append(newFulltextQueue, struct {
						id  int64
						url string
					}{id: entryID, url: entryURL})
				}
			}
		}
	}

	if len(ruleHitCounts) > 0 {
		if hErr := s.store.IncrementIngestRuleHits(ctx, feed.UserID, ruleHitCounts); hErr != nil {
			applog.L("fetcher").Warn("failed to increment ingest rule hits", "feed_id", feed.ID, "user_id", feed.UserID, "error", applog.RedactError(hErr))
		}
	}
	if autoArchivedCount > 0 || droppedByRuleCount > 0 {
		applog.L("fetcher").Info("applied ingest and archive rules during fetch",
			"feed_id", feed.ID,
			"user_id", feed.UserID,
			"inserted_count", insertedCount,
			"archived_count", autoArchivedCount,
			"dropped_count", droppedByRuleCount,
		)
	}
	if dedupMarkedCount > 0 {
		applog.L("fetcher").Info("applied cross-feed deduplication during fetch",
			"feed_id", feed.ID,
			"user_id", feed.UserID,
			"inserted_count", insertedCount,
			"dedup_marked_count", dedupMarkedCount,
		)
	}
	if len(pendingWebhooks) > 0 {
		s.DispatchWebhooksAsync(pendingWebhooks)
	}

	// Commit feed metadata (ETag / Last-Modified / next_fetch_at) only after all items are persisted.
	if _, err := s.store.DB.ExecContext(ctx, `
		UPDATE feeds
		SET etag = ?, last_modified = ?, site_url = ?, icon_url = ?, description = ?,
		    last_fetched_at = CURRENT_TIMESTAMP, next_fetch_at = ?, last_error = '', error_count = 0, updated_at = CURRENT_TIMESTAMP
		WHERE id = ?
	`, newETag, newLastMod, siteURL, iconURL, desc, nextNormal, feed.ID); err != nil {
		return insertedCount, err
	}

	rendererURL, rendererToken := s.effectiveRenderer(ctx)
	for _, job := range newFulltextQueue {
		if ctx.Err() != nil {
			break
		}
		_ = s.fetchAndSaveEntryFulltext(ctx, feed, allowedCookieHosts, usedProxyURL, globalProxy, rendererURL, rendererToken, job.id, job.url)
	}

	if s.media != nil {
		if len(insertedIDs) > 0 && s.store.GetSetting(ctx, "archive_all_media") != "false" {
			for _, entryID := range insertedIDs {
				s.enqueueMediaArchive(entryID, feed.UseProxy)
			}
		} else if len(pinnedMediaIDs) > 0 {
			for _, entryID := range pinnedMediaIDs {
				s.enqueueMediaArchive(entryID, feed.UseProxy)
			}
		}
	}

	return insertedCount, nil
}

func (s *Service) fetchAndSaveEntryFulltext(
	ctx context.Context,
	feed db.Feed,
	allowedCookieHosts []string,
	usedProxyURL, globalProxy, rendererURL, rendererToken string,
	entryID int64,
	entryURL string,
) bool {
	if strings.TrimSpace(entryURL) == "" {
		return false
	}
	ftOpts := readability.FetchOptions{
		ProxyURL:           usedProxyURL,
		AllowPrivate:       s.allowPrivate,
		UserAgent:          feed.UserAgent,
		Cookie:             feed.RequestCookie,
		AllowedCookieHosts: allowedCookieHosts,
		ScraperSelector:    feed.ScraperSelector,
	}
	ft, ftErr := readability.FetchAndExtractWithOptions(ctx, entryURL, ftOpts)
	if ftErr != nil && ftOpts.ProxyURL == "" && globalProxy != "" && ShouldRetryWithProxy(ftErr, 0) {
		applog.L("fetcher").Info("auto fulltext direct fetch failed, retrying via proxy",
			"feed_id", feed.ID,
			"entry_id", entryID,
			"host", applog.RedactURL(entryURL),
			"proxy_host", applog.RedactURL(globalProxy),
			"error", applog.RedactError(ftErr),
		)
		ftOpts.ProxyURL = globalProxy
		ft, ftErr = readability.FetchAndExtractWithOptions(ctx, entryURL, ftOpts)
	}
	if ftErr != nil && rendererURL != "" {
		applog.L("fetcher").Info("auto fulltext http fetch failed, falling back to renderer",
			"feed_id", feed.ID,
			"entry_id", entryID,
			"host", applog.RedactURL(entryURL),
			"renderer_host", applog.RedactURL(rendererURL),
			"error", applog.RedactError(ftErr),
		)
		ft, ftErr = readability.FetchViaRenderer(ctx, rendererURL, rendererToken, entryURL, ftOpts)
	}
	if ftErr != nil || ft == nil {
		if ftErr != nil {
			applog.L("fetcher").Warn("auto fulltext extraction failed",
				"feed_id", feed.ID,
				"entry_id", entryID,
				"host", applog.RedactURL(entryURL),
				"error", applog.RedactError(ftErr),
			)
		}
		return false
	}
	ftTx, txErr := s.store.DB.BeginTx(ctx, nil)
	if txErr != nil {
		return false
	}
	if _, upErr := ftTx.ExecContext(ctx, `
		UPDATE entries SET fulltext_html = ?, has_fulltext = 1 WHERE id = ? AND user_id = ?
	`, ft.ContentHTML, entryID, feed.UserID); upErr != nil {
		_ = ftTx.Rollback()
		return false
	}
	if _, seqErr := db.TouchEntriesSyncSeqTx(ctx, ftTx, []int64{entryID}); seqErr != nil {
		_ = ftTx.Rollback()
		return false
	}
	var eTitle, eSummary, eContentHTML string
	if qErr := ftTx.QueryRowContext(ctx,
		`SELECT title, summary, content_html FROM entries WHERE id = ? AND user_id = ?`,
		entryID, feed.UserID,
	).Scan(&eTitle, &eSummary, &eContentHTML); qErr != nil {
		_ = ftTx.Rollback()
		return false
	}
	if ftsErr := db.SyncEntryFTSTx(ctx, ftTx, entryID, eTitle, eSummary, readability.ExtractPlainText(eContentHTML), ft.PlainText); ftsErr != nil {
		_ = ftTx.Rollback()
		return false
	}
	if ftTx.Commit() != nil {
		_ = ftTx.Rollback()
		return false
	}
	return true
}

// BackfillFeedEntriesFulltext extracts and persists readable fulltext for up to a list of entries belonging to feedID using bounded concurrency.
func (s *Service) BackfillFeedEntriesFulltext(ctx context.Context, userID, feedID int64, entryIDs []int64) (succeeded, failed int) {
	return s.BackfillFeedEntriesFulltextWithProgress(ctx, userID, feedID, entryIDs, nil)
}

// BackfillFeedEntriesFulltextWithProgress extracts readable fulltext for entryIDs and invokes onItemDone after each entry.
func (s *Service) BackfillFeedEntriesFulltextWithProgress(
	ctx context.Context,
	userID, feedID int64,
	entryIDs []int64,
	onItemDone func(entryID int64, ok bool),
) (succeeded, failed int) {
	if len(entryIDs) == 0 {
		return 0, 0
	}
	var feed db.Feed
	var useProxy int
	if err := s.store.DB.QueryRowContext(ctx, `
		SELECT id, user_id, feed_url, site_url, use_proxy, scraper_selector, user_agent, request_cookie
		FROM feeds WHERE id = ? AND user_id = ?
	`, feedID, userID).Scan(
		&feed.ID, &feed.UserID, &feed.FeedURL, &feed.SiteURL, &useProxy,
		&feed.ScraperSelector, &feed.UserAgent, &feed.RequestCookie,
	); err != nil {
		return 0, len(entryIDs)
	}
	feed.UseProxy = useProxy != 0

	usedProxyURL, globalProxy := s.resolveProxy(ctx, feed.UseProxy)
	allowedCookieHosts := BuildAllowedCookieHosts(feed.FeedURL, feed.SiteURL)
	rendererURL, rendererToken := s.effectiveRenderer(ctx)
	archiveMedia := s.media != nil && s.store.GetSetting(ctx, "archive_all_media") != "false"

	ch := make(chan int64, len(entryIDs))
	for _, id := range entryIDs {
		ch <- id
	}
	close(ch)

	const workers = 2
	var mu sync.Mutex
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for entryID := range ch {
				if ctx.Err() != nil {
					return
				}
				var entryURL string
				var hasFT int
				qErr := s.store.DB.QueryRowContext(ctx, `
					SELECT url, has_fulltext FROM entries WHERE id = ? AND user_id = ? AND feed_id = ?
				`, entryID, userID, feedID).Scan(&entryURL, &hasFT)
				if qErr != nil {
					if ctx.Err() == nil {
						applog.L("fetcher").Warn("backfill fulltext lookup failed", "feed_id", feedID, "entry_id", entryID, "error", applog.RedactError(qErr))
						mu.Lock()
						failed++
						mu.Unlock()
						if onItemDone != nil {
							onItemDone(entryID, false)
						}
					}
					continue
				}
				if hasFT != 0 || strings.TrimSpace(entryURL) == "" {
					if onItemDone != nil {
						onItemDone(entryID, false)
					}
					continue
				}
				ok := func() (success bool) {
					defer func() {
						if rec := recover(); rec != nil {
							applog.L("fetcher").Error("backfill fulltext worker panic recovered", "feed_id", feedID, "entry_id", entryID, "panic", fmt.Sprint(rec))
							success = false
						}
					}()
					return s.fetchAndSaveEntryFulltext(ctx, feed, allowedCookieHosts, usedProxyURL, globalProxy, rendererURL, rendererToken, entryID, entryURL)
				}()
				mu.Lock()
				if ok {
					succeeded++
				} else {
					failed++
				}
				mu.Unlock()
				if onItemDone != nil {
					onItemDone(entryID, ok)
				}
				if ok && archiveMedia {
					s.enqueueMediaArchive(entryID, feed.UseProxy)
				}
				select {
				case <-ctx.Done():
					return
				case <-time.After(150 * time.Millisecond):
				}
			}
		}()
	}
	wg.Wait()
	return succeeded, failed
}

func (s *Service) recordFeedError(ctx context.Context, feedID int64, feedURL string, intervalMin, errorCount int, err error, retryAfter string, usedProxy bool) {
	backoff := computeBackoffDuration(intervalMin, errorCount, retryAfter)
	nextFetch := time.Now().UTC().Add(backoff)
	_, _ = s.store.DB.ExecContext(ctx, `
		UPDATE feeds
		SET last_fetched_at = CURRENT_TIMESTAMP, next_fetch_at = ?, last_error = ?, error_count = error_count + 1, updated_at = CURRENT_TIMESTAMP
		WHERE id = ?
	`, nextFetch, err.Error(), feedID)
	applog.L("fetcher").Warn("feed fetch failed",
		"feed_id", feedID,
		"host", applog.RedactURL(feedURL),
		"error", applog.RedactError(err),
		"error_count", errorCount+1,
		"backoff_min", int(backoff.Minutes()),
		"used_proxy", usedProxy,
	)
}

func extractAuthor(item *gofeed.Item) string {
	if item.Author != nil && strings.TrimSpace(item.Author.Name) != "" {
		return strings.TrimSpace(item.Author.Name)
	}
	if len(item.Authors) > 0 && item.Authors[0] != nil {
		return strings.TrimSpace(item.Authors[0].Name)
	}
	return ""
}

func extractThumbnail(item *gofeed.Item, cleanContent string) string {
	if item.Image != nil && strings.TrimSpace(item.Image.URL) != "" {
		return strings.TrimSpace(item.Image.URL)
	}
	for _, enc := range item.Enclosures {
		if strings.HasPrefix(strings.ToLower(enc.Type), "image/") && strings.TrimSpace(enc.URL) != "" {
			return strings.TrimSpace(enc.URL)
		}
	}
	doc, err := html.Parse(strings.NewReader(cleanContent))
	if err != nil {
		return ""
	}
	var found string
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if found != "" {
			return
		}
		if n.Type == html.ElementNode && n.Data == "img" {
			for _, a := range n.Attr {
				if a.Key == "src" && (strings.HasPrefix(a.Val, "http://") || strings.HasPrefix(a.Val, "https://")) {
					found = strings.TrimSpace(a.Val)
					return
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	return found
}

func enclosurePathExt(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return ""
	}
	return strings.ToLower(path.Ext(u.Path))
}

func isAudioEnclosure(enc *gofeed.Enclosure) bool {
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(enc.Type)), "audio/") {
		return true
	}
	switch enclosurePathExt(enc.URL) {
	case ".mp3", ".m4a", ".aac", ".ogg", ".opus", ".wav", ".flac":
		return true
	default:
		return false
	}
}

func isVideoEnclosure(enc *gofeed.Enclosure) bool {
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(enc.Type)), "video/") {
		return true
	}
	switch enclosurePathExt(enc.URL) {
	case ".mp4", ".m4v", ".webm", ".mov":
		return true
	default:
		return false
	}
}

func extractEnclosure(item *gofeed.Item) (string, string, int64) {
	var bestVideo, bestFallback *gofeed.Enclosure
	for _, enc := range item.Enclosures {
		if enc == nil || strings.TrimSpace(enc.URL) == "" {
			continue
		}
		if isAudioEnclosure(enc) {
			length, _ := strconv.ParseInt(strings.TrimSpace(enc.Length), 10, 64)
			return strings.TrimSpace(enc.URL), strings.TrimSpace(enc.Type), length
		}
		if bestVideo == nil && isVideoEnclosure(enc) {
			bestVideo = enc
		}
		if bestFallback == nil {
			bestFallback = enc
		}
	}
	chosen := bestVideo
	if chosen == nil {
		chosen = bestFallback
	}
	if chosen == nil {
		return "", "", 0
	}
	length, _ := strconv.ParseInt(strings.TrimSpace(chosen.Length), 10, 64)
	return strings.TrimSpace(chosen.URL), strings.TrimSpace(chosen.Type), length
}

func buildSummary(rawDesc, plainContent string) string {
	text := readability.ExtractPlainText(rawDesc)
	if text == "" {
		text = plainContent
	}
	runes := []rune(text)
	if len(runes) > 320 {
		return string(runes[:320]) + "…"
	}
	return text
}

func fallbackStr(v, fb string) string {
	if strings.TrimSpace(v) == "" {
		return fb
	}
	return v
}

func resolveLink(baseRaw, relRaw string) string {
	rel := strings.TrimSpace(relRaw)
	if rel == "" {
		return ""
	}
	base, err := url.Parse(baseRaw)
	if err != nil {
		return rel
	}
	ref, err := url.Parse(rel)
	if err != nil {
		return rel
	}
	return base.ResolveReference(ref).String()
}

func resolveHTMLRelativeURLs(rawHTML, baseRaw string) string {
	if strings.TrimSpace(rawHTML) == "" || strings.TrimSpace(baseRaw) == "" {
		return rawHTML
	}
	base, err := url.Parse(baseRaw)
	if err != nil {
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
			switch strings.ToLower(n.Data) {
			case "img", "source":
				for i := range n.Attr {
					if n.Attr[i].Key == "src" {
						rawVal := strings.TrimSpace(n.Attr[i].Val)
						// Leave empty src untouched so readability.NormalizeImages can promote data-src instead of turning it into the article URL.
						if rawVal == "" {
							continue
						}
						if ref, err := url.Parse(rawVal); err == nil && !ref.IsAbs() {
							n.Attr[i].Val = base.ResolveReference(ref).String()
							changed = true
						}
					}
				}
			case "video":
				for i := range n.Attr {
					if strings.EqualFold(n.Attr[i].Key, "poster") {
						rawVal := strings.TrimSpace(n.Attr[i].Val)
						if rawVal == "" {
							continue
						}
						if ref, err := url.Parse(rawVal); err == nil && !ref.IsAbs() {
							n.Attr[i].Val = base.ResolveReference(ref).String()
							changed = true
						}
					}
				}
			case "a":
				for i := range n.Attr {
					if n.Attr[i].Key == "href" {
						rawVal := strings.TrimSpace(n.Attr[i].Val)
						// Keep fragment-only anchors intact so in-page footnotes and TOC links scroll locally.
						if rawVal == "" || strings.HasPrefix(rawVal, "#") {
							continue
						}
						if ref, err := url.Parse(rawVal); err == nil && !ref.IsAbs() {
							n.Attr[i].Val = base.ResolveReference(ref).String()
							changed = true
						}
					}
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	if !changed {
		return rawHTML
	}
	var buf bytes.Buffer
	var renderBody func(*html.Node)
	renderBody = func(n *html.Node) {
		if n.Type == html.ElementNode && n.Data == "body" {
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				_ = html.Render(&buf, c)
			}
			return
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			renderBody(c)
		}
	}
	renderBody(doc)
	if buf.Len() > 0 {
		return buf.String()
	}
	return rawHTML
}
