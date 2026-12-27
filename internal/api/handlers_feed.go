package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/feedweir/feedweir/internal/applog"
	"github.com/feedweir/feedweir/internal/db"
	"github.com/feedweir/feedweir/internal/jobs"
	"github.com/feedweir/feedweir/internal/opml"
	"github.com/feedweir/feedweir/internal/readability"
	"github.com/feedweir/feedweir/internal/service"
)

func (s *Server) handleListFolders(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	list, err := s.folders.List(r.Context(), user.ID)
	if err != nil {
		writeServiceErr(w, err)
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
	f, err := s.folders.Create(r.Context(), user.ID, body.Name, body.SortOrder)
	if err != nil {
		writeServiceErr(w, err)
		return
	}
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
	f, err := s.folders.Update(r.Context(), user.ID, id, body.Name, body.SortOrder)
	if err != nil {
		writeServiceErr(w, err)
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
	if err := s.folders.Delete(r.Context(), user.ID, id); err != nil {
		writeServiceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleListFeeds(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	feeds, counts, err := s.feeds.ListWithCounts(r.Context(), user.ID)
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	annotationsCount, err := s.store.CountUserAnnotations(r.Context(), user.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"feeds":             feeds,
		"total_unread":      counts.TotalUnread,
		"read_later_count":  counts.ReadLaterCount,
		"pinned_unread":     counts.PinnedUnread,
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
	created, err := s.feeds.CreateOrReactivate(r.Context(), user.ID, db.FeedCreateParams{
		FolderID:           body.FolderID,
		Title:              body.Title,
		FeedURL:            feedURL,
		SiteURL:            body.SiteURL,
		AutoFulltext:       body.AutoFulltext,
		UseProxy:           body.UseProxy,
		DefaultView:        defaultView,
		MarginNotesMode:    marginNotesMode,
		RefreshIntervalMin: body.RefreshIntervalMin,
		ScraperSelector:    body.ScraperSelector,
		UserAgent:          body.UserAgent,
		RequestCookie:      body.RequestCookie,
	})
	if err != nil {
		writeServiceErr(w, err)
		return
	}

	fetchCtx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	_, _ = s.fetcher.FetchFeed(fetchCtx, created.Feed.ID)
	cancel()

	feed, err := s.feeds.Get(r.Context(), user.ID, created.Feed.ID)
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	status := http.StatusCreated
	if created.Reactivated {
		status = http.StatusOK
	}
	writeJSON(w, status, feed)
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

	feed, err := s.feeds.Update(r.Context(), user.ID, id, db.FeedPatch{
		Title:              body.Title,
		FolderID:           body.FolderID,
		ClearFolder:        body.ClearFolder,
		AutoFulltext:       body.AutoFulltext,
		UseProxy:           body.UseProxy,
		DefaultView:        body.DefaultView,
		MarginNotesMode:    body.MarginNotesMode,
		IsPinned:           body.IsPinned,
		IsArchived:         body.IsArchived,
		RefreshIntervalMin: body.RefreshIntervalMin,
		ScraperSelector:    body.ScraperSelector,
		UserAgent:          body.UserAgent,
		RequestCookie:      body.RequestCookie,
		ClearCookie:        body.ClearCookie,
	})
	if err != nil {
		writeServiceErr(w, err)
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
	if err := s.feeds.Delete(r.Context(), user.ID, id, cleanup); err != nil {
		writeServiceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "cleanup": cleanup})
}

func (s *Server) handleListUnsubscribedFeeds(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	list, err := s.feeds.ListUnsubscribed(r.Context(), user.ID)
	if err != nil {
		writeServiceErr(w, err)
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
	feed, err := s.feeds.Restore(r.Context(), user.ID, id)
	if err != nil {
		if errors.Is(err, service.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "unsubscribed feed not found")
			return
		}
		writeServiceErr(w, err)
		return
	}
	s.jobs.Go(func() {
		ctx, cancel := context.WithTimeout(s.baseCtx, 20*time.Second)
		defer cancel()
		_, _ = s.fetcher.FetchFeed(ctx, id)
	})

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
	existing, err := s.feeds.Get(r.Context(), user.ID, id)
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	if existing.UnsubscribedAt != nil {
		writeErr(w, http.StatusBadRequest, "该订阅源已退订，请先恢复订阅")
		return
	}
	n, err := s.fetcher.FetchFeed(r.Context(), id)
	feed, _ := s.feeds.Get(r.Context(), user.ID, id)
	if err != nil {
		setRecordedError(w, err.Error())
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error(), "feed": feed})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"inserted": n, "feed": feed})
}

type userRefreshStatus = jobs.RefreshStatus

func (s *Server) onScheduledRefreshStart(userID int64, total int) {
	s.jobs.StartScheduledRefresh(userID, total)
}

func (s *Server) onScheduledRefreshItemDone(userID int64, inserted int, fetchErr error) {
	s.jobs.RecordScheduledRefreshItem(userID, inserted, fetchErr)
}

func (s *Server) onScheduledRefreshFinish(userID int64) {
	s.jobs.FinishScheduledRefresh(userID)
}

func (s *Server) isUserRefreshRunning(userID int64) bool {
	return s.jobs.IsRefreshRunning(userID)
}

func (s *Server) startUserRefreshJob(userID int64, ids []int64) (queued int, alreadyRunning bool) {
	if len(ids) == 0 {
		return 0, false
	}
	now := time.Now().UTC()
	job, started := s.jobs.TryStartManualRefresh(userID, len(ids), now)
	if !started {
		return 0, true
	}

	targetIDs := append([]int64(nil), ids...)
	activeJob := job
	s.jobs.Go(func() {
		defer func() {
			doneAt := time.Now().UTC()
			fin := s.jobs.FinishManualRefresh(activeJob, doneAt)
			applog.L("fetcher").Info("manual refresh-all completed",
				"user_id", userID,
				"total", fin.Total,
				"succeeded", fin.Succeeded,
				"failed", fin.Failed,
				"new_entries", fin.NewEntries,
				"duration_ms", doneAt.Sub(now).Milliseconds(),
			)
		}()
		ctx, cancel := context.WithTimeout(s.baseCtx, 3*time.Minute)
		defer cancel()
		s.fetcher.RefreshFeedsConcurrentWithProgress(ctx, targetIDs, 4, func(_ int64, inserted int, fetchErr error) {
			s.jobs.RecordManualRefreshItem(activeJob, inserted, fetchErr)
		})
		s.fetcher.ReleaseIdleMemory(s.baseCtx)
	})

	return len(ids), false
}

func (s *Server) handleGetRefreshStatus(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, s.jobs.GetRefreshStatus(user.ID))
}

func (s *Server) handleRefreshAllFeeds(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	if s.jobs.IsRefreshRunning(user.ID) {
		writeJSON(w, http.StatusAccepted, map[string]any{"queued": 0, "already_running": true})
		return
	}

	ids, err := s.feeds.ActiveFeedIDs(r.Context(), user.ID)
	if err != nil {
		writeServiceErr(w, err)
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
	feed, err := s.feeds.Get(r.Context(), user.ID, feedID)
	if err != nil {
		writeServiceErr(w, err)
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

	if s.jobs.IsBackfillActive(feedID) {
		writeJSON(w, http.StatusAccepted, map[string]any{"queued": 0, "already_running": true})
		return
	}

	entryIDs, err := s.entries.ListBackfillFulltextIDs(r.Context(), user.ID, feedID, limit)
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	if len(entryIDs) == 0 {
		writeJSON(w, http.StatusOK, map[string]any{"queued": 0, "already_running": false})
		return
	}

	if !s.jobs.TryAcquireBackfill(feedID) {
		writeJSON(w, http.StatusAccepted, map[string]any{"queued": 0, "already_running": true})
		return
	}

	uid := user.ID
	fid := feedID
	bfIDs := entryIDs
	s.jobs.Go(func() {
		defer s.jobs.ReleaseBackfill(fid)
		ctx, cancel := context.WithTimeout(s.baseCtx, 5*time.Minute)
		defer cancel()
		succeeded, failed := s.fetcher.BackfillFeedEntriesFulltext(ctx, uid, fid, bfIDs)
		s.fetcher.ReleaseIdleMemory(s.baseCtx)
		applog.L("fetcher").Info("feed fulltext backfill completed", "user_id", uid, "feed_id", fid, "queued", len(bfIDs), "succeeded", succeeded, "failed", failed)
	})

	writeJSON(w, http.StatusAccepted, map[string]any{"queued": len(entryIDs), "already_running": false})
}

func (s *Server) launchFeedsRefreshOrFallback(userID int64, ids []int64) {
	if len(ids) == 0 {
		return
	}
	_, alreadyRunning := s.startUserRefreshJob(userID, ids)
	if alreadyRunning {
		targetIDs := append([]int64(nil), ids...)
		s.jobs.Go(func() {
			ctx, cancel := context.WithTimeout(s.baseCtx, 3*time.Minute)
			defer cancel()
			s.fetcher.RefreshFeedsConcurrent(ctx, targetIDs, 4)
			s.fetcher.ReleaseIdleMemory(s.baseCtx)
		})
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
	items := make([]db.ResubscribeItem, 0, len(body.Items))
	for _, it := range body.Items {
		items = append(items, db.ResubscribeItem{
			FeedURL:    it.FeedURL,
			Title:      it.Title,
			SiteURL:    it.SiteURL,
			FolderName: it.FolderName,
		})
	}
	res, err := s.feeds.BatchResubscribe(r.Context(), user.ID, items)
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	s.launchFeedsRefreshOrFallback(user.ID, res.FeedIDs)

	writeJSON(w, http.StatusOK, map[string]any{
		"imported_feeds": res.Imported,
		"restored_feeds": res.Restored,
		"skipped_feeds":  res.Skipped,
		"feed_ids":       res.FeedIDs,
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
	return s.store.GetFeedByIDForUser(ctx, userID, id)
}
