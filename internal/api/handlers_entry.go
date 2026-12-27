package api

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/feedweir/feedweir/internal/applog"
	"github.com/feedweir/feedweir/internal/db"
	"github.com/feedweir/feedweir/internal/exporter"
	"github.com/feedweir/feedweir/internal/fetcher"
	"github.com/feedweir/feedweir/internal/httputil"
	"github.com/feedweir/feedweir/internal/integrations"
	"github.com/feedweir/feedweir/internal/readability"
	"github.com/feedweir/feedweir/internal/service"
)

func (s *Server) handleListEntries(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	scope := q.Get("scope")
	if scope == "" {
		scope = "all"
	}
	targetID, _ := strconv.ParseInt(q.Get("target_id"), 10, 64)
	onlyUnread := q.Get("only_unread") == "true" || q.Get("only_unread") == "1"
	includeArchived := q.Get("include_archived") == "true" || q.Get("include_archived") == "1"
	archivedOnly := q.Get("archived_only") == "true" || q.Get("archived_only") == "1"
	sortAsc := q.Get("sort_asc") == "true" || q.Get("sort_asc") == "1"
	omitContent := q.Get("omit_content") == "true" || q.Get("omit_content") == "1"
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))
	var since *time.Time
	if rawSince := strings.TrimSpace(q.Get("since")); rawSince != "" {
		parsedSince, pErr := time.Parse(time.RFC3339, rawSince)
		if pErr != nil {
			writeErr(w, http.StatusBadRequest, "invalid since timestamp")
			return
		}
		sinceUTC := parsedSince.UTC()
		since = &sinceUTC
	}

	entries, total, err := s.store.ListEntries(r.Context(), db.EntryFilter{
		UserID:          user.ID,
		Scope:           scope,
		TargetID:        targetID,
		OnlyUnread:      onlyUnread,
		IncludeArchived: includeArchived,
		ArchivedOnly:    archivedOnly,
		SortAsc:         sortAsc,
		OmitContent:     omitContent,
		Since:           since,
		Query:           q.Get("q"),
		Limit:           limit,
		Offset:          offset,
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if entries == nil {
		entries = []db.Entry{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"entries": entries,
		"total":   total,
	})
}

func (s *Server) resolveEntryIDParam(r *http.Request, userID int64) (int64, int, string) {
	rawID := strings.TrimSpace(r.PathValue("id"))
	// Cross-type feed public_id must return 404 per client-api-compatibility contract §5.
	if db.IsPublicIDFormat(db.PublicIDKindFeed, rawID) {
		return 0, http.StatusNotFound, "entry not found"
	}
	if db.IsPublicIDFormat(db.PublicIDKindEntry, rawID) {
		decoded, decOK := s.store.DecodeEntryPublicID(r.Context(), userID, rawID)
		if !decOK {
			return 0, http.StatusNotFound, "entry not found"
		}
		return decoded, 0, ""
	}
	parsed, err := parseIDParam(r, "id")
	if err != nil || parsed <= 0 {
		return 0, http.StatusBadRequest, "invalid entry id"
	}
	return parsed, 0, ""
}

func (s *Server) handleGetEntry(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	id, errStatus, errMsg := s.resolveEntryIDParam(r, user.ID)
	if errStatus != 0 {
		writeErr(w, errStatus, errMsg)
		return
	}
	entry, err := s.store.GetEntryForUser(r.Context(), user.ID, id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if entry == nil {
		writeErr(w, http.StatusNotFound, "entry not found")
		return
	}
	writeJSON(w, http.StatusOK, entry)
}

func (s *Server) handleExportEntryMarkdown(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	id, errStatus, errMsg := s.resolveEntryIDParam(r, user.ID)
	if errStatus != 0 {
		writeErr(w, errStatus, errMsg)
		return
	}
	q := r.URL.Query()
	rawMode := strings.ToLower(strings.TrimSpace(q.Get("mode")))
	var renderMode exporter.MarkdownRenderMode
	switch rawMode {
	case "", "full":
		renderMode = exporter.MarkdownModeFull
	case "highlights":
		renderMode = exporter.MarkdownModeHighlights
	default:
		writeErr(w, http.StatusBadRequest, "invalid mode")
		return
	}
	rawDownload := strings.ToLower(strings.TrimSpace(q.Get("download")))
	isDownload := rawDownload == "1" || rawDownload == "true"

	ctx := r.Context()
	entry, err := s.store.GetEntryForUser(ctx, user.ID, id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if entry == nil {
		writeErr(w, http.StatusNotFound, "entry not found")
		return
	}
	anns, err := s.store.ListEntryAnnotations(ctx, user.ID, id)
	if err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		anns = nil
	}

	archiveExp := s.archiveExporter
	if archiveExp == nil {
		archiveExp = integrations.NewDefaultArchiveExporter()
	}
	md := archiveExp.RenderEntryMarkdown(*entry, anns, exporter.MarkdownOptions{
		AssetMode: exporter.AssetModePortableStrip,
		Mode:      renderMode,
		UseUTC:    true,
	})
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if isDownload {
		asciiFallback := fmt.Sprintf("feedweir-entry-%d.md", id)
		if renderMode == exporter.MarkdownModeHighlights {
			asciiFallback = fmt.Sprintf("feedweir-entry-%d-highlights.md", id)
		}
		w.Header().Set("Content-Disposition", exporter.FormatAttachmentDisposition(asciiFallback, entry.Title))
	}
	applog.L("api").Info("entry markdown exported",
		"req_id", applog.RequestID(ctx),
		"user_id", user.ID,
		"entry_id", id,
		"mode", string(renderMode),
		"download", isDownload,
		"bytes", len(md),
	)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(md))
}

func (s *Server) handleUpdateEntry(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	id, err := parseIDParam(r, "id")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid entry id")
		return
	}
	var body struct {
		IsRead      *bool `json:"is_read"`
		IsReadLater *bool `json:"is_read_later"`
		IsArchived  *bool `json:"is_archived"`
		Opened      *bool `json:"opened"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	entry, err := s.entries.UpdateState(r.Context(), user.ID, id, db.EntryStateUpdate{
		IsRead:      body.IsRead,
		IsReadLater: body.IsReadLater,
		IsArchived:  body.IsArchived,
		Opened:      body.Opened,
	})
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	if body.IsReadLater != nil && *body.IsReadLater && s.store.GetSetting(r.Context(), "archive_media_on_save") == "true" {
		s.triggerArchiveMediaAsync(id, false)
	}
	if body.IsReadLater != nil && *body.IsReadLater {
		s.triggerSiYuanSyncAsync(user.ID, id, "read_later", "")
	}
	writeJSON(w, http.StatusOK, entry)
}

const maxMarkReadUndoIDs = db.MaxMarkReadUndoIDs

func isValidMarkReadScope(scope string) bool {
	switch scope {
	case "", "all", "today", "pinned", "archived", "read_later", "feed", "folder", "tag", "history":
		return true
	default:
		return false
	}
}

func scopeRequiresTargetID(scope string) bool {
	return scope == "feed" || scope == "folder" || scope == "tag"
}

func parseStrictRFC3339UTC(raw string) (time.Time, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return time.Time{}, errors.New("empty timestamp")
	}
	if parsed, err := time.Parse(time.RFC3339Nano, trimmed); err == nil {
		return parsed.UTC(), nil
	}
	parsed, err := time.Parse(time.RFC3339, trimmed)
	if err != nil {
		return time.Time{}, err
	}
	return parsed.UTC(), nil
}

func (s *Server) handleMarkRead(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	var body struct {
		EntryIDs        []int64 `json:"entry_ids"`
		Scope           string  `json:"scope"`
		TargetID        int64   `json:"target_id"`
		Before          string  `json:"before"`
		PublishedBefore string  `json:"published_before"`
		Since           string  `json:"since"`
		Query           string  `json:"q"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	nowUTC := time.Now().UTC()
	var opts db.MarkReadOptions
	opts.Query = body.Query
	opts.CollectUndoIDs = true

	if rawBefore := strings.TrimSpace(body.Before); rawBefore != "" {
		clamped, err := parseClampedRFC3339(rawBefore, nowUTC)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "invalid before timestamp")
			return
		}
		opts.Before = &clamped
	}
	rawPubBefore := strings.TrimSpace(body.PublishedBefore)
	rawSince := strings.TrimSpace(body.Since)
	if rawPubBefore != "" {
		if len(body.EntryIDs) > 0 {
			writeErr(w, http.StatusBadRequest, "published_before cannot be combined with entry_ids")
			return
		}
		if body.Scope == "today" || rawSince != "" {
			writeErr(w, http.StatusBadRequest, "published_before cannot be combined with today scope or since")
			return
		}
		parsedPubBefore, err := parseStrictRFC3339UTC(rawPubBefore)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "invalid published_before timestamp")
			return
		}
		if parsedPubBefore.After(nowUTC.Add(5 * time.Minute)) {
			writeErr(w, http.StatusBadRequest, "published_before cannot be in the far future")
			return
		}
		opts.PublishedBefore = &parsedPubBefore
	}
	if rawSince != "" {
		parsedSince, err := parseStrictRFC3339UTC(rawSince)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "invalid since timestamp")
			return
		}
		opts.Since = &parsedSince
	}
	// Validate scope and target_id only for scope-based requests to preserve legacy entry_ids calls.
	if len(body.EntryIDs) == 0 {
		if !isValidMarkReadScope(body.Scope) {
			writeErr(w, http.StatusBadRequest, "invalid scope")
			return
		}
		if scopeRequiresTargetID(body.Scope) && body.TargetID <= 0 {
			writeErr(w, http.StatusBadRequest, "target_id is required for scope")
			return
		}
	}

	res, err := s.entries.MarkRead(r.Context(), user.ID, body.EntryIDs, body.Scope, body.TargetID, opts)
	if err != nil {
		applog.L("api").Error("mark read transaction failed",
			"req_id", applog.RequestID(r.Context()),
			"user_id", user.ID,
			"scope", body.Scope,
			"target_id", body.TargetID,
			"has_published_before", opts.PublishedBefore != nil,
			"has_query", strings.TrimSpace(opts.Query) != "",
			"err", err,
		)
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}

	undoable := res.MarkedCount > 0 && res.MarkedCount <= db.MaxMarkReadUndoIDs
	serverTime := res.MaxWrittenTS
	if serverTime.IsZero() {
		serverTime = nowUTC
	}
	applog.L("api").Info("entries marked read",
		"req_id", applog.RequestID(r.Context()),
		"user_id", user.ID,
		"scope", body.Scope,
		"target_id", body.TargetID,
		"has_published_before", opts.PublishedBefore != nil,
		"has_query", strings.TrimSpace(opts.Query) != "",
		"marked_count", res.MarkedCount,
		"undoable", undoable,
	)

	resp := map[string]any{
		"ok":           true,
		"marked_count": res.MarkedCount,
		"undoable":     undoable,
		"server_time":  serverTime.UTC().Format(time.RFC3339Nano),
	}
	if undoable {
		resp["marked_entry_ids"] = res.MarkedEntryIDs
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleMarkUnread(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	var body struct {
		EntryIDs []int64 `json:"entry_ids"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	nowUTC := time.Now().UTC()
	ctx := r.Context()
	restoredCount, maxWrittenTS, err := s.entries.MarkUnread(ctx, user.ID, body.EntryIDs, nowUTC)
	if err != nil {
		if !errors.Is(err, service.ErrInvalidInput) {
			applog.L("api").Error("mark unread failed",
				"req_id", applog.RequestID(ctx),
				"user_id", user.ID,
				"requested_count", len(body.EntryIDs),
				"err", err,
			)
		}
		writeServiceErr(w, err)
		return
	}

	applog.L("api").Info("entries marked unread",
		"req_id", applog.RequestID(ctx),
		"user_id", user.ID,
		"requested_count", len(body.EntryIDs),
		"restored_count", restoredCount,
	)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":             true,
		"restored_count": restoredCount,
		"server_time":    maxWrittenTS.UTC().Format(time.RFC3339Nano),
	})
}

func (s *Server) handleFetchFulltext(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	id, err := parseIDParam(r, "id")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid entry id")
		return
	}
	entry, err := s.store.GetEntryForUser(r.Context(), user.ID, id)
	if err != nil || entry == nil {
		writeErr(w, http.StatusNotFound, "entry not found")
		return
	}
	force := r.URL.Query().Get("force") == "true"
	if entry.HasFulltext && strings.TrimSpace(entry.FulltextHTML) != "" && !force {
		writeJSON(w, http.StatusOK, entry)
		return
	}
	if strings.TrimSpace(entry.URL) == "" {
		writeErr(w, http.StatusBadRequest, "该文章没有原文链接")
		return
	}
	if isNonArticleSearchURL(entry.URL) {
		if len([]rune(readability.ExtractPlainText(entry.ContentHTML))) >= 120 {
			writeErr(w, http.StatusUnprocessableEntity, "当前订阅源已包含完整正文，原文链接为搜狗搜索页无需抓取")
		} else {
			writeErr(w, http.StatusUnprocessableEntity, "原文链接为搜索跳转页，无法直接抓取网页全文，请切换至「网页」模式查看")
		}
		return
	}

	fp := s.feeds.GetFetchParams(r.Context(), user.ID, entry.FeedID)
	proxyURL, fallbackProxy := s.resolveRequestProxy(r.Context(), fp.UseProxy)
	opts := readability.FetchOptions{
		ProxyURL:           proxyURL,
		AllowPrivate:       s.cfg.AllowPrivateFeeds,
		UserAgent:          fp.UserAgent,
		Cookie:             fp.RequestCookie,
		AllowedCookieHosts: fetcher.BuildAllowedCookieHosts(fp.FeedURL, fp.SiteURL),
		ScraperSelector:    fp.ScraperSelector,
	}

	res, err := readability.FetchAndExtractWithOptions(r.Context(), entry.URL, opts)
	if err != nil && opts.ProxyURL == "" {
		if fallbackProxy != "" && fetcher.ShouldRetryWithProxy(err, 0) {
			applog.L("api").Info("fulltext direct fetch failed, retrying via proxy",
				"req_id", applog.RequestID(r.Context()),
				"entry_id", entry.ID,
				"feed_id", entry.FeedID,
				"host", applog.RedactURL(entry.URL),
				"proxy_host", applog.RedactURL(fallbackProxy),
				"error", applog.RedactError(err),
			)
			opts.ProxyURL = fallbackProxy
			res, err = readability.FetchAndExtractWithOptions(r.Context(), entry.URL, opts)
		}
	}
	var rendererErr error
	if err != nil {
		if rendererURL, rendererToken := s.effectiveRenderer(r.Context()); rendererURL != "" {
			applog.L("api").Info("fulltext http fetch failed, falling back to renderer",
				"req_id", applog.RequestID(r.Context()),
				"entry_id", entry.ID,
				"feed_id", entry.FeedID,
				"host", applog.RedactURL(entry.URL),
				"renderer_host", applog.RedactURL(rendererURL),
				"error", applog.RedactError(err),
			)
			if rRes, rErr := readability.FetchViaRenderer(r.Context(), rendererURL, rendererToken, entry.URL, opts); rErr == nil {
				res, err = rRes, nil
			} else {
				rendererErr = rErr
			}
		}
	}
	if err != nil {
		warnAttrs := []any{
			"req_id", applog.RequestID(r.Context()),
			"entry_id", entry.ID,
			"feed_id", entry.FeedID,
			"host", applog.RedactURL(entry.URL),
			"error", applog.RedactError(err),
		}
		if rendererErr != nil {
			warnAttrs = append(warnAttrs, "renderer_error", applog.RedactError(rendererErr))
		}
		applog.L("api").Warn("fulltext extraction failed", warnAttrs...)
		writeErr(w, http.StatusBadGateway, formatFulltextError(err, entry.ContentHTML))
		return
	}

	updated, err := s.entries.SaveFulltext(r.Context(), user.ID, id, res.ContentHTML, res.PlainText)
	if err != nil {
		writeServiceErr(w, err)
		return
	}

	if s.store.GetSetting(r.Context(), "archive_all_media") != "false" ||
		(s.store.GetSetting(r.Context(), "archive_media_on_save") == "true" && (entry.IsReadLater || entry.IsMediaPinned || len(entry.Tags) > 0)) {
		s.triggerArchiveMediaAsync(id, true)
	}

	writeJSON(w, http.StatusOK, updated)
}

func isNonArticleSearchURL(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	path := strings.ToLower(strings.TrimRight(u.Path, "/"))
	return host == "weixin.sogou.com" && path == "/weixin"
}

func formatFulltextError(err error, contentHTML string) string {
	var upErr *readability.UpstreamStatusError
	if errors.As(err, &upErr) {
		switch upErr.StatusCode {
		case 403, 429, 520, 521, 522, 523:
			return fmt.Sprintf("源站开启了反爬或访问验证（HTTP %d），无法直接抓取全文，建议切换至「网页」模式查看", upErr.StatusCode)
		case 404, 410:
			return fmt.Sprintf("原文页面不存在或已删除（HTTP %d）", upErr.StatusCode)
		default:
			return fmt.Sprintf("源站返回异常状态（HTTP %d）", upErr.StatusCode)
		}
	}
	if errors.Is(err, readability.ErrNonHTMLResponse) || errors.Is(err, readability.ErrEmptyContent) {
		if len([]rune(readability.ExtractPlainText(contentHTML))) >= 120 {
			return "当前订阅源已包含较完整正文，原网页未返回可解析内容，可直接阅读当前内容或切换至「网页」模式"
		}
		return "原网页为空或未解析出正文内容，建议切换至「网页」模式查看"
	}
	if errors.Is(err, httputil.ErrBlockedHost) {
		return "原文地址指向受限内网地址，已按安全策略拦截"
	}
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "x509:") || strings.Contains(msg, "tls:") {
		return "源站 HTTPS 证书异常，无法安全抓取全文，建议切换至「网页」模式"
	}
	var netErr net.Error
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &netErr) && netErr.Timeout()) || strings.Contains(msg, "timeout") {
		return "抓取原文超时，若为海外站点可在订阅设置中开启代理后重试"
	}
	return "抓取全文失败：" + err.Error()
}

func (s *Server) handleArchiveEntryMedia(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	id, err := parseIDParam(r, "id")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid entry id")
		return
	}
	entry, err := s.store.GetEntryForUser(r.Context(), user.ID, id)
	if err != nil || entry == nil {
		writeErr(w, http.StatusNotFound, "entry not found")
		return
	}
	useProxy := s.feeds.GetUseProxy(r.Context(), user.ID, entry.FeedID)
	proxyURL, fallbackProxy := s.resolveRequestProxy(r.Context(), useProxy)
	count, err := s.media.ArchiveEntryMediaWithFallback(r.Context(), id, proxyURL, fallbackProxy, s.cfg.AllowPrivateFeeds)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	updated, err := s.entries.SetMediaPinned(r.Context(), user.ID, id, true)
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	s.triggerSiYuanSyncAsync(user.ID, id, "archive_media", "")
	writeJSON(w, http.StatusOK, map[string]any{"archived_count": count, "entry": updated})
}

func (s *Server) handleUnarchiveEntryMedia(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	id, err := parseIDParam(r, "id")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid entry id")
		return
	}
	entry, err := s.entries.Get(r.Context(), user.ID, id)
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	if entry == nil {
		writeErr(w, http.StatusNotFound, "entry not found")
		return
	}
	updated, err := s.entries.SetMediaPinned(r.Context(), user.ID, id, false)
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"entry": updated})
}

func (s *Server) handleListTags(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	tags, err := s.tags.List(r.Context(), user.ID)
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"tags": tags})
}

func (s *Server) handleCreateTag(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	var body struct {
		Name  string `json:"name"`
		Color string `json:"color"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	t, err := s.tags.Create(r.Context(), user.ID, body.Name, body.Color)
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, t)
}

func (s *Server) handleUpdateTag(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	id, err := parseIDParam(r, "id")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid tag id")
		return
	}
	var body struct {
		Name  *string `json:"name"`
		Color *string `json:"color"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	t, err := s.tags.Update(r.Context(), user.ID, id, body.Name, body.Color)
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, t)
}

func (s *Server) handleDeleteTag(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	id, err := parseIDParam(r, "id")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid tag id")
		return
	}
	if err := s.tags.Delete(r.Context(), user.ID, id); err != nil {
		writeServiceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleAttachEntryTag(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	entryID, err := parseIDParam(r, "id")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid entry id")
		return
	}
	var body struct {
		TagID int64 `json:"tag_id"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	updated, attachedTagName, err := s.tags.AttachToEntry(r.Context(), user.ID, entryID, body.TagID)
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	if s.store.GetSetting(r.Context(), "archive_media_on_save") == "true" {
		s.triggerArchiveMediaAsync(entryID, false)
	}
	s.triggerSiYuanSyncAsync(user.ID, entryID, "tag", attachedTagName)
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleBatchAttachTag(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	var body struct {
		EntryIDs []int64 `json:"entry_ids"`
		TagID    int64   `json:"tag_id"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	appliedIDs, batchTagName, err := s.tags.BatchAttachToEntries(r.Context(), user.ID, body.EntryIDs, body.TagID)
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	if s.store.GetSetting(r.Context(), "archive_media_on_save") == "true" {
		for _, eid := range appliedIDs {
			s.triggerArchiveMediaAsync(eid, false)
		}
	}
	for _, eid := range appliedIDs {
		s.triggerSiYuanSyncAsync(user.ID, eid, "tag", batchTagName)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "count": len(appliedIDs)})
}

func (s *Server) handleDetachEntryTag(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	entryID, err := parseIDParam(r, "id")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid entry id")
		return
	}
	tagID, err := parseIDParam(r, "tagId")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid tag id")
		return
	}
	updated, err := s.tags.DetachFromEntry(r.Context(), user.ID, entryID, tagID)
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) triggerArchiveMediaAsync(entryID int64, force bool) {
	if !s.jobs.MarkArchiveRequested(entryID, force) {
		return
	}

	s.jobs.Go(func() {
		releaseSlot, ok := s.jobs.AcquireArchiveSlot(s.baseCtx)
		if !ok {
			s.jobs.ClearArchiveActive(entryID)
			return
		}
		defer releaseSlot()

		runForce := force
		for {
			ctx, cancel := context.WithTimeout(s.baseCtx, 45*time.Second)
			entry, err := s.store.GetEntry(ctx, entryID)
			if err == nil && entry != nil && (!entry.IsMediaArchived || runForce) {
				useProxy := s.feeds.GetUseProxy(ctx, 0, entry.FeedID)
				proxyURL, fallbackProxy := s.resolveRequestProxy(ctx, useProxy)
				if _, archErr := s.media.ArchiveEntryMediaDetailed(ctx, entryID, proxyURL, fallbackProxy, s.cfg.AllowPrivateFeeds); archErr != nil && s.baseCtx.Err() == nil {
					applog.L("media").Warn("async media archive failed", "entry_id", entryID, "error", applog.RedactError(archErr))
				}
			}
			cancel()

			if s.jobs.CompleteArchiveAttempt(entryID, s.baseCtx.Err() == nil) {
				runForce = true
				continue
			}
			return
		}
	})
}
