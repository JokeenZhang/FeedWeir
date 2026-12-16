package fetcher

import (
	"context"
	"log"
	"runtime/debug"
	"strconv"
	"sync"
	"time"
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
		return
	}

	ids := make([]int64, len(due))
	for i, c := range due {
		ids[i] = c.id
	}
	s.RefreshFeedsConcurrent(ctx, ids, 6)
	s.releaseIdleMemory(ctx)
}

func (s *Service) releaseIdleMemory(ctx context.Context) {
	if s == nil || s.store == nil || ctx.Err() != nil {
		return
	}
	shrinkCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := s.store.ShrinkMemory(shrinkCtx); err != nil && ctx.Err() == nil {
		log.Printf("sqlite shrink_memory error: %v", err)
	}
	debug.FreeOSMemory()
}

// RefreshFeedsConcurrent fetches the given feed IDs concurrently with a bounded worker pool.
func (s *Service) RefreshFeedsConcurrent(ctx context.Context, feedIDs []int64, workers int) {
	if len(feedIDs) == 0 {
		return
	}
	if workers <= 0 {
		workers = 4
	}
	ch := make(chan int64, len(feedIDs))
	for _, id := range feedIDs {
		ch <- id
	}
	close(ch)

	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for id := range ch {
				if ctx.Err() != nil {
					return
				}
				_, _ = s.FetchFeed(ctx, id)
			}
		}()
	}
	wg.Wait()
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
				if _, _, err := s.store.PruneOldEntriesForAllUsers(ctx); err != nil {
					log.Printf("prune old entries error: %v", err)
				}
				if _, _, err := s.store.SweepOrphanAssets(ctx, 15*time.Minute); err != nil {
					log.Printf("sweep orphan assets error: %v", err)
				}
				if _, err := s.store.CleanupOldProcessedMutations(ctx, 30*24*time.Hour); err != nil {
					log.Printf("cleanup processed mutations error: %v", err)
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
				if _, err := s.store.CreateBackup(ctx, "auto", keepCount); err != nil {
					log.Printf("auto backup error: %v", err)
				} else {
					lastBackupDay = today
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
