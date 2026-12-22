package api

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/feedweir/feedweir/internal/applog"
	"github.com/feedweir/feedweir/internal/db"
	"github.com/feedweir/feedweir/internal/fetcher"
	"github.com/feedweir/feedweir/internal/media"
)

const (
	recoveryMaxFulltextEntries = 200
	recoveryMaxMediaEntries    = 300
	recoveryMaxFailedFeeds     = 50
)

type recoveryFailedFeed struct {
	FeedID int64  `json:"feed_id"`
	Title  string `json:"title"`
	Error  string `json:"error"`
}

type userRecoveryStatus struct {
	Running               bool                 `json:"running"`
	Phase                 string               `json:"phase"`
	Window                string               `json:"window"`
	FeedScope             string               `json:"feed_scope"`
	IgnoreCache           bool                 `json:"ignore_cache"`
	FeedsTotal            int                  `json:"feeds_total"`
	FeedsCompleted        int                  `json:"feeds_completed"`
	FeedsSucceeded        int                  `json:"feeds_succeeded"`
	FeedsFailed           int                  `json:"feeds_failed"`
	NewEntries            int                  `json:"new_entries"`
	FulltextTotal         int                  `json:"fulltext_total"`
	FulltextCompleted     int                  `json:"fulltext_completed"`
	FulltextSucceeded     int                  `json:"fulltext_succeeded"`
	FulltextFailed        int                  `json:"fulltext_failed"`
	MediaEntriesTotal     int                  `json:"media_entries_total"`
	MediaEntriesCompleted int                  `json:"media_entries_completed"`
	MediaEntriesRecovered int                  `json:"media_entries_recovered"`
	MediaImagesDownloaded int                  `json:"media_images_downloaded"`
	MediaImagesFailed     int                  `json:"media_images_failed"`
	FailedFeeds           []recoveryFailedFeed `json:"failed_feeds,omitempty"`
	StartedAt             *time.Time           `json:"started_at,omitempty"`
	FinishedAt            *time.Time           `json:"finished_at,omitempty"`
	LastError             string               `json:"last_error,omitempty"`
}

func cloneRecoveryStatus(job *userRecoveryStatus) userRecoveryStatus {
	if job == nil {
		return userRecoveryStatus{Phase: "idle"}
	}
	snap := *job
	if len(job.FailedFeeds) > 0 {
		snap.FailedFeeds = append([]recoveryFailedFeed(nil), job.FailedFeeds...)
	}
	return snap
}

func recoveryWindowClause(window string) string {
	switch window {
	case "7d":
		return `(e.created_at >= datetime('now', '-7 days') OR e.published_at >= datetime('now', '-7 days'))`
	case "unread":
		return `e.is_read = 0`
	default:
		return `(e.created_at >= datetime('now', '-24 hours') OR e.published_at >= datetime('now', '-24 hours'))`
	}
}

func (s *Server) handleGetRecoveryStatus(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	s.recoveryMu.Lock()
	snap := cloneRecoveryStatus(s.recoveryJobs[user.ID])
	s.recoveryMu.Unlock()
	writeJSON(w, http.StatusOK, snap)
}

func (s *Server) handleRunRecovery(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	var body struct {
		Window          string `json:"window"`
		FeedScope       string `json:"feed_scope"`
		RefreshFeeds    *bool  `json:"refresh_feeds"`
		IgnoreCache     bool   `json:"ignore_cache"`
		BackfillMedia   *bool  `json:"backfill_media"`
		BackfillFulltext *bool `json:"backfill_fulltext"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		if err := decodeJSON(r, &body); err != nil {
			writeErr(w, http.StatusBadRequest, "invalid JSON")
			return
		}
	}

	window := strings.ToLower(strings.TrimSpace(body.Window))
	if window == "" {
		window = "24h"
	}
	if window != "24h" && window != "7d" && window != "unread" {
		writeErr(w, http.StatusBadRequest, "window 仅支持 24h / 7d / unread")
		return
	}

	feedScope := strings.ToLower(strings.TrimSpace(body.FeedScope))
	if feedScope == "" {
		feedScope = "all"
	}
	if feedScope != "all" && feedScope != "failed" {
		writeErr(w, http.StatusBadRequest, "feed_scope 仅支持 all / failed")
		return
	}

	refreshFeeds := true
	if body.RefreshFeeds != nil {
		refreshFeeds = *body.RefreshFeeds
	}
	backfillMedia := true
	if body.BackfillMedia != nil {
		backfillMedia = *body.BackfillMedia
	}
	backfillFulltext := true
	if body.BackfillFulltext != nil {
		backfillFulltext = *body.BackfillFulltext
	}
	if !refreshFeeds && !backfillMedia && !backfillFulltext {
		writeErr(w, http.StatusBadRequest, "请至少选择一项恢复操作")
		return
	}

	now := time.Now().UTC()
	s.recoveryMu.Lock()
	if cur, exists := s.recoveryJobs[user.ID]; exists && cur != nil && cur.Running {
		snap := cloneRecoveryStatus(cur)
		s.recoveryMu.Unlock()
		writeJSON(w, http.StatusAccepted, map[string]any{
			"already_running": true,
			"status":          snap,
		})
		return
	}
	job := &userRecoveryStatus{
		Running:     true,
		Phase:       "queued",
		Window:      window,
		FeedScope:   feedScope,
		IgnoreCache: body.IgnoreCache,
		StartedAt:   &now,
	}
	s.recoveryJobs[user.ID] = job
	snap := cloneRecoveryStatus(job)
	s.recoveryMu.Unlock()

	s.bgWG.Add(1)
	go s.runRecoveryJob(user.ID, job, window, feedScope, refreshFeeds, body.IgnoreCache, backfillFulltext, backfillMedia, now)

	writeJSON(w, http.StatusAccepted, map[string]any{
		"already_running": false,
		"status":          snap,
	})
}

func (s *Server) runRecoveryJob(
	userID int64,
	job *userRecoveryStatus,
	window, feedScope string,
	refreshFeeds, ignoreCache, backfillFulltext, backfillMedia bool,
	startedAt time.Time,
) {
	defer s.bgWG.Done()
	ctx, cancel := context.WithTimeout(s.baseCtx, 15*time.Minute)
	defer cancel()

	finishErr := ""
	defer func() {
		doneAt := time.Now().UTC()
		s.recoveryMu.Lock()
		job.Running = false
		job.FinishedAt = &doneAt
		if finishErr != "" {
			job.Phase = "failed"
			job.LastError = applog.RedactString(finishErr)
		} else if ctx.Err() != nil {
			job.Phase = "failed"
			job.LastError = "恢复任务超时或已取消"
		} else {
			job.Phase = "done"
		}
		final := cloneRecoveryStatus(job)
		s.recoveryMu.Unlock()

		applog.L("recovery").Info("unified recovery completed",
			"user_id", userID,
			"window", window,
			"feed_scope", feedScope,
			"ignore_cache", ignoreCache,
			"phase", final.Phase,
			"feeds_total", final.FeedsTotal,
			"feeds_succeeded", final.FeedsSucceeded,
			"feeds_failed", final.FeedsFailed,
			"new_entries", final.NewEntries,
			"fulltext_total", final.FulltextTotal,
			"fulltext_succeeded", final.FulltextSucceeded,
			"fulltext_failed", final.FulltextFailed,
			"media_entries_total", final.MediaEntriesTotal,
			"media_entries_recovered", final.MediaEntriesRecovered,
			"media_images_downloaded", final.MediaImagesDownloaded,
			"media_images_failed", final.MediaImagesFailed,
			"duration_ms", doneAt.Sub(startedAt).Milliseconds(),
		)
	}()

	// Stage 1: Reset backoff and refresh feeds
	if refreshFeeds && ctx.Err() == nil {
		s.recoveryMu.Lock()
		job.Phase = "feeds"
		s.recoveryMu.Unlock()

		query := `SELECT id, title FROM feeds WHERE user_id = ? AND unsubscribed_at IS NULL AND ` + db.ExcludeVirtualFeedSQL
		if feedScope == "failed" {
			query += ` AND (error_count > 0 OR last_error != '')`
		}
		rows, err := s.store.DB.QueryContext(ctx, query, userID)
		if err != nil {
			finishErr = err.Error()
			return
		}
		var feedIDs []int64
		feedTitles := make(map[int64]string)
		for rows.Next() {
			var id int64
			var title string
			if scanErr := rows.Scan(&id, &title); scanErr == nil {
				feedIDs = append(feedIDs, id)
				feedTitles[id] = title
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			finishErr = err.Error()
			return
		}

		if len(feedIDs) > 0 {
			if feedScope == "failed" {
				_, _ = s.store.DB.ExecContext(ctx,
					`UPDATE feeds SET next_fetch_at = NULL WHERE user_id = ? AND unsubscribed_at IS NULL AND `+db.ExcludeVirtualFeedSQL+` AND (error_count > 0 OR last_error != '')`,
					userID,
				)
			} else {
				_, _ = s.store.DB.ExecContext(ctx,
					`UPDATE feeds SET next_fetch_at = NULL WHERE user_id = ? AND unsubscribed_at IS NULL AND `+db.ExcludeVirtualFeedSQL,
					userID,
				)
			}
			s.recoveryMu.Lock()
			job.FeedsTotal = len(feedIDs)
			s.recoveryMu.Unlock()

			s.fetcher.RefreshFeedsConcurrentWithOptions(
				ctx,
				feedIDs,
				6,
				fetcher.FetchOptions{IgnoreCache: ignoreCache},
				func(feedID int64, inserted int, fetchErr error) {
					s.recoveryMu.Lock()
					job.FeedsCompleted++
					if fetchErr != nil {
						job.FeedsFailed++
						if len(job.FailedFeeds) < recoveryMaxFailedFeeds {
							job.FailedFeeds = append(job.FailedFeeds, recoveryFailedFeed{
								FeedID: feedID,
								Title:  feedTitles[feedID],
								Error:  applog.RedactError(fetchErr),
							})
						}
					} else {
						job.FeedsSucceeded++
						if inserted > 0 {
							job.NewEntries += inserted
						}
					}
					s.recoveryMu.Unlock()
				},
			)
		}
	}

	windowClause := recoveryWindowClause(window)

	// Stage 2: Backfill missing fulltext for auto_fulltext feeds
	if backfillFulltext && ctx.Err() == nil {
		s.recoveryMu.Lock()
		job.Phase = "fulltext"
		s.recoveryMu.Unlock()

		rows, err := s.store.DB.QueryContext(ctx, `
			SELECT e.id, e.feed_id
			FROM entries e
			JOIN feeds f ON f.id = e.feed_id
			WHERE e.user_id = ?
			  AND f.unsubscribed_at IS NULL
			  AND f.auto_fulltext = 1
			  AND e.has_fulltext = 0
			  AND e.url != ''
			  AND `+windowClause+`
			ORDER BY e.published_at DESC, e.id DESC
			LIMIT ?
		`, userID, recoveryMaxFulltextEntries)
		if err != nil {
			finishErr = err.Error()
			return
		}
		grouped := make(map[int64][]int64)
		var feedOrder []int64
		totalFT := 0
		for rows.Next() {
			var eid, fid int64
			if scanErr := rows.Scan(&eid, &fid); scanErr == nil {
				if _, exists := grouped[fid]; !exists {
					feedOrder = append(feedOrder, fid)
				}
				grouped[fid] = append(grouped[fid], eid)
				totalFT++
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			finishErr = err.Error()
			return
		}

		s.recoveryMu.Lock()
		job.FulltextTotal = totalFT
		s.recoveryMu.Unlock()

		for _, fid := range feedOrder {
			if ctx.Err() != nil {
				break
			}
			s.fetcher.BackfillFeedEntriesFulltextWithProgress(ctx, userID, fid, grouped[fid], func(_ int64, ok bool) {
				s.recoveryMu.Lock()
				job.FulltextCompleted++
				if ok {
					job.FulltextSucceeded++
				} else {
					job.FulltextFailed++
				}
				s.recoveryMu.Unlock()
			})
		}
	}

	// Stage 3: Backfill missing images without setting is_media_pinned
	if backfillMedia && ctx.Err() == nil && s.media != nil {
		s.recoveryMu.Lock()
		job.Phase = "media"
		s.recoveryMu.Unlock()

		rows, err := s.store.DB.QueryContext(ctx, `
			SELECT e.id, e.content_html, e.fulltext_html, e.thumbnail_url, COALESCE(f.use_proxy, 0)
			FROM entries e
			LEFT JOIN feeds f ON f.id = e.feed_id
			WHERE e.user_id = ?
			  AND (e.content_html LIKE '%http%' OR e.fulltext_html LIKE '%http%' OR e.thumbnail_url LIKE 'http%')
			  AND `+windowClause+`
			ORDER BY e.published_at DESC, e.id DESC
			LIMIT ?
		`, userID, recoveryMaxMediaEntries)
		if err != nil {
			finishErr = err.Error()
			return
		}
		type mediaCandidate struct {
			entryID  int64
			useProxy bool
		}
		var candidates []mediaCandidate
		for rows.Next() {
			var eid int64
			var contentHTML, fulltextHTML, thumbURL string
			var useProxy int
			if scanErr := rows.Scan(&eid, &contentHTML, &fulltextHTML, &thumbURL, &useProxy); scanErr != nil {
				continue
			}
			if media.HasUnarchivedExternalMedia(contentHTML, fulltextHTML, thumbURL) {
				candidates = append(candidates, mediaCandidate{entryID: eid, useProxy: useProxy != 0})
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			finishErr = err.Error()
			return
		}

		s.recoveryMu.Lock()
		job.MediaEntriesTotal = len(candidates)
		s.recoveryMu.Unlock()

		if len(candidates) > 0 {
			ch := make(chan mediaCandidate, len(candidates))
			for _, c := range candidates {
				ch <- c
			}
			close(ch)

			const mediaWorkers = 3
			var wg sync.WaitGroup
			for i := 0; i < mediaWorkers; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					for item := range ch {
						if ctx.Err() != nil {
							return
						}
						entryCtx, entryCancel := context.WithTimeout(ctx, 45*time.Second)
						initialProxy, fallbackProxy := s.resolveRequestProxy(entryCtx, item.useProxy)
						stats, archErr := s.media.ArchiveEntryMediaDetailed(entryCtx, item.entryID, initialProxy, fallbackProxy, s.cfg.AllowPrivateFeeds)
						entryCancel()
						if archErr != nil && ctx.Err() == nil {
							applog.L("media").Warn("recovery media archive failed", "entry_id", item.entryID, "error", applog.RedactError(archErr))
						}
						s.recoveryMu.Lock()
						job.MediaEntriesCompleted++
						if stats.Downloaded > 0 {
							job.MediaEntriesRecovered++
						}
						job.MediaImagesDownloaded += stats.Downloaded
						job.MediaImagesFailed += stats.Failed
						s.recoveryMu.Unlock()
					}
				}()
			}
			wg.Wait()
		}
	}
}
