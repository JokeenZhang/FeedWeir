package api

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/feedweir/feedweir/internal/applog"
	"github.com/feedweir/feedweir/internal/fetcher"
	"github.com/feedweir/feedweir/internal/jobs"
	"github.com/feedweir/feedweir/internal/media"
)

const (
	recoveryMaxFulltextEntries = 200
	recoveryMaxMediaEntries    = 300
	recoveryMaxFailedFeeds     = jobs.MaxRecoveryFailedFeeds
)

type recoveryFailedFeed = jobs.RecoveryFailedFeed
type userRecoveryStatus = jobs.RecoveryStatus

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
	writeJSON(w, http.StatusOK, s.jobs.GetRecoveryStatus(user.ID))
}

func (s *Server) handleRunRecovery(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	var body struct {
		Window           string `json:"window"`
		FeedScope        string `json:"feed_scope"`
		RefreshFeeds     *bool  `json:"refresh_feeds"`
		IgnoreCache      bool   `json:"ignore_cache"`
		BackfillMedia    *bool  `json:"backfill_media"`
		BackfillFulltext *bool  `json:"backfill_fulltext"`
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
	job, snap, started := s.jobs.TryStartRecovery(user.ID, userRecoveryStatus{
		Running:     true,
		Phase:       "queued",
		Window:      window,
		FeedScope:   feedScope,
		IgnoreCache: body.IgnoreCache,
		StartedAt:   &now,
	})
	if !started {
		writeJSON(w, http.StatusAccepted, map[string]any{
			"already_running": true,
			"status":          snap,
		})
		return
	}

	s.jobs.Go(func() {
		s.runRecoveryJob(user.ID, job, window, feedScope, refreshFeeds, body.IgnoreCache, backfillFulltext, backfillMedia, now)
	})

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
	ctx, cancel := context.WithTimeout(s.baseCtx, 15*time.Minute)
	defer cancel()

	finishErr := ""
	defer func() {
		doneAt := time.Now().UTC()
		final := s.jobs.UpdateRecovery(job, func(j *userRecoveryStatus) {
			j.Running = false
			j.FinishedAt = &doneAt
			if finishErr != "" {
				j.Phase = "failed"
				j.LastError = applog.RedactString(finishErr)
			} else if ctx.Err() != nil {
				j.Phase = "failed"
				j.LastError = "恢复任务超时或已取消"
			} else {
				j.Phase = "done"
			}
		})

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
		s.jobs.UpdateRecovery(job, func(j *userRecoveryStatus) { j.Phase = "feeds" })

		cands, err := s.store.ListRecoveryCandidateFeeds(ctx, userID, feedScope)
		if err != nil {
			finishErr = err.Error()
			return
		}
		feedIDs := make([]int64, 0, len(cands))
		feedTitles := make(map[int64]string, len(cands))
		for _, c := range cands {
			feedIDs = append(feedIDs, c.ID)
			feedTitles[c.ID] = c.Title
		}

		if len(feedIDs) > 0 {
			_ = s.store.ResetFeedsBackoffForRecovery(ctx, userID, feedScope)
			s.jobs.UpdateRecovery(job, func(j *userRecoveryStatus) { j.FeedsTotal = len(feedIDs) })

			s.fetcher.RefreshFeedsConcurrentWithOptions(
				ctx,
				feedIDs,
				6,
				fetcher.FetchOptions{IgnoreCache: ignoreCache},
				func(feedID int64, inserted int, fetchErr error) {
					s.jobs.UpdateRecovery(job, func(j *userRecoveryStatus) {
						j.FeedsCompleted++
						if fetchErr != nil {
							j.FeedsFailed++
							if len(j.FailedFeeds) < recoveryMaxFailedFeeds {
								j.FailedFeeds = append(j.FailedFeeds, recoveryFailedFeed{
									FeedID: feedID,
									Title:  feedTitles[feedID],
									Error:  applog.RedactError(fetchErr),
								})
							}
						} else {
							j.FeedsSucceeded++
							if inserted > 0 {
								j.NewEntries += inserted
							}
						}
					})
				},
			)
		}
	}

	windowClause := recoveryWindowClause(window)

	// Stage 2: Backfill missing fulltext for auto_fulltext feeds
	if backfillFulltext && ctx.Err() == nil {
		s.jobs.UpdateRecovery(job, func(j *userRecoveryStatus) { j.Phase = "fulltext" })

		grouped, feedOrder, totalFT, err := s.store.ListRecoveryFulltextCandidates(ctx, userID, windowClause, recoveryMaxFulltextEntries)
		if err != nil {
			finishErr = err.Error()
			return
		}

		s.jobs.UpdateRecovery(job, func(j *userRecoveryStatus) { j.FulltextTotal = totalFT })

		for _, fid := range feedOrder {
			if ctx.Err() != nil {
				break
			}
			s.fetcher.BackfillFeedEntriesFulltextWithProgress(ctx, userID, fid, grouped[fid], func(_ int64, ok bool) {
				s.jobs.UpdateRecovery(job, func(j *userRecoveryStatus) {
					j.FulltextCompleted++
					if ok {
						j.FulltextSucceeded++
					} else {
						j.FulltextFailed++
					}
				})
			})
		}
	}

	// Stage 3: Backfill missing images without setting is_media_pinned
	if backfillMedia && ctx.Err() == nil && s.media != nil {
		s.jobs.UpdateRecovery(job, func(j *userRecoveryStatus) { j.Phase = "media" })

		rawCandidates, err := s.store.ListRecoveryMediaCandidates(ctx, userID, windowClause, recoveryMaxMediaEntries)
		if err != nil {
			finishErr = err.Error()
			return
		}
		type mediaCandidate struct {
			entryID  int64
			useProxy bool
		}
		var candidates []mediaCandidate
		for _, c := range rawCandidates {
			if media.HasUnarchivedExternalMedia(c.ContentHTML, c.FulltextHTML, c.ThumbnailURL) {
				candidates = append(candidates, mediaCandidate{entryID: c.EntryID, useProxy: c.UseProxy})
			}
		}

		s.jobs.UpdateRecovery(job, func(j *userRecoveryStatus) { j.MediaEntriesTotal = len(candidates) })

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
						s.jobs.UpdateRecovery(job, func(j *userRecoveryStatus) {
							j.MediaEntriesCompleted++
							if stats.Downloaded > 0 {
								j.MediaEntriesRecovered++
							}
							j.MediaImagesDownloaded += stats.Downloaded
							j.MediaImagesFailed += stats.Failed
						})
					}
				}()
			}
			wg.Wait()
		}
	}
}
