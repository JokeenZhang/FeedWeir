package api

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/feedweir/feedweir/internal/db"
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

func (s *Server) listFeedsForUser(ctx context.Context, userID int64) ([]db.Feed, int, int, error) {
	rows, err := s.store.DB.QueryContext(ctx, `
		SELECT f.id, f.user_id, f.folder_id, f.title, f.feed_url, f.site_url, f.description, f.icon_url,
		       f.auto_fulltext, f.use_proxy, f.default_view, f.margin_notes_mode, f.is_pinned, f.refresh_interval_min,
		       f.last_fetched_at, f.next_fetch_at, f.last_error, f.error_count,
		       f.scraper_selector, f.user_agent, (CASE WHEN f.request_cookie != '' THEN 1 ELSE 0 END) AS has_cookie,
		       (SELECT COUNT(*) FROM entries e WHERE e.feed_id = f.id AND e.user_id = f.user_id AND e.is_read = 0) AS unread_count,
		       f.created_at, f.updated_at
		FROM feeds f
		WHERE f.user_id = ? AND f.unsubscribed_at IS NULL
		ORDER BY f.is_pinned DESC, f.title COLLATE NOCASE ASC, f.id ASC
	`, userID)
	if err != nil {
		return nil, 0, 0, err
	}
	defer rows.Close()
	feeds := []db.Feed{}
	for rows.Next() {
		var f db.Feed
		var autoFT, useProxy, isPinned, hasCookie int
		if err := rows.Scan(
			&f.ID, &f.UserID, &f.FolderID, &f.Title, &f.FeedURL, &f.SiteURL, &f.Description, &f.IconURL,
			&autoFT, &useProxy, &f.DefaultView, &f.MarginNotesMode, &isPinned, &f.RefreshIntervalMin,
			&f.LastFetchedAt, &f.NextFetchAt, &f.LastError, &f.ErrorCount,
			&f.ScraperSelector, &f.UserAgent, &hasCookie, &f.UnreadCount, &f.CreatedAt, &f.UpdatedAt,
		); err != nil {
			return nil, 0, 0, err
		}
		f.AutoFulltext = autoFT != 0
		f.UseProxy = useProxy != 0
		f.IsPinned = isPinned != 0
		f.HasCookie = hasCookie != 0
		feeds = append(feeds, f)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, 0, err
	}

	var totalUnread, readLaterCount int
	_ = s.store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM entries WHERE user_id = ? AND is_read = 0`, userID).Scan(&totalUnread)
	_ = s.store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM entries WHERE user_id = ? AND is_read_later = 1`, userID).Scan(&readLaterCount)
	return feeds, totalUnread, readLaterCount, nil
}

func (s *Server) handleListFeeds(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	feeds, totalUnread, readLaterCount, err := s.listFeedsForUser(r.Context(), user.ID)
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

	// Check canonical duplicate across active/unsubscribed feeds for this user (prefer active rows).
	canonKey := opml.CanonicalFeedURLKey(feedURL)
	var existingID int64
	var existingUnsub sql.NullTime
	existingRows, qErr := s.store.DB.QueryContext(r.Context(), `
		SELECT id, feed_url, unsubscribed_at
		FROM feeds
		WHERE user_id = ?
		ORDER BY (unsubscribed_at IS NOT NULL) ASC, id ASC
	`, user.ID)
	if qErr != nil {
		writeErr(w, http.StatusInternalServerError, qErr.Error())
		return
	}
	for existingRows.Next() {
		var eid int64
		var eurl string
		var unsub sql.NullTime
		if scanErr := existingRows.Scan(&eid, &eurl, &unsub); scanErr != nil {
			existingRows.Close()
			writeErr(w, http.StatusInternalServerError, scanErr.Error())
			return
		}
		if opml.CanonicalFeedURLKey(eurl) == canonKey {
			existingID = eid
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
			writeErr(w, http.StatusConflict, "该订阅源已存在")
			return
		}
		// Restore previously unsubscribed feed in place while preserving its historical entries.
		titleArg := strings.TrimSpace(body.Title)
		siteArg := strings.TrimSpace(body.SiteURL)
		selArg := strings.TrimSpace(body.ScraperSelector)
		uaArg := strings.TrimSpace(body.UserAgent)
		cookieArg := strings.TrimSpace(body.RequestCookie)
		if _, uErr := s.store.DB.ExecContext(r.Context(), `
			UPDATE feeds
			SET unsubscribed_at = NULL,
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
	`, user.ID, body.FolderID, title, feedURL, strings.TrimSpace(body.SiteURL), boolToInt(body.AutoFulltext), boolToInt(body.UseProxy), defaultView, marginNotesMode, interval, strings.TrimSpace(body.ScraperSelector), strings.TrimSpace(body.UserAgent), strings.TrimSpace(body.RequestCookie))
	if err != nil {
		writeErr(w, http.StatusConflict, "该订阅源已存在或参数无效")
		return
	}
	id, _ := res.LastInsertId()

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
		if _, err := tx.ExecContext(r.Context(), `UPDATE feeds SET is_pinned = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ? AND user_id = ?`, boolToInt(*body.IsPinned), id, user.ID); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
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
		       (SELECT COUNT(*) FROM entries e WHERE e.feed_id = f.id AND e.user_id = f.user_id AND e.is_read = 0) AS unread_count,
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
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error(), "feed": feed})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"inserted": n, "feed": feed})
}

func (s *Server) handleRefreshAllFeeds(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	if _, loaded := s.refreshingUsers.LoadOrStore(user.ID, struct{}{}); loaded {
		writeJSON(w, http.StatusAccepted, map[string]any{"queued": 0, "already_running": true})
		return
	}
	rows, err := s.store.DB.QueryContext(r.Context(), `SELECT id FROM feeds WHERE user_id = ? AND unsubscribed_at IS NULL`, user.ID)
	if err != nil {
		s.refreshingUsers.Delete(user.ID)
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
	if len(ids) == 0 {
		s.refreshingUsers.Delete(user.ID)
		writeJSON(w, http.StatusAccepted, map[string]any{"queued": 0})
		return
	}

	s.bgWG.Add(1)
	go func() {
		defer s.bgWG.Done()
		defer s.refreshingUsers.Delete(user.ID)
		ctx, cancel := context.WithTimeout(s.baseCtx, 3*time.Minute)
		defer cancel()
		s.fetcher.RefreshFeedsConcurrent(ctx, ids, 6)
	}()

	writeJSON(w, http.StatusAccepted, map[string]any{"queued": len(ids)})
}

func (s *Server) handleImportOPML(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 10<<20)
	var reader io.Reader
	ct := r.Header.Get("Content-Type")
	if strings.Contains(ct, "multipart/form-data") {
		if err := r.ParseMultipartForm(10 << 20); err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) || strings.Contains(err.Error(), "request body too large") {
				writeErr(w, http.StatusRequestEntityTooLarge, "上传文件过大（上限 10MB）")
				return
			}
			writeErr(w, http.StatusBadRequest, "invalid multipart upload")
			return
		}
		file, _, err := r.FormFile("file")
		if err != nil {
			writeErr(w, http.StatusBadRequest, "missing file field")
			return
		}
		defer file.Close()
		reader = file
	} else {
		defer r.Body.Close()
		reader = r.Body
	}

	res, err := opml.Import(r.Context(), s.store, user.ID, reader)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) || strings.Contains(err.Error(), "request body too large") {
			writeErr(w, http.StatusRequestEntityTooLarge, "上传文件过大（上限 10MB）")
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if len(res.NewFeedIDs) > 0 {
		s.bgWG.Add(1)
		go func(ids []int64) {
			defer s.bgWG.Done()
			ctx, cancel := context.WithTimeout(s.baseCtx, 3*time.Minute)
			defer cancel()
			s.fetcher.RefreshFeedsConcurrent(ctx, ids, 6)
		}(res.NewFeedIDs)
	}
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
		       f.auto_fulltext, f.use_proxy, f.default_view, f.margin_notes_mode, f.is_pinned, f.refresh_interval_min,
		       f.last_fetched_at, f.next_fetch_at, f.last_error, f.error_count,
		       f.scraper_selector, f.user_agent, (CASE WHEN f.request_cookie != '' THEN 1 ELSE 0 END) AS has_cookie,
		       (SELECT COUNT(*) FROM entries e WHERE e.feed_id = f.id AND e.user_id = f.user_id AND e.is_read = 0) AS unread_count,
		       f.unsubscribed_at, f.created_at, f.updated_at
		FROM feeds f WHERE f.id = ? AND f.user_id = ?
	`, id, userID).Scan(
		&f.ID, &f.UserID, &f.FolderID, &f.Title, &f.FeedURL, &f.SiteURL, &f.Description, &f.IconURL,
		&autoFT, &useProxy, &f.DefaultView, &f.MarginNotesMode, &isPinned, &f.RefreshIntervalMin,
		&f.LastFetchedAt, &f.NextFetchAt, &f.LastError, &f.ErrorCount,
		&f.ScraperSelector, &f.UserAgent, &hasCookie, &f.UnreadCount, &f.UnsubscribedAt, &f.CreatedAt, &f.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	f.AutoFulltext = autoFT != 0
	f.UseProxy = useProxy != 0
	f.IsPinned = isPinned != 0
	f.HasCookie = hasCookie != 0
	return &f, nil
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
