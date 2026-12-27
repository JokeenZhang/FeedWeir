package jobs

import (
	"context"
	"sync"
	"time"
)

const (
	// DefaultArchiveConcurrency caps parallel media archival workers.
	DefaultArchiveConcurrency = 3
	// DefaultSiYuanConcurrency caps parallel SiYuan sync workers so slow instances never starve media archival.
	DefaultSiYuanConcurrency = 2
	// MaxRecoveryFailedFeeds bounds the recorded failed feed list in recovery status responses.
	MaxRecoveryFailedFeeds = 50
)

// RefreshStatus captures per-user feed refresh progress (manual or scheduled).
type RefreshStatus struct {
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

// RecoveryFailedFeed records one failed feed encountered during unified recovery.
type RecoveryFailedFeed struct {
	FeedID int64  `json:"feed_id"`
	Title  string `json:"title"`
	Error  string `json:"error"`
}

// RecoveryStatus captures per-user unified network recovery progress.
type RecoveryStatus struct {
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
	FailedFeeds           []RecoveryFailedFeed `json:"failed_feeds,omitempty"`
	StartedAt             *time.Time           `json:"started_at,omitempty"`
	FinishedAt            *time.Time           `json:"finished_at,omitempty"`
	LastError             string               `json:"last_error,omitempty"`
}

func cloneRecoveryStatus(job *RecoveryStatus) RecoveryStatus {
	if job == nil {
		return RecoveryStatus{Phase: "idle"}
	}
	snap := *job
	if len(job.FailedFeeds) > 0 {
		snap.FailedFeeds = append([]RecoveryFailedFeed(nil), job.FailedFeeds...)
	}
	return snap
}

// Coordinator centralizes per-user job statuses, single-flight gates, and bounded worker semaphores.
type Coordinator struct {
	refreshMu   sync.Mutex
	refreshJobs map[int64]*RefreshStatus

	recoveryMu   sync.Mutex
	recoveryJobs map[int64]*RecoveryStatus

	backfillMu     sync.Mutex
	backfillActive map[int64]bool

	archiveSem    chan struct{}
	archiveMu     sync.Mutex
	archiveActive map[int64]bool

	siyuanSem         chan struct{}
	siyuanMu          sync.Mutex
	siyuanBatchActive map[int64]bool

	bgWG sync.WaitGroup
}

// Go runs fn in a tracked background goroutine waited on by Wait.
func (c *Coordinator) Go(fn func()) {
	if fn == nil {
		return
	}
	c.bgWG.Add(1)
	go func() {
		defer c.bgWG.Done()
		fn()
	}()
}

// Wait blocks until all background goroutines launched via Go complete.
func (c *Coordinator) Wait() {
	c.bgWG.Wait()
}

// NewCoordinator constructs a Coordinator with default bounded worker concurrency.
func NewCoordinator() *Coordinator {
	return &Coordinator{
		refreshJobs:       make(map[int64]*RefreshStatus),
		recoveryJobs:      make(map[int64]*RecoveryStatus),
		backfillActive:    make(map[int64]bool),
		archiveSem:        make(chan struct{}, DefaultArchiveConcurrency),
		archiveActive:     make(map[int64]bool),
		siyuanSem:         make(chan struct{}, DefaultSiYuanConcurrency),
		siyuanBatchActive: make(map[int64]bool),
	}
}

// StartScheduledRefresh begins a scheduled refresh status unless a manual or scheduled job is already running.
func (c *Coordinator) StartScheduledRefresh(userID int64, total int) {
	if total <= 0 {
		return
	}
	now := time.Now().UTC()
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()
	if cur, ok := c.refreshJobs[userID]; ok && cur != nil && cur.Running {
		return
	}
	c.refreshJobs[userID] = &RefreshStatus{
		Running:   true,
		Total:     total,
		StartedAt: &now,
		scheduled: true,
	}
}

// RecordScheduledRefreshItem updates progress for an active scheduled refresh job without touching manual jobs.
func (c *Coordinator) RecordScheduledRefreshItem(userID int64, inserted int, fetchErr error) {
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()
	job := c.refreshJobs[userID]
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

// FinishScheduledRefresh marks an active scheduled refresh job completed without touching manual jobs.
func (c *Coordinator) FinishScheduledRefresh(userID int64) {
	doneAt := time.Now().UTC()
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()
	job := c.refreshJobs[userID]
	if job == nil || !job.scheduled {
		return
	}
	job.Running = false
	job.FinishedAt = &doneAt
}

// TryStartManualRefresh reserves a manual refresh job for userID.
func (c *Coordinator) TryStartManualRefresh(userID int64, total int, startedAt time.Time) (*RefreshStatus, bool) {
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()
	if cur, ok := c.refreshJobs[userID]; ok && cur != nil && cur.Running {
		return nil, false
	}
	t := startedAt.UTC()
	job := &RefreshStatus{
		Running:   true,
		Total:     total,
		StartedAt: &t,
	}
	c.refreshJobs[userID] = job
	return job, true
}

// RecordManualRefreshItem records one completed feed fetch for the given manual refresh job handle.
func (c *Coordinator) RecordManualRefreshItem(job *RefreshStatus, inserted int, fetchErr error) {
	if job == nil {
		return
	}
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()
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

// FinishManualRefresh marks job finished and returns a consistent snapshot.
func (c *Coordinator) FinishManualRefresh(job *RefreshStatus, finishedAt time.Time) RefreshStatus {
	if job == nil {
		return RefreshStatus{}
	}
	t := finishedAt.UTC()
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()
	job.Running = false
	job.FinishedAt = &t
	return *job
}

// GetRefreshStatus returns a value snapshot of the user's latest refresh status.
func (c *Coordinator) GetRefreshStatus(userID int64) RefreshStatus {
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()
	if job := c.refreshJobs[userID]; job != nil {
		return *job
	}
	return RefreshStatus{}
}

// IsRefreshRunning reports whether any refresh job (manual or scheduled) is running for userID.
func (c *Coordinator) IsRefreshRunning(userID int64) bool {
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()
	job := c.refreshJobs[userID]
	return job != nil && job.Running
}

// SetRefreshStatus replaces the user's refresh job status (intended for tests).
func (c *Coordinator) SetRefreshStatus(userID int64, status RefreshStatus) {
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()
	copyStatus := status
	c.refreshJobs[userID] = &copyStatus
}

// GetRecoveryStatus returns a deep-copied snapshot of userID's recovery job status.
func (c *Coordinator) GetRecoveryStatus(userID int64) RecoveryStatus {
	c.recoveryMu.Lock()
	defer c.recoveryMu.Unlock()
	return cloneRecoveryStatus(c.recoveryJobs[userID])
}

// TryStartRecovery reserves a recovery job slot for userID or returns the already-running snapshot.
func (c *Coordinator) TryStartRecovery(userID int64, init RecoveryStatus) (job *RecoveryStatus, snap RecoveryStatus, started bool) {
	c.recoveryMu.Lock()
	defer c.recoveryMu.Unlock()
	if cur, exists := c.recoveryJobs[userID]; exists && cur != nil && cur.Running {
		return cur, cloneRecoveryStatus(cur), false
	}
	cp := cloneRecoveryStatus(&init)
	job = &cp
	c.recoveryJobs[userID] = job
	return job, cloneRecoveryStatus(job), true
}

// UpdateRecovery safely mutates a recovery job under lock and returns the resulting snapshot.
func (c *Coordinator) UpdateRecovery(job *RecoveryStatus, fn func(j *RecoveryStatus)) RecoveryStatus {
	if job == nil {
		return RecoveryStatus{Phase: "idle"}
	}
	c.recoveryMu.Lock()
	defer c.recoveryMu.Unlock()
	fn(job)
	return cloneRecoveryStatus(job)
}

// IsBackfillActive reports whether a fulltext backfill job is active for feedID.
func (c *Coordinator) IsBackfillActive(feedID int64) bool {
	c.backfillMu.Lock()
	defer c.backfillMu.Unlock()
	return c.backfillActive[feedID]
}

// TryAcquireBackfill claims the single-run backfill lock for feedID.
func (c *Coordinator) TryAcquireBackfill(feedID int64) bool {
	c.backfillMu.Lock()
	defer c.backfillMu.Unlock()
	if c.backfillActive[feedID] {
		return false
	}
	c.backfillActive[feedID] = true
	return true
}

// ReleaseBackfill releases the single-run backfill lock for feedID.
func (c *Coordinator) ReleaseBackfill(feedID int64) {
	c.backfillMu.Lock()
	defer c.backfillMu.Unlock()
	delete(c.backfillActive, feedID)
}

// MarkArchiveRequested registers an async media archive request for entryID with force coalescing.
// Returns true if the caller should launch a new worker goroutine.
func (c *Coordinator) MarkArchiveRequested(entryID int64, force bool) bool {
	c.archiveMu.Lock()
	defer c.archiveMu.Unlock()
	if _, running := c.archiveActive[entryID]; running {
		if force {
			c.archiveActive[entryID] = true
		}
		return false
	}
	c.archiveActive[entryID] = false
	return true
}

// AcquireArchiveSlot blocks until an archive concurrency slot is acquired or ctx is canceled.
func (c *Coordinator) AcquireArchiveSlot(ctx context.Context) (func(), bool) {
	select {
	case c.archiveSem <- struct{}{}:
		return func() { <-c.archiveSem }, true
	case <-ctx.Done():
		return nil, false
	}
}

// CompleteArchiveAttempt checks whether a coalesced force rerun was queued during execution.
// If true, the caller must rerun with force=true; otherwise the entry lock is released.
func (c *Coordinator) CompleteArchiveAttempt(entryID int64, allowRerun bool) bool {
	c.archiveMu.Lock()
	defer c.archiveMu.Unlock()
	if allowRerun && c.archiveActive[entryID] {
		c.archiveActive[entryID] = false
		return true
	}
	delete(c.archiveActive, entryID)
	return false
}

// ClearArchiveActive releases entryID's archive tracking slot (e.g. canceled while waiting for semaphore).
func (c *Coordinator) ClearArchiveActive(entryID int64) {
	c.archiveMu.Lock()
	defer c.archiveMu.Unlock()
	delete(c.archiveActive, entryID)
}

// TryAcquireSiYuanBatch claims the per-user batch SiYuan sync gate.
func (c *Coordinator) TryAcquireSiYuanBatch(userID int64) bool {
	c.siyuanMu.Lock()
	defer c.siyuanMu.Unlock()
	if c.siyuanBatchActive[userID] {
		return false
	}
	c.siyuanBatchActive[userID] = true
	return true
}

// ReleaseSiYuanBatch releases the per-user batch SiYuan sync gate.
func (c *Coordinator) ReleaseSiYuanBatch(userID int64) {
	c.siyuanMu.Lock()
	defer c.siyuanMu.Unlock()
	delete(c.siyuanBatchActive, userID)
}

// AcquireSiYuanSlot blocks until a SiYuan async worker slot is acquired or ctx is canceled.
func (c *Coordinator) AcquireSiYuanSlot(ctx context.Context) (func(), bool) {
	select {
	case c.siyuanSem <- struct{}{}:
		return func() { <-c.siyuanSem }, true
	case <-ctx.Done():
		return nil, false
	}
}
