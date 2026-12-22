package api

import (
	"context"
	"database/sql"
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

func attachClipTagsTx(ctx context.Context, tx *sql.Tx, userID, entryID int64, tagNames []string) (bool, error) {
	attached := false
	for _, name := range tagNames {
		if _, err := tx.ExecContext(ctx, `
			INSERT OR IGNORE INTO tags(user_id, name, color) VALUES (?, ?, '#0d9488')
		`, userID, name); err != nil {
			return false, err
		}
		var tagID int64
		if err := tx.QueryRowContext(ctx, `
			SELECT id FROM tags WHERE user_id = ? AND name = ?
		`, userID, name).Scan(&tagID); err != nil {
			return false, err
		}
		res, err := tx.ExecContext(ctx, `
			INSERT OR IGNORE INTO entry_tags(entry_id, tag_id) VALUES (?, ?)
		`, entryID, tagID)
		if err != nil {
			return false, err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			attached = true
		}
	}
	return attached, nil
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

	feedID, err := s.store.EnsureClipperFeed(r.Context(), user.ID)
	if err != nil {
		applog.L("api").Error("ensure clipper feed failed",
			"req_id", applog.RequestID(r.Context()),
			"user_id", user.ID,
			"error", applog.RedactError(err),
		)
		writeErr(w, http.StatusInternalServerError, "初始化网页剪藏目录失败")
		return
	}

	var existingID int64
	err = s.store.DB.QueryRowContext(r.Context(), `
		SELECT id FROM entries WHERE user_id = ? AND feed_id = ? AND guid = ?
	`, user.ID, feedID, normalizedURL).Scan(&existingID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		writeErr(w, http.StatusInternalServerError, "查询既有剪藏记录失败")
		return
	}
	alreadyExists := err == nil && existingID > 0

	// Short-circuit duplicate URL clips while ensuring protection flags and requested tags are applied.
	if alreadyExists && !body.ForceRefresh {
		now := time.Now().UTC()
		tx, txErr := s.store.DB.BeginTx(r.Context(), nil)
		if txErr != nil {
			applog.L("api").Error("clip duplicate begin tx failed", "req_id", applog.RequestID(r.Context()), "user_id", user.ID, "error", applog.RedactError(txErr))
			writeErr(w, http.StatusInternalServerError, "更新剪藏记录失败")
			return
		}
		defer func() { _ = tx.Rollback() }()
		updRes, uErr := tx.ExecContext(r.Context(), `
			UPDATE entries
			SET is_read_later = 1,
			    is_media_pinned = 1,
			    read_later_updated_at = COALESCE(read_later_updated_at, ?)
			WHERE id = ? AND user_id = ? AND (is_read_later = 0 OR is_media_pinned = 0)
		`, now, existingID, user.ID)
		if uErr != nil {
			applog.L("api").Error("clip duplicate update flags failed", "req_id", applog.RequestID(r.Context()), "user_id", user.ID, "error", applog.RedactError(uErr))
			writeErr(w, http.StatusInternalServerError, "更新剪藏记录失败")
			return
		}
		changedFlags, _ := updRes.RowsAffected()
		attachedTags := false
		if len(tags) > 0 {
			var tErr error
			attachedTags, tErr = attachClipTagsTx(r.Context(), tx, user.ID, existingID, tags)
			if tErr != nil {
				applog.L("api").Error("clip duplicate attach tags failed", "req_id", applog.RequestID(r.Context()), "user_id", user.ID, "error", applog.RedactError(tErr))
				writeErr(w, http.StatusInternalServerError, "更新剪藏标签失败")
				return
			}
		}
		if changedFlags > 0 || attachedTags {
			if _, sErr := db.TouchEntriesSyncSeqTx(r.Context(), tx, []int64{existingID}); sErr != nil {
				applog.L("api").Error("clip duplicate bump sync_seq failed", "req_id", applog.RequestID(r.Context()), "user_id", user.ID, "error", applog.RedactError(sErr))
				writeErr(w, http.StatusInternalServerError, "更新剪藏记录失败")
				return
			}
		}
		if cErr := tx.Commit(); cErr != nil {
			applog.L("api").Error("clip duplicate commit failed", "req_id", applog.RequestID(r.Context()), "user_id", user.ID, "error", applog.RedactError(cErr))
			writeErr(w, http.StatusInternalServerError, "更新剪藏记录失败")
			return
		}
		entry, _ := s.store.GetEntryForUser(r.Context(), user.ID, existingID)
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

	tx, err := s.store.DB.BeginTx(r.Context(), nil)
	if err != nil {
		applog.L("api").Error("clip begin tx failed", "req_id", applog.RequestID(r.Context()), "user_id", user.ID, "error", applog.RedactError(err))
		writeErr(w, http.StatusInternalServerError, "保存剪藏文章失败")
		return
	}
	defer func() { _ = tx.Rollback() }()

	var entryID int64
	if alreadyExists {
		entryID = existingID
		if _, err := tx.ExecContext(r.Context(), `
			UPDATE entries
			SET title = ?,
			    summary = ?,
			    content_html = ?,
			    fulltext_html = ?,
			    has_fulltext = 1,
			    thumbnail_url = CASE WHEN ? != '' THEN ? ELSE thumbnail_url END,
			    is_read_later = 1,
			    is_media_pinned = 1,
			    read_later_updated_at = COALESCE(read_later_updated_at, ?)
			WHERE id = ? AND user_id = ?
		`, finalTitle, summary, res.ContentHTML, res.ContentHTML, thumb, thumb, now, entryID, user.ID); err != nil {
			applog.L("api").Error("clip update entry failed", "req_id", applog.RequestID(r.Context()), "user_id", user.ID, "error", applog.RedactError(err))
			writeErr(w, http.StatusInternalServerError, "保存剪藏文章失败")
			return
		}
	} else {
		// Use INSERT OR IGNORE then SELECT so concurrent clips of the same URL never fail on UNIQUE(feed_id, guid).
		insRes, iErr := tx.ExecContext(r.Context(), `
			INSERT OR IGNORE INTO entries(
				user_id, feed_id, feed_title_snapshot, guid, title, url, summary,
				content_html, fulltext_html, has_fulltext, thumbnail_url,
				published_at, is_read, is_read_later, is_media_pinned, read_later_updated_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 1, ?, ?, 0, 1, 1, ?)
		`, user.ID, feedID, db.ClipperFeedTitle, normalizedURL, finalTitle, normalizedURL, summary,
			res.ContentHTML, res.ContentHTML, thumb, now, now)
		if iErr != nil {
			applog.L("api").Error("clip insert entry failed", "req_id", applog.RequestID(r.Context()), "user_id", user.ID, "error", applog.RedactError(iErr))
			writeErr(w, http.StatusInternalServerError, "保存剪藏文章失败")
			return
		}
		affected, _ := insRes.RowsAffected()
		if affected == 0 {
			// Another request inserted the same normalized URL concurrently; keep winner content/FTS intact.
			if qErr := tx.QueryRowContext(r.Context(), `
				SELECT id FROM entries WHERE user_id = ? AND feed_id = ? AND guid = ?
			`, user.ID, feedID, normalizedURL).Scan(&entryID); qErr != nil {
				applog.L("api").Error("clip lookup concurrent entry failed", "req_id", applog.RequestID(r.Context()), "user_id", user.ID, "error", applog.RedactError(qErr))
				writeErr(w, http.StatusInternalServerError, "保存剪藏文章失败")
				return
			}
			_ = tx.Rollback()
			entry, _ := s.store.GetEntryForUser(r.Context(), user.ID, entryID)
			writeJSON(w, http.StatusOK, map[string]any{
				"entry":     entry,
				"duplicate": true,
			})
			return
		}
		entryID, err = insRes.LastInsertId()
		if err != nil {
			applog.L("api").Error("clip last insert id failed", "req_id", applog.RequestID(r.Context()), "user_id", user.ID, "error", applog.RedactError(err))
			writeErr(w, http.StatusInternalServerError, "保存剪藏文章失败")
			return
		}
	}

	if len(tags) > 0 {
		if _, tErr := attachClipTagsTx(r.Context(), tx, user.ID, entryID, tags); tErr != nil {
			applog.L("api").Error("clip attach tags failed", "req_id", applog.RequestID(r.Context()), "user_id", user.ID, "error", applog.RedactError(tErr))
			writeErr(w, http.StatusInternalServerError, "保存剪藏标签失败")
			return
		}
	}
	if _, sErr := db.TouchEntriesSyncSeqTx(r.Context(), tx, []int64{entryID}); sErr != nil {
		applog.L("api").Error("clip bump sync_seq failed", "req_id", applog.RequestID(r.Context()), "user_id", user.ID, "error", applog.RedactError(sErr))
		writeErr(w, http.StatusInternalServerError, "保存剪藏文章失败")
		return
	}
	if fErr := db.SyncEntryFTSTx(r.Context(), tx, entryID, finalTitle, summary, res.PlainText, res.PlainText); fErr != nil {
		applog.L("api").Error("clip sync fts failed", "req_id", applog.RequestID(r.Context()), "user_id", user.ID, "error", applog.RedactError(fErr))
		writeErr(w, http.StatusInternalServerError, "保存剪藏索引失败")
		return
	}
	if cErr := tx.Commit(); cErr != nil {
		applog.L("api").Error("clip commit failed", "req_id", applog.RequestID(r.Context()), "user_id", user.ID, "error", applog.RedactError(cErr))
		writeErr(w, http.StatusInternalServerError, "保存剪藏文章失败")
		return
	}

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

	entry, err := s.store.GetEntryForUser(r.Context(), user.ID, entryID)
	if err != nil || entry == nil {
		writeErr(w, http.StatusInternalServerError, "读取已剪藏文章失败")
		return
	}
	status := http.StatusCreated
	if alreadyExists {
		status = http.StatusOK
	}
	writeJSON(w, status, map[string]any{
		"entry":     entry,
		"duplicate": false,
	})
}
