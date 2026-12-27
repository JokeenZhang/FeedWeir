package api

import (
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/feedweir/feedweir/internal/applog"
	"github.com/feedweir/feedweir/internal/db"
	"github.com/feedweir/feedweir/internal/fetcher"
	"github.com/feedweir/feedweir/internal/httputil"
	"github.com/feedweir/feedweir/internal/readability"
)

const (
	maxClipTags         = 20
	maxClipTagNameRunes = 40
	maxClipTitleRunes   = 300
	clipSummaryRunes    = 220
)

func normalizeClipTags(raw []string) []string {
	if len(raw) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(raw))
	out := make([]string, 0, len(raw))
	for _, t := range raw {
		name := strings.TrimSpace(t)
		if name == "" {
			continue
		}
		if utf8.RuneCountInString(name) > maxClipTagNameRunes {
			name = string([]rune(name)[:maxClipTagNameRunes])
		}
		key := strings.ToLower(name)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, name)
		if len(out) >= maxClipTags {
			break
		}
	}
	return out
}

func buildClipSummary(plainText string) string {
	collapsed := strings.Join(strings.Fields(plainText), " ")
	if utf8.RuneCountInString(collapsed) <= clipSummaryRunes {
		return collapsed
	}
	return string([]rune(collapsed)[:clipSummaryRunes]) + "…"
}

func formatClipFetchError(err error) string {
	var upErr *readability.UpstreamStatusError
	if errors.As(err, &upErr) {
		return formatFulltextError(err, "")
	}
	switch {
	case errors.Is(err, httputil.ErrBlockedHost):
		return "链接地址不被允许（已拦截内网或非法地址）"
	case errors.Is(err, readability.ErrNonHTMLResponse):
		return "目标链接不是 HTML 网页，无法提取正文"
	case errors.Is(err, readability.ErrEmptyContent):
		return "未能从该网页提取到有效正文"
	default:
		return "抓取网页正文失败，请稍后重试或检查代理配置"
	}
}

func (s *Server) handleClipArticle(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	var body struct {
		URL          string   `json:"url"`
		Title        string   `json:"title"`
		Tags         []string `json:"tags"`
		UseProxy     bool     `json:"use_proxy"`
		ForceRefresh bool     `json:"force_refresh"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	normalizedURL, err := db.NormalizeClipURL(body.URL)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "请输入有效的 http/https 网页链接")
		return
	}
	if isNonArticleSearchURL(normalizedURL) {
		writeErr(w, http.StatusUnprocessableEntity, "该链接为搜索跳转页，无法直接剪藏正文")
		return
	}

	proxyURL, fallbackProxy := s.resolveRequestProxy(r.Context(), body.UseProxy)
	// Reject private/loopback URLs upfront unless ALLOW_PRIVATE_FEEDS is explicitly enabled.
	if proxyURL != "" || fallbackProxy != "" {
		if _, vErr := httputil.ValidateURLForProxy(normalizedURL, s.cfg.AllowPrivateFeeds); vErr != nil {
			writeErr(w, http.StatusBadRequest, "链接地址不被允许（已拦截内网或非法地址）")
			return
		}
	} else {
		if _, vErr := httputil.ValidateURL(normalizedURL, s.cfg.AllowPrivateFeeds); vErr != nil {
			writeErr(w, http.StatusBadRequest, "链接地址不被允许（已拦截内网或非法地址）")
			return
		}
	}

	tags := normalizeClipTags(body.Tags)
	titleOverride := strings.TrimSpace(body.Title)
	if utf8.RuneCountInString(titleOverride) > maxClipTitleRunes {
		titleOverride = string([]rune(titleOverride)[:maxClipTitleRunes])
	}

	feedID, err := s.clips.EnsureFeed(r.Context(), user.ID)
	if err != nil {
		applog.L("api").Error("ensure clipper feed failed",
			"req_id", applog.RequestID(r.Context()),
			"user_id", user.ID,
			"error", applog.RedactError(err),
		)
		writeErr(w, http.StatusInternalServerError, "初始化网页剪藏目录失败")
		return
	}

	existingID, alreadyExists, err := s.clips.FindExisting(r.Context(), user.ID, feedID, normalizedURL)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "查询既有剪藏记录失败")
		return
	}

	// Short-circuit duplicate URL clips while ensuring protection flags and requested tags are applied.
	if alreadyExists && !body.ForceRefresh {
		entry, pErr := s.clips.ProtectDuplicate(r.Context(), user.ID, existingID, tags, time.Now().UTC())
		if pErr != nil {
			applog.L("api").Error("clip duplicate protect failed", "req_id", applog.RequestID(r.Context()), "user_id", user.ID, "error", applog.RedactError(pErr))
			writeErr(w, http.StatusInternalServerError, "更新剪藏记录失败")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"entry":     entry,
			"duplicate": true,
		})
		return
	}

	opts := readability.FetchOptions{
		ProxyURL:     proxyURL,
		AllowPrivate: s.cfg.AllowPrivateFeeds,
	}
	res, fetchErr := readability.FetchAndExtractWithOptions(r.Context(), normalizedURL, opts)
	if fetchErr != nil && opts.ProxyURL == "" && fallbackProxy != "" && fetcher.ShouldRetryWithProxy(fetchErr, 0) {
		applog.L("api").Info("clip direct fetch failed, retrying via proxy",
			"req_id", applog.RequestID(r.Context()),
			"user_id", user.ID,
			"host", applog.RedactURL(normalizedURL),
			"proxy_host", applog.RedactURL(fallbackProxy),
			"error", applog.RedactError(fetchErr),
		)
		opts.ProxyURL = fallbackProxy
		res, fetchErr = readability.FetchAndExtractWithOptions(r.Context(), normalizedURL, opts)
	}
	var rendererErr error
	if fetchErr != nil {
		if rendererURL, rendererToken := s.effectiveRenderer(r.Context()); rendererURL != "" {
			applog.L("api").Info("clip http fetch failed, falling back to renderer",
				"req_id", applog.RequestID(r.Context()),
				"user_id", user.ID,
				"host", applog.RedactURL(normalizedURL),
				"renderer_host", applog.RedactURL(rendererURL),
				"error", applog.RedactError(fetchErr),
			)
			if rRes, rErr := readability.FetchViaRenderer(r.Context(), rendererURL, rendererToken, normalizedURL, opts); rErr == nil {
				res, fetchErr = rRes, nil
			} else {
				rendererErr = rErr
			}
		}
	}
	if fetchErr != nil {
		warnAttrs := []any{
			"req_id", applog.RequestID(r.Context()),
			"user_id", user.ID,
			"host", applog.RedactURL(normalizedURL),
			"error", applog.RedactError(fetchErr),
		}
		if rendererErr != nil {
			warnAttrs = append(warnAttrs, "renderer_error", applog.RedactError(rendererErr))
		}
		applog.L("api").Warn("web clip extraction failed", warnAttrs...)
		status := http.StatusBadGateway
		if errors.Is(fetchErr, httputil.ErrBlockedHost) {
			status = http.StatusBadRequest
		}
		writeErr(w, status, formatClipFetchError(fetchErr))
		return
	}

	finalTitle := titleOverride
	if finalTitle == "" {
		finalTitle = strings.TrimSpace(res.Title)
	}
	if finalTitle == "" {
		finalTitle = normalizedURL
	}
	if utf8.RuneCountInString(finalTitle) > maxClipTitleRunes {
		finalTitle = string([]rune(finalTitle)[:maxClipTitleRunes])
	}
	summary := buildClipSummary(res.PlainText)
	thumb := httputil.SafeExternalURL(res.ImageURL)
	now := time.Now().UTC()

	entry, concurrentDup, err := s.clips.Upsert(r.Context(), db.ClipUpsertParams{
		UserID:        user.ID,
		FeedID:        feedID,
		ExistingID:    existingID,
		AlreadyExists: alreadyExists,
		NormalizedURL: normalizedURL,
		Title:         finalTitle,
		Summary:       summary,
		ContentHTML:   res.ContentHTML,
		PlainText:     res.PlainText,
		ThumbnailURL:  thumb,
		Tags:          tags,
		Now:           now,
	})
	if err != nil {
		applog.L("api").Error("clip upsert failed", "req_id", applog.RequestID(r.Context()), "user_id", user.ID, "error", applog.RedactError(err))
		writeErr(w, http.StatusInternalServerError, "保存剪藏文章失败")
		return
	}
	if concurrentDup {
		writeJSON(w, http.StatusOK, map[string]any{
			"entry":     entry,
			"duplicate": true,
		})
		return
	}
	if entry == nil {
		writeErr(w, http.StatusInternalServerError, "读取已剪藏文章失败")
		return
	}
	entryID := entry.ID

	// Localize article images immediately since clipped articles are permanently protected.
	s.triggerArchiveMediaAsync(entryID, true)
	s.triggerSiYuanSyncAsync(user.ID, entryID, "read_later", "")

	applog.L("api").Info("web article clipped",
		"req_id", applog.RequestID(r.Context()),
		"user_id", user.ID,
		"entry_id", entryID,
		"refreshed", alreadyExists,
		"host", applog.RedactURL(normalizedURL),
		"tag_count", len(tags),
	)

	status := http.StatusCreated
	if alreadyExists {
		status = http.StatusOK
	}
	writeJSON(w, status, map[string]any{
		"entry":     entry,
		"duplicate": false,
	})
}
