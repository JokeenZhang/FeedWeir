package api

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/feedweir/feedweir/internal/applog"
	"github.com/feedweir/feedweir/internal/db"
	"github.com/feedweir/feedweir/internal/httputil"
	"github.com/feedweir/feedweir/internal/opml"
	"github.com/feedweir/feedweir/internal/readability"
)

func (s *Server) listFoldersForUser(ctx context.Context, userID int64) ([]db.Folder, error) {
	rows, err := s.store.DB.QueryContext(ctx, `
		SELECT id, user_id, name, sort_order, created_at
		FROM folders WHERE user_id = ?
		ORDER BY sort_order ASC, id ASC
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []db.Folder{}
	for rows.Next() {
		var f db.Folder
		if err := rows.Scan(&f.ID, &f.UserID, &f.Name, &f.SortOrder, &f.CreatedAt); err != nil {
			return nil, err
		}
		list = append(list, f)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return list, nil
}

func (s *Server) handleListFolders(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	list, err := s.listFoldersForUser(r.Context(), user.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"folders": list})
}

func (s *Server) handleCreateFolder(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	var body struct {
		Name      string `json:"name"`
		SortOrder int    `json:"sort_order"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	name := strings.TrimSpace(body.Name)
	if name == "" {
		writeErr(w, http.StatusBadRequest, "文件夹名称不能为空")
		return
	}
	res, err := s.store.DB.ExecContext(r.Context(),
		`INSERT INTO folders(user_id, name, sort_order) VALUES (?, ?, ?)`,
		user.ID, name, body.SortOrder,
	)
	if err != nil {
		writeErr(w, http.StatusConflict, "文件夹名称已存在")
		return
	}
	id, _ := res.LastInsertId()
	var f db.Folder
	_ = s.store.DB.QueryRowContext(r.Context(),
		`SELECT id, user_id, name, sort_order, created_at FROM folders WHERE id = ? AND user_id = ?`,
		id, user.ID,
	).Scan(&f.ID, &f.UserID, &f.Name, &f.SortOrder, &f.CreatedAt)
	writeJSON(w, http.StatusCreated, f)
}

func (s *Server) handleUpdateFolder(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	id, err := parseIDParam(r, "id")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid folder id")
		return
	}
	var body struct {
		Name      *string `json:"name"`
		SortOrder *int    `json:"sort_order"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if body.Name != nil {
		name := strings.TrimSpace(*body.Name)
		if name == "" {
			writeErr(w, http.StatusBadRequest, "文件夹名称不能为空")
			return
		}
		if _, err := s.store.DB.ExecContext(r.Context(), `UPDATE folders SET name = ? WHERE id = ? AND user_id = ?`, name, id, user.ID); err != nil {
			writeErr(w, http.StatusConflict, err.Error())
			return
		}
	}
	if body.SortOrder != nil {
		if _, err := s.store.DB.ExecContext(r.Context(), `UPDATE folders SET sort_order = ? WHERE id = ? AND user_id = ?`, *body.SortOrder, id, user.ID); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	var f db.Folder
	err = s.store.DB.QueryRowContext(r.Context(),
		`SELECT id, user_id, name, sort_order, created_at FROM folders WHERE id = ? AND user_id = ?`,
		id, user.ID,
	).Scan(&f.ID, &f.UserID, &f.Name, &f.SortOrder, &f.CreatedAt)
	if err != nil {
		writeErr(w, http.StatusNotFound, "folder not found")
		return
	}
	writeJSON(w, http.StatusOK, f)
}

func (s *Server) handleDeleteFolder(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	id, err := parseIDParam(r, "id")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid folder id")
		return
	}
	res, err := s.store.DB.ExecContext(r.Context(), `DELETE FROM folders WHERE id = ? AND user_id = ?`, id, user.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		writeErr(w, http.StatusNotFound, "folder not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) listFeedsForUser(ctx context.Context, userID int64) ([]db.Feed, int, int, int, error) {
	rows, err := s.store.DB.QueryContext(ctx, `
		SELECT f.id, f.user_id, f.folder_id, f.title, f.feed_url, f.site_url, f.description, f.icon_url,
		       f.auto_fulltext, f.use_proxy, f.default_view, f.margin_notes_mode, f.is_pinned, f.archived_at, f.refresh_interval_min,
		       f.last_fetched_at, f.next_fetch_at, f.last_error, f.error_count,
		       f.scraper_selector, f.user_agent, (CASE WHEN f.request_cookie != '' THEN 1 ELSE 0 END) AS has_cookie,
		       (SELECT COUNT(*) FROM entries e WHERE e.feed_id = f.id AND e.user_id = f.user_id AND e.is_read = 0 AND e.archived_at IS NULL) AS unread_count,
		       (SELECT COUNT(*) FROM feed_archive_rules r WHERE r.feed_id = f.id AND r.user_id = f.user_id AND r.enabled = 1) AS archive_rules_count,
		       (SELECT COUNT(*) FROM entries e WHERE e.feed_id = f.id AND e.user_id = f.user_id AND e.archived_at IS NOT NULL) AS archived_entry_count,
		       f.created_at, f.updated_at
		FROM feeds f
		WHERE f.user_id = ? AND f.unsubscribed_at IS NULL
		ORDER BY (f.archived_at IS NOT NULL) ASC, f.is_pinned DESC, f.title COLLATE NOCASE ASC, f.id ASC
	`, userID)
	if err != nil {
		return nil, 0, 0, 0, err
	}
	defer rows.Close()
	feeds := []db.Feed{}
	for rows.Next() {
		var f db.Feed
		var autoFT, useProxy, isPinned, hasCookie int
		if err := rows.Scan(
			&f.ID, &f.UserID, &f.FolderID, &f.Title, &f.FeedURL, &f.SiteURL, &f.Description, &f.IconURL,
			&autoFT, &useProxy, &f.DefaultView, &f.MarginNotesMode, &isPinned, &f.ArchivedAt, &f.RefreshIntervalMin,
			&f.LastFetchedAt, &f.NextFetchAt, &f.LastError, &f.ErrorCount,
			&f.ScraperSelector, &f.UserAgent, &hasCookie, &f.UnreadCount, &f.ArchiveRulesCount, &f.ArchivedEntryCount, &f.CreatedAt, &f.UpdatedAt,
		); err != nil {
			return nil, 0, 0, 0, err
		}
		f.AutoFulltext = autoFT != 0
		f.UseProxy = useProxy != 0
		f.IsArchived = f.ArchivedAt != nil
		f.IsPinned = isPinned != 0 && !f.IsArchived
		f.HasCookie = hasCookie != 0
		feeds = append(feeds, f)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, 0, 0, err
	}
	rows.Close()
	for i := range feeds {
		feeds[i].PublicID = s.store.EncodeFeedPublicID(ctx, feeds[i].UserID, feeds[i].ID)
	}

	var totalUnread, readLaterCount, pinnedUnread int
	// Exclude archived feeds and per-entry archived items from the global unread counter.
	_ = s.store.DB.QueryRowContext(ctx, `
		SELECT COUNT(*)
		FROM entries e
		LEFT JOIN feeds f ON f.id = e.feed_id
		WHERE e.user_id = ? AND e.is_read = 0 AND e.archived_at IS NULL AND (f.id IS NULL OR f.archived_at IS NULL)
	`, userID).Scan(&totalUnread)
	_ = s.store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM entries WHERE user_id = ? AND is_read_later = 1`, userID).Scan(&readLaterCount)
	_ = s.store.DB.QueryRowContext(ctx, `
		SELECT COUNT(*)
		FROM entries e
		JOIN feeds f ON f.id = e.feed_id
		WHERE e.user_id = ? AND e.is_read = 0 AND e.archived_at IS NULL AND f.is_pinned = 1 AND f.unsubscribed_at IS NULL AND f.archived_at IS NULL
	`, userID).Scan(&pinnedUnread)
	return feeds, totalUnread, readLaterCount, pinnedUnread, nil
}

func (s *Server) handleListFeeds(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	feeds, totalUnread, readLaterCount, pinnedUnread, err := s.listFeedsForUser(r.Context(), user.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	annotationsCount, err := s.store.CountUserAnnotations(r.Context(), user.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"feeds":             feeds,
		"total_unread":      totalUnread,
		"read_later_count":  readLaterCount,
		"pinned_unread":     pinnedUnread,
		"annotations_count": annotationsCount,
	})
}

func (s *Server) handleDiscoverFeeds(w http.ResponseWriter, r *http.Request) {
	var body struct {
		URL      string `json:"url"`
		UseProxy bool   `json:"use_proxy"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	discovered, err := s.fetcher.DiscoverFeed(r.Context(), body.URL, body.UseProxy)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"feeds": discovered})
}

func (s *Server) handleCreateFeed(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	var body struct {
		FeedURL            string `json:"feed_url"`
		Title              string `json:"title"`
		SiteURL            string `json:"site_url"`
		FolderID           *int64 `json:"folder_id"`
		AutoFulltext       bool   `json:"auto_fulltext"`
		UseProxy           bool   `json:"use_proxy"`
		DefaultView        string `json:"default_view"`
		MarginNotesMode    string `json:"margin_notes_mode"`
		RefreshIntervalMin int    `json:"refresh_interval_min"`
		ScraperSelector    string `json:"scraper_selector"`
		UserAgent          string `json:"user_agent"`
		RequestCookie      string `json:"request_cookie"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if err := readability.ValidateSelector(body.ScraperSelector); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := readability.ValidateHeaderValue(body.UserAgent, 512); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := readability.ValidateHeaderValue(body.RequestCookie, 4096); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	defaultView := strings.TrimSpace(body.DefaultView)
	if defaultView == "" {
		defaultView = "global"
	}
	if !db.IsValidFeedDefaultView(defaultView) {
		writeErr(w, http.StatusBadRequest, "无效的缺省视图设置")
		return
	}
	marginNotesMode := strings.TrimSpace(body.MarginNotesMode)
	if marginNotesMode == "" {
		marginNotesMode = "global"
	}
	if !db.IsValidFeedMarginNotesMode(marginNotesMode) {
		writeErr(w, http.StatusBadRequest, "无效的边注开关设置")
		return
	}
	feedURL := strings.TrimSpace(body.FeedURL)
	if feedURL == "" {
		writeErr(w, http.StatusBadRequest, "订阅地址不能为空")
		return
	}
	parsedFeedURL, pErr := url.Parse(feedURL)
	feedScheme := ""
	if parsedFeedURL != nil {
		feedScheme = strings.ToLower(parsedFeedURL.Scheme)
	}
	if pErr != nil || (feedScheme != "http" && feedScheme != "https") || parsedFeedURL.Host == "" {
		writeErr(w, http.StatusBadRequest, "请输入有效的 http/https 订阅地址")
		return
	}
	siteURL := httputil.SafeExternalURL(body.SiteURL)
	if body.FolderID != nil {
		var owned int
		if err := s.store.DB.QueryRowContext(r.Context(), `SELECT COUNT(*) FROM folders WHERE id = ? AND user_id = ?`, *body.FolderID, user.ID).Scan(&owned); err != nil || owned == 0 {
			writeErr(w, http.StatusBadRequest, "目标文件夹不存在")
			return
		}
	}

	title := strings.TrimSpace(body.Title)
	if title == "" {
		title = feedURL
	}
	interval := body.RefreshIntervalMin
	if interval <= 0 {
		interval, _ = strconv.Atoi(s.store.GetSetting(r.Context(), "default_refresh_min"))
	}
	if interval <= 0 {
		interval = 30
	}

	// Check canonical duplicate across active/archived/unsubscribed feeds for this user (prefer active rows).
	canonKey := opml.CanonicalFeedURLKey(feedURL)
	var existingID int64
	var existingArchived, existingUnsub sql.NullTime
	existingRows, qErr := s.store.DB.QueryContext(r.Context(), `
		SELECT id, feed_url, archived_at, unsubscribed_at
		FROM feeds
		WHERE user_id = ?
		ORDER BY (unsubscribed_at IS NOT NULL) ASC, (archived_at IS NOT NULL) ASC, id ASC
	`, user.ID)
	if qErr != nil {
		writeErr(w, http.StatusInternalServerError, qErr.Error())
		return
	}
	for existingRows.Next() {
		var eid int64
		var eurl string
		var archived, unsub sql.NullTime
		if scanErr := existingRows.Scan(&eid, &eurl, &archived, &unsub); scanErr != nil {
			existingRows.Close()
			writeErr(w, http.StatusInternalServerError, scanErr.Error())
			return
		}
		if opml.CanonicalFeedURLKey(eurl) == canonKey {
			existingID = eid
			existingArchived = archived
			existingUnsub = unsub
			break
		}
	}
	existingRows.Close()
	if err := existingRows.Err(); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}

	if existingID > 0 {
		if !existingUnsub.Valid {
			if existingArchived.Valid {
				writeErr(w, http.StatusConflict, "该订阅源已在「归档订阅」中，可直接移出归档")
				return
			}
			writeErr(w, http.StatusConflict, "该订阅源已存在")
			return
		}
		// Restore previously unsubscribed feed in place while preserving its historical entries.
		titleArg := strings.TrimSpace(body.Title)
		siteArg := siteURL
		selArg := strings.TrimSpace(body.ScraperSelector)
		uaArg := strings.TrimSpace(body.UserAgent)
		cookieArg := strings.TrimSpace(body.RequestCookie)
		if _, uErr := s.store.DB.ExecContext(r.Context(), `
			UPDATE feeds
			SET unsubscribed_at = NULL,
			    archived_at = NULL,
			    folder_id = COALESCE(?, folder_id),
			    title = CASE WHEN ? != '' THEN ? ELSE title END,
			    site_url = CASE WHEN ? != '' THEN ? ELSE site_url END,
			    auto_fulltext = ?,
			    use_proxy = ?,
			    default_view = ?,
			    margin_notes_mode = ?,
			    refresh_interval_min = ?,
			    scraper_selector = CASE WHEN ? != '' THEN ? ELSE scraper_selector END,
			    user_agent = CASE WHEN ? != '' THEN ? ELSE user_agent END,
			    request_cookie = CASE WHEN ? != '' THEN ? ELSE request_cookie END,
			    next_fetch_at = NULL,
			    updated_at = CURRENT_TIMESTAMP
			WHERE id = ? AND user_id = ?
		`, body.FolderID, titleArg, titleArg, siteArg, siteArg,
			boolToInt(body.AutoFulltext), boolToInt(body.UseProxy), defaultView, marginNotesMode, interval,
			selArg, selArg, uaArg, uaArg, cookieArg, cookieArg,
			existingID, user.ID); uErr != nil {
			writeErr(w, http.StatusInternalServerError, uErr.Error())
			return
		}
		fetchCtx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		_, _ = s.fetcher.FetchFeed(fetchCtx, existingID)
		cancel()
		if cErr := s.store.ClearUnsubscribedFeedHistory(r.Context(), user.ID, feedURL); cErr != nil {
			applog.L("feed").Warn("clear unsubscribed history failed on restore", "user_id", user.ID, "error", applog.RedactError(cErr))
		}

		feed, gErr := s.getFeedByID(r.Context(), user.ID, existingID)
		if gErr != nil {
			writeErr(w, http.StatusInternalServerError, gErr.Error())
			return
		}
		writeJSON(w, http.StatusOK, feed)
		return
	}

	res, err := s.store.DB.ExecContext(r.Context(), `
		INSERT INTO feeds(user_id, folder_id, title, feed_url, site_url, auto_fulltext, use_proxy, default_view, margin_notes_mode, refresh_interval_min, scraper_selector, user_agent, request_cookie)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, user.ID, body.FolderID, title, feedURL, siteURL, boolToInt(body.AutoFulltext), boolToInt(body.UseProxy), defaultView, marginNotesMode, interval, strings.TrimSpace(body.ScraperSelector), strings.TrimSpace(body.UserAgent), strings.TrimSpace(body.RequestCookie))
	if err != nil {
		writeErr(w, http.StatusConflict, "该订阅源已存在或参数无效")
		return
	}
	id, _ := res.LastInsertId()
	if cErr := s.store.ClearUnsubscribedFeedHistory(r.Context(), user.ID, feedURL); cErr != nil {
		applog.L("feed").Warn("clear unsubscribed history failed on create", "user_id", user.ID, "error", applog.RedactError(cErr))
	}

	fetchCtx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	_, _ = s.fetcher.FetchFeed(fetchCtx, id)
	cancel()

	feed, err := s.getFeedByID(r.Context(), user.ID, id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, feed)
}

func (s *Server) handleUpdateFeed(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	id, err := parseIDParam(r, "id")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid feed id")
		return
	}
	var body struct {
		Title              *string `json:"title"`
		FolderID           *int64  `json:"folder_id"`
		ClearFolder        bool    `json:"clear_folder"`
		AutoFulltext       *bool   `json:"auto_fulltext"`
		UseProxy           *bool   `json:"use_proxy"`
		DefaultView        *string `json:"default_view"`
		MarginNotesMode    *string `json:"margin_notes_mode"`
		IsPinned           *bool   `json:"is_pinned"`
		IsArchived         *bool   `json:"is_archived"`
		RefreshIntervalMin *int    `json:"refresh_interval_min"`
		ScraperSelector    *string `json:"scraper_selector"`
		UserAgent          *string `json:"user_agent"`
		RequestCookie      *string `json:"request_cookie"`
		ClearCookie        bool    `json:"clear_cookie"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}

	tx, err := s.store.DB.BeginTx(r.Context(), nil)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer func() { _ = tx.Rollback() }()

	var exists int
	if err := tx.QueryRowContext(r.Context(), `SELECT COUNT(*) FROM feeds WHERE id = ? AND user_id = ?`, id, user.ID).Scan(&exists); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if exists == 0 {
		writeErr(w, http.StatusNotFound, "feed not found")
		return
	}

	if body.Title != nil {
		if t := strings.TrimSpace(*body.Title); t != "" {
			if _, err := tx.ExecContext(r.Context(), `UPDATE feeds SET title = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ? AND user_id = ?`, t, id, user.ID); err != nil {
				writeErr(w, http.StatusInternalServerError, err.Error())
				return
			}
		}
	}
	if body.ClearFolder {
		if _, err := tx.ExecContext(r.Context(), `UPDATE feeds SET folder_id = NULL, updated_at = CURRENT_TIMESTAMP WHERE id = ? AND user_id = ?`, id, user.ID); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	} else if body.FolderID != nil {
		var owned int
		if err := tx.QueryRowContext(r.Context(), `SELECT COUNT(*) FROM folders WHERE id = ? AND user_id = ?`, *body.FolderID, user.ID).Scan(&owned); err != nil || owned == 0 {
			writeErr(w, http.StatusBadRequest, "目标文件夹不存在")
			return
		}
		if _, err := tx.ExecContext(r.Context(), `UPDATE feeds SET folder_id = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ? AND user_id = ?`, *body.FolderID, id, user.ID); err != nil {
			writeErr(w, http.StatusBadRequest, "目标文件夹更新失败")
			return
		}
	}
	if body.AutoFulltext != nil {
		if _, err := tx.ExecContext(r.Context(), `UPDATE feeds SET auto_fulltext = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ? AND user_id = ?`, boolToInt(*body.AutoFulltext), id, user.ID); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	if body.UseProxy != nil {
		if _, err := tx.ExecContext(r.Context(), `UPDATE feeds SET use_proxy = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ? AND user_id = ?`, boolToInt(*body.UseProxy), id, user.ID); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	if body.DefaultView != nil {
		dv := strings.TrimSpace(*body.DefaultView)
		if !db.IsValidFeedDefaultView(dv) {
			writeErr(w, http.StatusBadRequest, "无效的缺省视图设置")
			return
		}
		if _, err := tx.ExecContext(r.Context(), `UPDATE feeds SET default_view = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ? AND user_id = ?`, dv, id, user.ID); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	if body.MarginNotesMode != nil {
		mnm := strings.TrimSpace(*body.MarginNotesMode)
		if !db.IsValidFeedMarginNotesMode(mnm) {
			writeErr(w, http.StatusBadRequest, "无效的边注开关设置")
			return
		}
		if _, err := tx.ExecContext(r.Context(), `UPDATE feeds SET margin_notes_mode = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ? AND user_id = ?`, mnm, id, user.ID); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	if body.IsPinned != nil {
		if *body.IsPinned {
			// Pinning a feed automatically clears archived_at so pinned and archived remain mutually exclusive.
			if _, err := tx.ExecContext(r.Context(), `UPDATE feeds SET is_pinned = 1, archived_at = NULL, updated_at = CURRENT_TIMESTAMP WHERE id = ? AND user_id = ?`, id, user.ID); err != nil {
				writeErr(w, http.StatusInternalServerError, err.Error())
				return
			}
		} else {
			if _, err := tx.ExecContext(r.Context(), `UPDATE feeds SET is_pinned = 0, updated_at = CURRENT_TIMESTAMP WHERE id = ? AND user_id = ?`, id, user.ID); err != nil {
				writeErr(w, http.StatusInternalServerError, err.Error())
				return
			}
		}
	}
	if body.IsArchived != nil {
		if *body.IsArchived {
			// Archiving a feed clears is_pinned while preserving folder_id for effortless unarchiving.
			if _, err := tx.ExecContext(r.Context(), `UPDATE feeds SET archived_at = COALESCE(archived_at, CURRENT_TIMESTAMP), is_pinned = 0, updated_at = CURRENT_TIMESTAMP WHERE id = ? AND user_id = ?`, id, user.ID); err != nil {
				writeErr(w, http.StatusInternalServerError, err.Error())
				return
			}
		} else {
			if _, err := tx.ExecContext(r.Context(), `UPDATE feeds SET archived_at = NULL, updated_at = CURRENT_TIMESTAMP WHERE id = ? AND user_id = ?`, id, user.ID); err != nil {
				writeErr(w, http.StatusInternalServerError, err.Error())
				return
			}
		}
	}
	if body.RefreshIntervalMin != nil && *body.RefreshIntervalMin > 0 {
		if _, err := tx.ExecContext(r.Context(), `UPDATE feeds SET refresh_interval_min = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ? AND user_id = ?`, *body.RefreshIntervalMin, id, user.ID); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	if body.ScraperSelector != nil {
		sel := strings.TrimSpace(*body.ScraperSelector)
		if err := readability.ValidateSelector(sel); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		if _, err := tx.ExecContext(r.Context(), `UPDATE feeds SET scraper_selector = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ? AND user_id = ?`, sel, id, user.ID); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	if body.UserAgent != nil {
		ua := strings.TrimSpace(*body.UserAgent)
		if err := readability.ValidateHeaderValue(ua, 512); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		if _, err := tx.ExecContext(r.Context(), `UPDATE feeds SET user_agent = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ? AND user_id = ?`, ua, id, user.ID); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	if body.ClearCookie {
		if _, err := tx.ExecContext(r.Context(), `UPDATE feeds SET request_cookie = '', updated_at = CURRENT_TIMESTAMP WHERE id = ? AND user_id = ?`, id, user.ID); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	} else if body.RequestCookie != nil {
		cookie := strings.TrimSpace(*body.RequestCookie)
		if err := readability.ValidateHeaderValue(cookie, 4096); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		if _, err := tx.ExecContext(r.Context(), `UPDATE feeds SET request_cookie = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ? AND user_id = ?`, cookie, id, user.ID); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	_, _ = tx.ExecContext(r.Context(), `UPDATE feeds SET next_fetch_at = NULL WHERE id = ? AND user_id = ?`, id, user.ID)

	if err := tx.Commit(); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}

	feed, err := s.getFeedByID(r.Context(), user.ID, id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, feed)
}

func (s *Server) handleDeleteFeed(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	id, err := parseIDParam(r, "id")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid feed id")
		return
	}
	cleanup := strings.TrimSpace(r.URL.Query().Get("cleanup"))
	if cleanup == "" {
		cleanup = "unprotected"
	}
	switch cleanup {
	case "none":
		err = s.store.UnsubscribeFeedKeepData(r.Context(), user.ID, id)
	case "unprotected":
		err = s.store.DeleteFeedPreservingProtected(r.Context(), user.ID, id)
	case "all":
		err = s.store.DeleteFeedAndAllEntries(r.Context(), user.ID, id)
	default:
		writeErr(w, http.StatusBadRequest, "无效的 cleanup 参数（支持 none / unprotected / all）")
		return
	}
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeErr(w, http.StatusNotFound, "feed not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "cleanup": cleanup})
}

func (s *Server) handleListUnsubscribedFeeds(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	rows, err := s.store.DB.QueryContext(r.Context(), `
		SELECT f.id, f.user_id, f.folder_id, f.title, f.feed_url, f.site_url, f.description, f.icon_url,
		       f.auto_fulltext, f.use_proxy, f.default_view, f.margin_notes_mode, f.is_pinned, f.refresh_interval_min,
		       f.last_fetched_at, f.next_fetch_at, f.last_error, f.error_count,
		       f.scraper_selector, f.user_agent, (CASE WHEN f.request_cookie != '' THEN 1 ELSE 0 END) AS has_cookie,
		       (SELECT COUNT(*) FROM entries e WHERE e.feed_id = f.id AND e.user_id = f.user_id AND e.is_read = 0 AND e.archived_at IS NULL) AS unread_count,
		       (SELECT COUNT(*) FROM entries e WHERE e.feed_id = f.id AND e.user_id = f.user_id) AS entry_count,
		       f.unsubscribed_at, f.created_at, f.updated_at
		FROM feeds f
		WHERE f.user_id = ? AND f.unsubscribed_at IS NOT NULL
		ORDER BY f.unsubscribed_at DESC, f.id DESC
	`, user.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer rows.Close()
	list := []db.Feed{}
	for rows.Next() {
		var f db.Feed
		var autoFT, useProxy, isPinned, hasCookie int
		if err := rows.Scan(
			&f.ID, &f.UserID, &f.FolderID, &f.Title, &f.FeedURL, &f.SiteURL, &f.Description, &f.IconURL,
			&autoFT, &useProxy, &f.DefaultView, &f.MarginNotesMode, &isPinned, &f.RefreshIntervalMin,
			&f.LastFetchedAt, &f.NextFetchAt, &f.LastError, &f.ErrorCount,
			&f.ScraperSelector, &f.UserAgent, &hasCookie, &f.UnreadCount, &f.EntryCount,
			&f.UnsubscribedAt, &f.CreatedAt, &f.UpdatedAt,
		); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		f.AutoFulltext = autoFT != 0
		f.UseProxy = useProxy != 0
		f.IsPinned = isPinned != 0
		f.HasCookie = hasCookie != 0
		list = append(list, f)
	}
	if err := rows.Err(); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	rows.Close()
	for i := range list {
		list[i].PublicID = s.store.EncodeFeedPublicID(r.Context(), list[i].UserID, list[i].ID)
	}
	writeJSON(w, http.StatusOK, map[string]any{"feeds": list})
}

func (s *Server) handleRestoreFeed(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	id, err := parseIDParam(r, "id")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid feed id")
		return
	}
	if err := s.store.RestoreUnsubscribedFeed(r.Context(), user.ID, id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeErr(w, http.StatusNotFound, "unsubscribed feed not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.bgWG.Add(1)
	go func(feedID int64) {
		defer s.bgWG.Done()
		ctx, cancel := context.WithTimeout(s.baseCtx, 20*time.Second)
		defer cancel()
		_, _ = s.fetcher.FetchFeed(ctx, feedID)
	}(id)

	feed, err := s.getFeedByID(r.Context(), user.ID, id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, feed)
}

func (s *Server) handleRefreshFeed(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	id, err := parseIDParam(r, "id")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid feed id")
		return
	}
	existing, err := s.getFeedByID(r.Context(), user.ID, id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeErr(w, http.StatusNotFound, "feed not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if existing.UnsubscribedAt != nil {
		writeErr(w, http.StatusBadRequest, "该订阅源已退订，请先恢复订阅")
		return
	}
	n, err := s.fetcher.FetchFeed(r.Context(), id)
	feed, _ := s.getFeedByID(r.Context(), user.ID, id)
	if err != nil {
		setRecordedError(w, err.Error())
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error(), "feed": feed})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"inserted": n, "feed": feed})
}

type userRefreshStatus struct {
	Running    bool       `json:"running"`
	Total      int        `json:"total"`
	Completed  int        `json:"completed"`
	Succeeded  int        `json:"succeeded"`
	Failed     int        `json:"failed"`
	NewEntries int        `json:"new_entries"`
	StartedAt  *time.Time `json:"started_at,omitempty"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
	scheduled  bool
}

func (s *Server) onScheduledRefreshStart(userID int64, total int) {
	if total <= 0 {
		return
	}
	now := time.Now().UTC()
	s.refreshMu.Lock()
	defer s.refreshMu.Unlock()
	if cur, ok := s.refreshJobs[userID]; ok && cur != nil && cur.Running {
		return
	}
	s.refreshJobs[userID] = &userRefreshStatus{
		Running:   true,
		Total:     total,
		StartedAt: &now,
		scheduled: true,
	}
}

func (s *Server) onScheduledRefreshItemDone(userID int64, inserted int, fetchErr error) {
	s.refreshMu.Lock()
	defer s.refreshMu.Unlock()
	job := s.refreshJobs[userID]
	if job == nil || !job.Running || !job.scheduled {
		return
	}
	job.Completed++
	if fetchErr != nil {
		job.Failed++
	} else {
		job.Succeeded++
		if inserted > 0 {
			job.NewEntries += inserted
		}
	}
}

func (s *Server) onScheduledRefreshFinish(userID int64) {
	doneAt := time.Now().UTC()
	s.refreshMu.Lock()
	defer s.refreshMu.Unlock()
	job := s.refreshJobs[userID]
	if job == nil || !job.scheduled {
		return
	}
	job.Running = false
	job.FinishedAt = &doneAt
}

func (s *Server) isUserRefreshRunning(userID int64) bool {
	s.refreshMu.Lock()
	job := s.refreshJobs[userID]
	running := job != nil && job.Running
	s.refreshMu.Unlock()
	return running
}

func (s *Server) startUserRefreshJob(userID int64, ids []int64) (queued int, alreadyRunning bool) {
	if len(ids) == 0 {
		return 0, false
	}
	now := time.Now().UTC()
	s.refreshMu.Lock()
	if cur, ok := s.refreshJobs[userID]; ok && cur != nil && cur.Running {
		s.refreshMu.Unlock()
		return 0, true
	}
	job := &userRefreshStatus{
		Running:   true,
		Total:     len(ids),
		StartedAt: &now,
	}
	s.refreshJobs[userID] = job
	s.refreshMu.Unlock()

	s.bgWG.Add(1)
	go func(targetIDs []int64, activeJob *userRefreshStatus) {
		defer s.bgWG.Done()
		defer func() {
			doneAt := time.Now().UTC()
			s.refreshMu.Lock()
			activeJob.Running = false
			activeJob.FinishedAt = &doneAt
			total := activeJob.Total
			succeeded := activeJob.Succeeded
			failed := activeJob.Failed
			newEntries := activeJob.NewEntries
			s.refreshMu.Unlock()
			applog.L("fetcher").Info("manual refresh-all completed",
				"user_id", userID,
				"total", total,
				"succeeded", succeeded,
				"failed", failed,
				"new_entries", newEntries,
				"duration_ms", doneAt.Sub(now).Milliseconds(),
			)
		}()
		ctx, cancel := context.WithTimeout(s.baseCtx, 3*time.Minute)
		defer cancel()
		s.fetcher.RefreshFeedsConcurrentWithProgress(ctx, targetIDs, 4, func(_ int64, inserted int, fetchErr error) {
			s.refreshMu.Lock()
			activeJob.Completed++
			if fetchErr != nil {
				activeJob.Failed++
			} else {
				activeJob.Succeeded++
				if inserted > 0 {
					activeJob.NewEntries += inserted
				}
			}
			s.refreshMu.Unlock()
		})
		s.fetcher.ReleaseIdleMemory(s.baseCtx)
	}(append([]int64(nil), ids...), job)

	return len(ids), false
}

func (s *Server) handleGetRefreshStatus(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	s.refreshMu.Lock()
	job := s.refreshJobs[user.ID]
	var snap userRefreshStatus
	if job != nil {
		snap = *job
	}
	s.refreshMu.Unlock()
	writeJSON(w, http.StatusOK, snap)
}

func (s *Server) handleRefreshAllFeeds(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	s.refreshMu.Lock()
	if cur, exists := s.refreshJobs[user.ID]; exists && cur != nil && cur.Running {
		s.refreshMu.Unlock()
		writeJSON(w, http.StatusAccepted, map[string]any{"queued": 0, "already_running": true})
		return
	}
	s.refreshMu.Unlock()

	rows, err := s.store.DB.QueryContext(r.Context(), `SELECT id FROM feeds WHERE user_id = ? AND unsubscribed_at IS NULL AND `+db.ExcludeVirtualFeedSQL, user.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if len(ids) == 0 {
		writeJSON(w, http.StatusAccepted, map[string]any{"queued": 0})
		return
	}

	queued, alreadyRunning := s.startUserRefreshJob(user.ID, ids)
	if alreadyRunning {
		writeJSON(w, http.StatusAccepted, map[string]any{"queued": 0, "already_running": true})
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"queued": queued})
}

func (s *Server) handleBackfillFeedFulltext(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	feedID, err := parseIDParam(r, "id")
	if err != nil || feedID <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid feed id")
		return
	}
	feed, err := s.getFeedByID(r.Context(), user.ID, feedID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeErr(w, http.StatusNotFound, "feed not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if feed.UnsubscribedAt != nil {
		writeErr(w, http.StatusBadRequest, "该订阅源已退订，请先恢复订阅")
		return
	}

	limit := 30
	if rawLimit := strings.TrimSpace(r.URL.Query().Get("limit")); rawLimit != "" {
		parsed, pErr := strconv.Atoi(rawLimit)
		if pErr != nil || parsed <= 0 {
			writeErr(w, http.StatusBadRequest, "invalid limit")
			return
		}
		if parsed > 100 {
			parsed = 100
		}
		limit = parsed
	}

	s.backfillMu.Lock()
	if s.backfillActive[feedID] {
		s.backfillMu.Unlock()
		writeJSON(w, http.StatusAccepted, map[string]any{"queued": 0, "already_running": true})
		return
	}
	s.backfillMu.Unlock()

	rows, err := s.store.DB.QueryContext(r.Context(), `
		SELECT id FROM entries
		WHERE user_id = ? AND feed_id = ? AND is_read = 0 AND archived_at IS NULL AND has_fulltext = 0 AND url != ''
		ORDER BY published_at DESC, id DESC
		LIMIT ?
	`, user.ID, feedID, limit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	var entryIDs []int64
	for rows.Next() {
		var eid int64
		if scanErr := rows.Scan(&eid); scanErr == nil {
			entryIDs = append(entryIDs, eid)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if len(entryIDs) == 0 {
		writeJSON(w, http.StatusOK, map[string]any{"queued": 0, "already_running": false})
		return
	}

	s.backfillMu.Lock()
	if s.backfillActive[feedID] {
		s.backfillMu.Unlock()
		writeJSON(w, http.StatusAccepted, map[string]any{"queued": 0, "already_running": true})
		return
	}
	s.backfillActive[feedID] = true
	s.backfillMu.Unlock()

	s.bgWG.Add(1)
	go func(uid, fid int64, ids []int64) {
		defer s.bgWG.Done()
		defer func() {
			s.backfillMu.Lock()
			delete(s.backfillActive, fid)
			s.backfillMu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(s.baseCtx, 5*time.Minute)
		defer cancel()
		succeeded, failed := s.fetcher.BackfillFeedEntriesFulltext(ctx, uid, fid, ids)
		s.fetcher.ReleaseIdleMemory(s.baseCtx)
		applog.L("fetcher").Info("feed fulltext backfill completed", "user_id", uid, "feed_id", fid, "queued", len(ids), "succeeded", succeeded, "failed", failed)
	}(user.ID, feedID, entryIDs)

	writeJSON(w, http.StatusAccepted, map[string]any{"queued": len(entryIDs), "already_running": false})
}

func (s *Server) launchFeedsRefreshOrFallback(userID int64, ids []int64) {
	if len(ids) == 0 {
		return
	}
	_, alreadyRunning := s.startUserRefreshJob(userID, ids)
	if alreadyRunning {
		s.bgWG.Add(1)
		go func(targetIDs []int64) {
			defer s.bgWG.Done()
			ctx, cancel := context.WithTimeout(s.baseCtx, 3*time.Minute)
			defer cancel()
			s.fetcher.RefreshFeedsConcurrent(ctx, targetIDs, 4)
			s.fetcher.ReleaseIdleMemory(s.baseCtx)
		}(append([]int64(nil), ids...))
	}
}

func (s *Server) handleBatchResubscribeFeeds(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	var body struct {
		Items []struct {
			// FeedID from client payload is ignored; ownership and matching are strictly scoped by user.ID + canonical feed URL.
			FeedID     int64  `json:"feed_id"`
			FeedURL    string `json:"feed_url"`
			Title      string `json:"title"`
			SiteURL    string `json:"site_url"`
			FolderName string `json:"folder_name"`
		} `json:"items"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if len(body.Items) > 500 {
		writeErr(w, http.StatusBadRequest, "一次最多重新订阅 500 个源")
		return
	}
	if len(body.Items) == 0 {
		writeJSON(w, http.StatusOK, map[string]any{
			"imported_feeds": 0,
			"restored_feeds": 0,
			"skipped_feeds":  0,
			"feed_ids":       []int64{},
		})
		return
	}

	type validatedItem struct {
		feedURL    string
		canonKey   string
		title      string
		siteURL    string
		folderName string
	}
	validated := make([]validatedItem, 0, len(body.Items))
	for _, item := range body.Items {
		feedURL := strings.TrimSpace(item.FeedURL)
		if feedURL == "" {
			continue
		}
		parsedURL, pErr := url.Parse(feedURL)
		scheme := ""
		if parsedURL != nil {
			scheme = strings.ToLower(parsedURL.Scheme)
		}
		if pErr != nil || (scheme != "http" && scheme != "https") || parsedURL.Host == "" {
			writeErr(w, http.StatusBadRequest, "无效的订阅源地址: "+feedURL)
			return
		}
		validated = append(validated, validatedItem{
			feedURL:    feedURL,
			canonKey:   opml.CanonicalFeedURLKey(feedURL),
			title:      strings.TrimSpace(item.Title),
			siteURL:    httputil.SafeExternalURL(item.SiteURL),
			folderName: strings.TrimSpace(item.FolderName),
		})
	}

	defaultInterval, _ := strconv.Atoi(s.store.GetSetting(r.Context(), "default_refresh_min"))
	if defaultInterval <= 0 {
		defaultInterval = 30
	}

	tx, err := s.store.DB.BeginTx(r.Context(), nil)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer func() { _ = tx.Rollback() }()

	type existingFeedInfo struct {
		id           int64
		unsubscribed bool
	}
	existingByKey := make(map[string]existingFeedInfo)
	fRows, err := tx.QueryContext(r.Context(), `
		SELECT id, feed_url, unsubscribed_at
		FROM feeds
		WHERE user_id = ?
		ORDER BY (unsubscribed_at IS NOT NULL) ASC, id ASC
	`, user.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	for fRows.Next() {
		var fid int64
		var fURL string
		var unsub sql.NullTime
		if scanErr := fRows.Scan(&fid, &fURL, &unsub); scanErr != nil {
			fRows.Close()
			writeErr(w, http.StatusInternalServerError, scanErr.Error())
			return
		}
		if key := opml.CanonicalFeedURLKey(fURL); key != "" {
			if _, exists := existingByKey[key]; !exists {
				existingByKey[key] = existingFeedInfo{id: fid, unsubscribed: unsub.Valid}
			}
		}
	}
	fRows.Close()
	if err := fRows.Err(); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}

	folderCache := make(map[string]int64)
	imported, restored := 0, 0
	skipped := len(body.Items) - len(validated)
	feedIDs := []int64{}

	for _, item := range validated {
		var folderID *int64
		if item.folderName != "" {
			if cachedID, ok := folderCache[item.folderName]; ok {
				folderID = &cachedID
			} else {
				var fid int64
				qErr := tx.QueryRowContext(r.Context(), `SELECT id FROM folders WHERE user_id = ? AND name = ?`, user.ID, item.folderName).Scan(&fid)
				if qErr == sql.ErrNoRows {
					insRes, iErr := tx.ExecContext(r.Context(), `INSERT INTO folders(user_id, name) VALUES (?, ?)`, user.ID, item.folderName)
					if iErr != nil {
						writeErr(w, http.StatusInternalServerError, iErr.Error())
						return
					}
					fid, _ = insRes.LastInsertId()
				} else if qErr != nil {
					writeErr(w, http.StatusInternalServerError, qErr.Error())
					return
				}
				folderCache[item.folderName] = fid
				folderID = &fid
			}
		}

		if existing, exists := existingByKey[item.canonKey]; exists {
			if !existing.unsubscribed {
				skipped++
				continue
			}
			if _, uErr := tx.ExecContext(r.Context(), `
				UPDATE feeds
				SET unsubscribed_at = NULL,
				    archived_at = NULL,
				    folder_id = COALESCE(?, folder_id),
				    next_fetch_at = NULL,
				    updated_at = CURRENT_TIMESTAMP
				WHERE id = ? AND user_id = ?
			`, folderID, existing.id, user.ID); uErr != nil {
				writeErr(w, http.StatusInternalServerError, uErr.Error())
				return
			}
			if _, hErr := tx.ExecContext(r.Context(), `DELETE FROM unsubscribed_feed_history WHERE user_id = ? AND canonical_url = ?`, user.ID, item.canonKey); hErr != nil {
				writeErr(w, http.StatusInternalServerError, hErr.Error())
				return
			}
			existing.unsubscribed = false
			existingByKey[item.canonKey] = existing
			restored++
			feedIDs = append(feedIDs, existing.id)
			continue
		}

		title := item.title
		if title == "" {
			title = item.feedURL
		}
		insRes, iErr := tx.ExecContext(r.Context(), `
			INSERT INTO feeds(user_id, folder_id, title, feed_url, site_url, refresh_interval_min)
			VALUES (?, ?, ?, ?, ?, ?)
		`, user.ID, folderID, title, item.feedURL, item.siteURL, defaultInterval)
		if iErr != nil {
			writeErr(w, http.StatusInternalServerError, iErr.Error())
			return
		}
		newID, _ := insRes.LastInsertId()
		if _, hErr := tx.ExecContext(r.Context(), `DELETE FROM unsubscribed_feed_history WHERE user_id = ? AND canonical_url = ?`, user.ID, item.canonKey); hErr != nil {
			writeErr(w, http.StatusInternalServerError, hErr.Error())
			return
		}
		existingByKey[item.canonKey] = existingFeedInfo{id: newID, unsubscribed: false}
		imported++
		feedIDs = append(feedIDs, newID)
	}

	if err := tx.Commit(); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}

	s.launchFeedsRefreshOrFallback(user.ID, feedIDs)

	writeJSON(w, http.StatusOK, map[string]any{
		"imported_feeds": imported,
		"restored_feeds": restored,
		"skipped_feeds":  skipped,
		"feed_ids":       feedIDs,
	})
}

func readOPMLUpload(w http.ResponseWriter, r *http.Request) (io.ReadCloser, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, 10<<20)
	ct := r.Header.Get("Content-Type")
	if strings.Contains(ct, "multipart/form-data") {
		if err := r.ParseMultipartForm(10 << 20); err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) || strings.Contains(err.Error(), "request body too large") {
				writeErr(w, http.StatusRequestEntityTooLarge, "上传文件过大（上限 10MB）")
				return nil, false
			}
			writeErr(w, http.StatusBadRequest, "invalid multipart upload")
			return nil, false
		}
		file, _, err := r.FormFile("file")
		if err != nil {
			writeErr(w, http.StatusBadRequest, "missing file field")
			return nil, false
		}
		return file, true
	}
	return r.Body, true
}

func (s *Server) handlePreviewOPML(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	reader, ok := readOPMLUpload(w, r)
	if !ok {
		return
	}
	defer reader.Close()

	res, err := opml.Preview(r.Context(), s.store, user.ID, reader)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) || strings.Contains(err.Error(), "request body too large") {
			writeErr(w, http.StatusRequestEntityTooLarge, "上传文件过大（上限 10MB）")
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleImportSelectedOPML(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	var body struct {
		Items []opml.SelectedFeedInput `json:"items"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if len(body.Items) > 1000 {
		writeErr(w, http.StatusBadRequest, "一次最多导入 1000 个订阅源")
		return
	}
	res, err := opml.ImportSelected(r.Context(), s.store, user.ID, body.Items)
	if err != nil {
		if errors.Is(err, opml.ErrInvalidFeedURL) {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.launchFeedsRefreshOrFallback(user.ID, res.NewFeedIDs)
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleImportOPML(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	reader, ok := readOPMLUpload(w, r)
	if !ok {
		return
	}
	defer reader.Close()

	deferParam := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("defer_unsubscribed")))
	deferUnsubscribed := deferParam == "true" || deferParam == "1"

	res, err := opml.ImportWithOptions(r.Context(), s.store, user.ID, reader, opml.ImportOptions{
		DeferUnsubscribed: deferUnsubscribed,
	})
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) || strings.Contains(err.Error(), "request body too large") {
			writeErr(w, http.StatusRequestEntityTooLarge, "上传文件过大（上限 10MB）")
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.launchFeedsRefreshOrFallback(user.ID, res.NewFeedIDs)
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleExportOPML(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	data, err := opml.Export(r.Context(), s.store, user.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="feedweir-subscriptions.opml"`)
	_, _ = w.Write(data)
}

func (s *Server) getFeedByID(ctx context.Context, userID, id int64) (*db.Feed, error) {
	var f db.Feed
	var autoFT, useProxy, isPinned, hasCookie int
	err := s.store.DB.QueryRowContext(ctx, `
		SELECT f.id, f.user_id, f.folder_id, f.title, f.feed_url, f.site_url, f.description, f.icon_url,
		       f.auto_fulltext, f.use_proxy, f.default_view, f.margin_notes_mode, f.is_pinned, f.archived_at, f.refresh_interval_min,
		       f.last_fetched_at, f.next_fetch_at, f.last_error, f.error_count,
		       f.scraper_selector, f.user_agent, (CASE WHEN f.request_cookie != '' THEN 1 ELSE 0 END) AS has_cookie,
		       (SELECT COUNT(*) FROM entries e WHERE e.feed_id = f.id AND e.user_id = f.user_id AND e.is_read = 0 AND e.archived_at IS NULL) AS unread_count,
		       (SELECT COUNT(*) FROM feed_archive_rules r WHERE r.feed_id = f.id AND r.user_id = f.user_id AND r.enabled = 1) AS archive_rules_count,
		       (SELECT COUNT(*) FROM entries e WHERE e.feed_id = f.id AND e.user_id = f.user_id AND e.archived_at IS NOT NULL) AS archived_entry_count,
		       f.unsubscribed_at, f.created_at, f.updated_at
		FROM feeds f WHERE f.id = ? AND f.user_id = ?
	`, id, userID).Scan(
		&f.ID, &f.UserID, &f.FolderID, &f.Title, &f.FeedURL, &f.SiteURL, &f.Description, &f.IconURL,
		&autoFT, &useProxy, &f.DefaultView, &f.MarginNotesMode, &isPinned, &f.ArchivedAt, &f.RefreshIntervalMin,
		&f.LastFetchedAt, &f.NextFetchAt, &f.LastError, &f.ErrorCount,
		&f.ScraperSelector, &f.UserAgent, &hasCookie, &f.UnreadCount, &f.ArchiveRulesCount, &f.ArchivedEntryCount, &f.UnsubscribedAt, &f.CreatedAt, &f.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	f.AutoFulltext = autoFT != 0
	f.UseProxy = useProxy != 0
	f.IsArchived = f.ArchivedAt != nil
	f.IsPinned = isPinned != 0 && !f.IsArchived
	f.HasCookie = hasCookie != 0
	f.PublicID = s.store.EncodeFeedPublicID(ctx, f.UserID, f.ID)
	return &f, nil
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
