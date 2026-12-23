package fetcher

import (
	"context"
	"fmt"
	"runtime/debug"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/feedweir/feedweir/internal/applog"
	"github.com/feedweir/feedweir/internal/db"
	"github.com/feedweir/feedweir/internal/httputil"
	"github.com/feedweir/feedweir/internal/readability"
)

// StartScheduler launches background loops for periodic feed fetching and daily maintenance (pruning, asset GC, hot backups).
func (s *Service) StartScheduler(ctx context.Context) {
	s.bgMu.Lock()
	s.bgCtx = ctx
	s.bgMu.Unlock()

	s.schedWG.Add(2)
	go func() {
		defer s.schedWG.Done()
		s.runFeedLoop(ctx)
	}()
	go func() {
		defer s.schedWG.Done()
		s.runMaintenanceLoop(ctx)
	}()
}

// Wait waits for scheduler background loops, async media workers, and webhook dispatchers to exit cleanly on shutdown.
func (s *Service) Wait() {
	s.schedWG.Wait()
	s.mediaWG.Wait()
	s.webhookWG.Wait()
}

func (s *Service) runFeedLoop(ctx context.Context) {
	ticker := time.NewTicker(1 * time.Minute)
	defer ticker.Stop()

	// Initial short delay after boot before first check.
	select {
	case <-ctx.Done():
		return
	case <-time.After(5 * time.Second):
	}
	s.refreshDueFeeds(ctx)

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.refreshDueFeeds(ctx)
		}
	}
}

func (s *Service) refreshDueFeeds(ctx context.Context) {
	defaultInterval, _ := strconv.Atoi(s.store.GetSetting(ctx, "default_refresh_min"))
	if defaultInterval <= 0 {
		defaultInterval = 30
	}

	rows, err := s.store.DB.QueryContext(ctx, `
		SELECT f.id, f.user_id, f.refresh_interval_min, f.last_fetched_at, f.next_fetch_at
		FROM feeds f
		JOIN users u ON u.id = f.user_id
		WHERE u.disabled = 0 AND f.unsubscribed_at IS NULL AND ` + db.ExcludeVirtualFeedAliasSQL + `
	`)
	if err != nil {
		applog.L("scheduler").Error("query due feeds failed", "error", applog.RedactError(err))
		return
	}
	type candidate struct {
		id     int64
		userID int64
	}
	var due []candidate
	now := time.Now().UTC()
	for rows.Next() {
		var id int64
		var userID int64
		var intervalMin int
		var lastFetched *time.Time
		var nextFetch *time.Time
		if err := rows.Scan(&id, &userID, &intervalMin, &lastFetched, &nextFetch); err != nil {
			continue
		}
		if intervalMin <= 0 {
			intervalMin = defaultInterval
		}
		if nextFetch != nil {
			if !now.Before(nextFetch.UTC()) {
				due = append(due, candidate{id: id, userID: userID})
			}
			continue
		}
		if lastFetched == nil || now.Sub(lastFetched.UTC()) >= time.Duration(intervalMin)*time.Minute {
			due = append(due, candidate{id: id, userID: userID})
		}
	}
	rows.Close()

	if len(due) == 0 {
		applog.L("scheduler").Debug("no due feeds")
		if now.Unix()-s.lastShrinkUnix.Load() >= int64((10 * time.Minute).Seconds()) {
			s.ReleaseIdleMemory(ctx)
		}
		return
	}

	ids := make([]int64, len(due))
	feedOwner := make(map[int64]int64, len(due))
	userCounts := make(map[int64]int)
	for i, c := range due {
		ids[i] = c.id
		feedOwner[c.id] = c.userID
		userCounts[c.userID]++
	}

	s.bgMu.RLock()
	hooks := s.schedRefreshHooks
	s.bgMu.RUnlock()

	var remMu sync.Mutex
	userRemaining := make(map[int64]int, len(userCounts))
	userFinished := make(map[int64]bool, len(userCounts))
	for uid, count := range userCounts {
		userRemaining[uid] = count
	}
	finishUser := func(uid int64) {
		if hooks.OnFinish == nil {
			return
		}
		remMu.Lock()
		if userFinished[uid] {
			remMu.Unlock()
			return
		}
		userFinished[uid] = true
		remMu.Unlock()
		hooks.OnFinish(uid)
	}
	if hooks.OnFinish != nil {
		defer func() {
			for uid := range userCounts {
				finishUser(uid)
			}
		}()
	}
	if hooks.OnStart != nil {
		for uid, count := range userCounts {
			hooks.OnStart(uid, count)
		}
	}

	start := time.Now()
	var onItemDone func(feedID int64, inserted int, err error)
	if hooks.OnItemDone != nil || hooks.OnFinish != nil {
		onItemDone = func(feedID int64, inserted int, fetchErr error) {
			uid, ok := feedOwner[feedID]
			if !ok {
				return
			}
			if hooks.OnItemDone != nil {
				hooks.OnItemDone(uid, inserted, fetchErr)
			}
			remMu.Lock()
			userRemaining[uid]--
			doneForUser := userRemaining[uid] <= 0
			remMu.Unlock()
			if doneForUser {
				finishUser(uid)
			}
		}
	}
	succeeded, failed, newEntries := s.RefreshFeedsConcurrentWithProgress(ctx, ids, 4, onItemDone)
	applog.L("scheduler").Info("scheduled feed refresh completed",
		"due", len(ids),
		"succeeded", succeeded,
		"failed", failed,
		"new_entries", newEntries,
		"duration_ms", time.Since(start).Milliseconds(),
	)
	s.ReleaseIdleMemory(ctx)
}

// ReleaseIdleMemory closes idle HTTP connections, shrinks SQLite page cache, and hints Go runtime to free OS pages.
func (s *Service) ReleaseIdleMemory(ctx context.Context) {
	if s == nil || s.store == nil || ctx.Err() != nil {
		return
	}
	httputil.CloseIdleConnections()
	shrinkCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := s.store.ShrinkMemory(shrinkCtx); err != nil && ctx.Err() == nil {
		applog.L("maintenance").Warn("sqlite shrink_memory failed", "error", applog.RedactError(err))
	}
	debug.FreeOSMemory()
	s.lastShrinkUnix.Store(time.Now().Unix())
}

func (s *Service) releaseIdleMemory(ctx context.Context) {
	s.ReleaseIdleMemory(ctx)
}

// RefreshFeedsConcurrent fetches the given feed IDs concurrently with a bounded worker pool.
func (s *Service) RefreshFeedsConcurrent(ctx context.Context, feedIDs []int64, workers int) {
	_, _, _ = s.refreshFeedsConcurrentWithStats(ctx, feedIDs, workers)
}

func (s *Service) refreshFeedsConcurrentWithStats(ctx context.Context, feedIDs []int64, workers int) (succeeded, failed, newEntries int) {
	return s.RefreshFeedsConcurrentWithProgress(ctx, feedIDs, workers, nil)
}

// RefreshFeedsConcurrentWithProgress fetches feedIDs concurrently and invokes onItemDone after each feed completes.
func (s *Service) RefreshFeedsConcurrentWithProgress(
	ctx context.Context,
	feedIDs []int64,
	workers int,
	onItemDone func(feedID int64, inserted int, err error),
) (succeeded, failed, newEntries int) {
	return s.RefreshFeedsConcurrentWithOptions(ctx, feedIDs, workers, FetchOptions{}, onItemDone)
}

// RefreshFeedsConcurrentWithOptions fetches feedIDs concurrently with per-fetch options and progress callback.
func (s *Service) RefreshFeedsConcurrentWithOptions(
	ctx context.Context,
	feedIDs []int64,
	workers int,
	opts FetchOptions,
	onItemDone func(feedID int64, inserted int, err error),
) (succeeded, failed, newEntries int) {
	if len(feedIDs) == 0 {
		return 0, 0, 0
	}
	if workers <= 0 {
		workers = 4
	}
	ch := make(chan int64, len(feedIDs))
	for _, id := range feedIDs {
		ch <- id
	}
	close(ch)

	var okCount, errCount, insertedTotal atomic.Int64
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for id := range ch {
				if ctx.Err() != nil {
					return
				}
				n, err := func(feedID int64) (inserted int, fetchErr error) {
					defer func() {
						if rec := recover(); rec != nil {
							applog.L("fetcher").Error("feed refresh worker panic recovered", "feed_id", feedID, "panic", fmt.Sprint(rec))
							inserted = 0
							fetchErr = fmt.Errorf("panic fetching feed %d: %v", feedID, rec)
						}
					}()
					return s.FetchFeedWithOptions(ctx, feedID, opts)
				}(id)
				if err != nil {
					errCount.Add(1)
				} else {
					okCount.Add(1)
					insertedTotal.Add(int64(n))
				}
				if onItemDone != nil {
					onItemDone(id, n, err)
				}
			}
		}()
	}
	wg.Wait()
	return int(okCount.Load()), int(errCount.Load()), int(insertedTotal.Load())
}

type maintenanceState struct {
	lastPruneDay       string
	pruneRetryDay      string
	pruneFailuresToday int
	lastBackupDay      string
	lastWebDAVDay      string
}

func (s *Service) runMaintenanceLoop(ctx context.Context) {
	ticker := time.NewTicker(15 * time.Minute)
	defer ticker.Stop()

	var state maintenanceState
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			s.runDailyMaintenanceTick(ctx, now, &state)
		}
	}
}

func (s *Service) runDailyMaintenanceTick(ctx context.Context, now time.Time, state *maintenanceState) {
	today := now.Format("2006-01-02")
	backupHour, _ := strconv.Atoi(s.store.GetSetting(ctx, "backup_hour"))
	if now.Hour() < backupHour {
		return
	}

	didWork := false
	if state.lastPruneDay != today {
		didWork = true
		pruneOK := func() (ok bool) {
			defer func() {
				if rec := recover(); rec != nil {
					applog.L("maintenance").Error("daily prune/repair panic recovered", "panic", fmt.Sprint(rec))
					ok = false
				}
			}()
			pruneStart := time.Now()
			prunedEntries, removedAssets, pruneErr := s.store.PruneOldEntriesForAllUsers(ctx)
			if pruneErr != nil {
				applog.L("maintenance").Error("prune old entries failed", "error", applog.RedactError(pruneErr))
			}
			sweptAssets, _, sweepErr := s.store.SweepOrphanAssets(ctx, 15*time.Minute)
			if sweepErr != nil {
				applog.L("maintenance").Error("sweep orphan assets failed", "error", applog.RedactError(sweepErr))
			}
			cleanedMutations, mutErr := s.store.CleanupOldProcessedMutations(ctx, 30*24*time.Hour)
			if mutErr != nil {
				applog.L("maintenance").Error("cleanup processed mutations failed", "error", applog.RedactError(mutErr))
			}
			cleanedSessions, sessErr := s.store.CleanupExpiredSessions(ctx)
			if sessErr != nil {
				applog.L("maintenance").Error("cleanup expired sessions failed", "error", applog.RedactError(sessErr))
			}
			purgedEntryTombs, purgedAnnTombs, newMinSeq, tombErr := s.store.CompactSyncTombstones(ctx, 90*24*time.Hour)
			if tombErr != nil {
				applog.L("maintenance").Error("compact sync tombstones failed", "error", applog.RedactError(tombErr))
			}
			ftsRepaired, ftsOrphans, ftsErr := s.store.RepairFTSIndex(ctx, readability.ExtractPlainText)
			if ftsErr != nil {
				applog.L("maintenance").Error("repair FTS index failed", "error", applog.RedactError(ftsErr))
			}
			if ivErr := s.store.IncrementalVacuum(ctx, 2000); ivErr != nil {
				applog.L("maintenance").Warn("incremental vacuum failed", "error", applog.RedactError(ivErr))
			}
			walErr := s.store.CheckpointWAL(ctx, "TRUNCATE")
			if walErr != nil {
				applog.L("maintenance").Warn("wal truncate checkpoint failed", "error", applog.RedactError(walErr))
			}
			_ = s.store.Optimize(ctx)

			if pruneErr == nil && sweepErr == nil && mutErr == nil && sessErr == nil && tombErr == nil && ftsErr == nil {
				applog.L("maintenance").Info("daily maintenance prune completed",
					"pruned_entries", prunedEntries,
					"removed_assets", removedAssets,
					"swept_orphan_assets", sweptAssets,
					"cleaned_mutations", cleanedMutations,
					"cleaned_sessions", cleanedSessions,
					"purged_entry_tombstones", purgedEntryTombs,
					"purged_annotation_tombstones", purgedAnnTombs,
					"min_valid_seq", newMinSeq,
					"fts_repaired", ftsRepaired,
					"fts_orphans_removed", ftsOrphans,
					"duration_ms", time.Since(pruneStart).Milliseconds(),
				)
				return true
			}
			return false
		}()
		if pruneOK {
			state.lastPruneDay = today
			state.pruneFailuresToday = 0
		} else {
			if state.pruneRetryDay != today {
				state.pruneRetryDay = today
				state.pruneFailuresToday = 0
			}
			state.pruneFailuresToday++
			if state.pruneFailuresToday >= 3 {
				state.lastPruneDay = today
			}
		}
	}

	enabled := s.store.GetSetting(ctx, "backup_enabled") == "true"
	keepCount, _ := strconv.Atoi(s.store.GetSetting(ctx, "backup_keep_count"))
	if keepCount <= 0 {
		keepCount = 14
	}
	if enabled && state.lastBackupDay != today {
		didWork = true
		func() {
			defer func() {
				if rec := recover(); rec != nil {
					applog.L("maintenance").Error("auto backup panic recovered", "panic", fmt.Sprint(rec))
				}
			}()
			backupStart := time.Now()
			if rec, err := s.store.CreateBackup(ctx, "auto", keepCount); err != nil {
				applog.L("maintenance").Error("auto backup failed", "error", applog.RedactError(err))
			} else {
				state.lastBackupDay = today
				applog.L("maintenance").Info("auto backup completed",
					"backup_file", rec.Filename,
					"size_bytes", rec.SizeBytes,
					"duration_ms", time.Since(backupStart).Milliseconds(),
				)
			}
		}()
	}

	if state.lastWebDAVDay != today {
		s.bgMu.RLock()
		hook := s.dailyHook
		s.bgMu.RUnlock()
		if hook != nil {
			didWork = true
			func() {
				defer func() {
					if rec := recover(); rec != nil {
						applog.L("maintenance").Error("webdav daily hook panic recovered", "panic", fmt.Sprint(rec))
					}
				}()
				hook(ctx)
			}()
		}
		state.lastWebDAVDay = today
	}
	if didWork {
		s.releaseIdleMemory(ctx)
	}
}
