package fetcher

import (
	"context"
	"runtime/debug"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/feedweir/feedweir/internal/applog"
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

// Wait waits for scheduler background loops and async media workers to exit cleanly on shutdown.
func (s *Service) Wait() {
	s.schedWG.Wait()
	s.mediaWG.Wait()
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
		SELECT f.id, f.refresh_interval_min, f.last_fetched_at, f.next_fetch_at
		FROM feeds f
		JOIN users u ON u.id = f.user_id
		WHERE u.disabled = 0 AND f.unsubscribed_at IS NULL
	`)
	if err != nil {
		applog.L("scheduler").Error("query due feeds failed", "error", applog.RedactError(err))
		return
	}
	type candidate struct {
		id int64
	}
	var due []candidate
	now := time.Now().UTC()
	for rows.Next() {
		var id int64
		var intervalMin int
		var lastFetched *time.Time
		var nextFetch *time.Time
		if err := rows.Scan(&id, &intervalMin, &lastFetched, &nextFetch); err != nil {
			continue
		}
		if intervalMin <= 0 {
			intervalMin = defaultInterval
		}
		if nextFetch != nil {
			if !now.Before(nextFetch.UTC()) {
				due = append(due, candidate{id: id})
			}
			continue
		}
		if lastFetched == nil || now.Sub(lastFetched.UTC()) >= time.Duration(intervalMin)*time.Minute {
			due = append(due, candidate{id: id})
		}
	}
	rows.Close()

	if len(due) == 0 {
		applog.L("scheduler").Debug("no due feeds")
		return
	}

	ids := make([]int64, len(due))
	for i, c := range due {
		ids[i] = c.id
	}
	start := time.Now()
	succeeded, failed, newEntries := s.refreshFeedsConcurrentWithStats(ctx, ids, 6)
	applog.L("scheduler").Info("scheduled feed refresh completed",
		"due", len(ids),
		"succeeded", succeeded,
		"failed", failed,
		"new_entries", newEntries,
		"duration_ms", time.Since(start).Milliseconds(),
	)
	s.releaseIdleMemory(ctx)
}

func (s *Service) releaseIdleMemory(ctx context.Context) {
	if s == nil || s.store == nil || ctx.Err() != nil {
		return
	}
	shrinkCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := s.store.ShrinkMemory(shrinkCtx); err != nil && ctx.Err() == nil {
		applog.L("maintenance").Warn("sqlite shrink_memory failed", "error", applog.RedactError(err))
	}
	debug.FreeOSMemory()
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
				n, err := s.FetchFeed(ctx, id)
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

func (s *Service) runMaintenanceLoop(ctx context.Context) {
	ticker := time.NewTicker(15 * time.Minute)
	defer ticker.Stop()

	lastPruneDay := ""
	lastBackupDay := ""
	lastWebDAVDay := ""
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			today := now.Format("2006-01-02")
			backupHour, _ := strconv.Atoi(s.store.GetSetting(ctx, "backup_hour"))
			if now.Hour() < backupHour {
				continue
			}

			didWork := false
			if lastPruneDay != today {
				didWork = true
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
				if pruneErr == nil && sweepErr == nil && mutErr == nil {
					applog.L("maintenance").Info("daily maintenance prune completed",
						"pruned_entries", prunedEntries,
						"removed_assets", removedAssets,
						"swept_orphan_assets", sweptAssets,
						"cleaned_mutations", cleanedMutations,
						"duration_ms", time.Since(pruneStart).Milliseconds(),
					)
				}
				lastPruneDay = today
			}

			enabled := s.store.GetSetting(ctx, "backup_enabled") == "true"
			keepCount, _ := strconv.Atoi(s.store.GetSetting(ctx, "backup_keep_count"))
			if keepCount <= 0 {
				keepCount = 14
			}
			if enabled && lastBackupDay != today {
				didWork = true
				backupStart := time.Now()
				if rec, err := s.store.CreateBackup(ctx, "auto", keepCount); err != nil {
					applog.L("maintenance").Error("auto backup failed", "error", applog.RedactError(err))
				} else {
					lastBackupDay = today
					applog.L("maintenance").Info("auto backup completed",
						"backup_file", rec.Filename,
						"size_bytes", rec.SizeBytes,
						"duration_ms", time.Since(backupStart).Milliseconds(),
					)
				}
			}

			if lastWebDAVDay != today {
				s.bgMu.RLock()
				hook := s.dailyHook
				s.bgMu.RUnlock()
				if hook != nil {
					didWork = true
					hook(ctx)
				}
				lastWebDAVDay = today
			}
			if didWork {
				s.releaseIdleMemory(ctx)
			}
		}
	}
}
