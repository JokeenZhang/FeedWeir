package jobs

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func TestCoordinatorScheduledDoesNotClobberManualRefresh(t *testing.T) {
	c := NewCoordinator()
	const userID int64 = 7

	c.StartScheduledRefresh(userID, 3)
	c.RecordScheduledRefreshItem(userID, 2, nil)
	c.RecordScheduledRefreshItem(userID, 0, errors.New("boom"))
	st := c.GetRefreshStatus(userID)
	if !st.Running || st.Total != 3 || st.Completed != 2 || st.Succeeded != 1 || st.Failed != 1 || st.NewEntries != 2 {
		t.Fatalf("unexpected scheduled status: %+v", st)
	}
	c.FinishScheduledRefresh(userID)
	if c.IsRefreshRunning(userID) {
		t.Fatalf("expected scheduled refresh to be stopped")
	}

	now := time.Now().UTC()
	manual, ok := c.TryStartManualRefresh(userID, 5, now)
	if !ok || manual == nil {
		t.Fatalf("expected manual refresh to start")
	}
	c.RecordManualRefreshItem(manual, 1, nil)
	c.StartScheduledRefresh(userID, 99)
	c.RecordScheduledRefreshItem(userID, 10, nil)
	c.FinishScheduledRefresh(userID)

	got := c.GetRefreshStatus(userID)
	if !got.Running || got.Total != 5 || got.Completed != 1 || got.NewEntries != 1 {
		t.Fatalf("scheduled hooks must not clobber manual refresh, got %+v", got)
	}
	fin := c.FinishManualRefresh(manual, now.Add(time.Second))
	if fin.Running || fin.FinishedAt == nil {
		t.Fatalf("expected finished manual status, got %+v", fin)
	}
}

func TestCoordinatorGatesAndArchiveCoalescing(t *testing.T) {
	c := NewCoordinator()
	if !c.TryAcquireBackfill(10) || c.TryAcquireBackfill(10) {
		t.Fatalf("backfill gate failed")
	}
	if !c.IsBackfillActive(10) {
		t.Fatalf("expected backfill active")
	}
	c.ReleaseBackfill(10)
	if !c.TryAcquireBackfill(10) {
		t.Fatalf("expected backfill gate released")
	}

	if !c.TryAcquireSiYuanBatch(1) || c.TryAcquireSiYuanBatch(1) {
		t.Fatalf("siyuan batch gate failed")
	}
	c.ReleaseSiYuanBatch(1)

	if !c.MarkArchiveRequested(42, false) {
		t.Fatalf("first archive request should launch worker")
	}
	if c.MarkArchiveRequested(42, false) {
		t.Fatalf("duplicate non-force request must coalesce")
	}
	if c.CompleteArchiveAttempt(42, true) {
		t.Fatalf("non-force duplicate must not trigger rerun")
	}

	if !c.MarkArchiveRequested(42, false) {
		t.Fatalf("expected slot released")
	}
	if c.MarkArchiveRequested(42, true) {
		t.Fatalf("force duplicate must coalesce while running")
	}
	if !c.CompleteArchiveAttempt(42, true) {
		t.Fatalf("force duplicate must request rerun")
	}
	if c.CompleteArchiveAttempt(42, true) {
		t.Fatalf("rerun flag must be cleared after returning true")
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	rel, ok := c.AcquireArchiveSlot(ctx)
	if !ok {
		t.Fatalf("expected archive slot")
	}
	rel()
	rel, ok = c.AcquireSiYuanSlot(ctx)
	if !ok {
		t.Fatalf("expected siyuan slot")
	}
	rel()
}

func TestCoordinatorGoAndWait(t *testing.T) {
	c := NewCoordinator()
	var done atomic.Int32
	for i := 0; i < 4; i++ {
		c.Go(func() {
			time.Sleep(10 * time.Millisecond)
			done.Add(1)
		})
	}
	c.Go(nil)
	c.Wait()
	if got := done.Load(); got != 4 {
		t.Fatalf("expected 4 background jobs finished before Wait returned, got %d", got)
	}
}
