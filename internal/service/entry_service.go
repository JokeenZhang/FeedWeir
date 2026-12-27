package service

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/feedweir/feedweir/internal/db"
)

// EntryService provides user-scoped article query and state-mutation logic shared across REST and MCP.
type EntryService struct {
	store *db.Store
}

// NewEntryService creates an EntryService backed by store.
func NewEntryService(store *db.Store) *EntryService {
	return &EntryService{store: store}
}

// List queries paginated entries matching filter.
func (s *EntryService) List(ctx context.Context, filter db.EntryFilter) ([]db.Entry, int, error) {
	return s.store.ListEntries(ctx, filter)
}

// Get returns a single entry owned by userID.
func (s *EntryService) Get(ctx context.Context, userID, entryID int64) (*db.Entry, error) {
	entry, err := s.store.GetEntryForUser(ctx, userID, entryID)
	if err != nil {
		return nil, err
	}
	if entry == nil {
		return nil, notFound("entry not found")
	}
	return entry, nil
}

// UpdateState validates ownership and applies read/read_later/archived/opened mutations atomically.
func (s *EntryService) UpdateState(ctx context.Context, userID, entryID int64, u db.EntryStateUpdate) (*db.Entry, error) {
	existing, err := s.store.GetEntryForUser(ctx, userID, entryID)
	if err != nil {
		return nil, err
	}
	if existing == nil {
		return nil, notFound("entry not found")
	}
	if err := s.store.UpdateEntryState(ctx, userID, entryID, u); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, notFound("entry not found")
		}
		return nil, err
	}
	updated, err := s.store.GetEntryForUser(ctx, userID, entryID)
	if err != nil {
		return nil, err
	}
	if updated == nil {
		return nil, notFound("entry not found")
	}
	return updated, nil
}

// MarkRead executes a transactional mark-read operation.
func (s *EntryService) MarkRead(ctx context.Context, userID int64, entryIDs []int64, scope string, targetID int64, opts db.MarkReadOptions) (db.MarkReadResult, error) {
	return s.store.MarkRead(ctx, userID, entryIDs, scope, targetID, opts)
}

// MarkUnread validates entry_ids bounds/uniqueness and restores read entries to unread.
func (s *EntryService) MarkUnread(ctx context.Context, userID int64, entryIDs []int64, nowUTC time.Time) (int, time.Time, error) {
	if len(entryIDs) == 0 || len(entryIDs) > db.MaxMarkReadUndoIDs {
		return 0, nowUTC, invalidInput("entry_ids length must be between 1 and 2000")
	}
	seen := make(map[int64]struct{}, len(entryIDs))
	deduped := make([]int64, 0, len(entryIDs))
	for _, id := range entryIDs {
		if id <= 0 {
			return 0, nowUTC, invalidInput("entry_ids must contain only positive integers")
		}
		if _, exists := seen[id]; exists {
			continue
		}
		seen[id] = struct{}{}
		deduped = append(deduped, id)
	}
	return s.store.MarkUnreadBatch(ctx, userID, deduped, nowUTC)
}

// SaveFulltext stores extracted fulltext HTML and updates FTS5/sync_seq atomically.
func (s *EntryService) SaveFulltext(ctx context.Context, userID, entryID int64, contentHTML, plainText string) (*db.Entry, error) {
	if err := s.store.SaveEntryFulltext(ctx, userID, entryID, contentHTML, plainText); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, notFound("entry not found")
		}
		return nil, err
	}
	return s.Get(ctx, userID, entryID)
}

// SetMediaPinned toggles permanent offline media pinning for an entry owned by userID.
func (s *EntryService) SetMediaPinned(ctx context.Context, userID, entryID int64, pinned bool) (*db.Entry, error) {
	if err := s.store.SetEntryMediaPinned(ctx, userID, entryID, pinned); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, notFound("entry not found")
		}
		return nil, err
	}
	return s.Get(ctx, userID, entryID)
}

// ListBackfillFulltextIDs returns unread unarchived entry IDs lacking fulltext for a feed.
func (s *EntryService) ListBackfillFulltextIDs(ctx context.Context, userID, feedID int64, limit int) ([]int64, error) {
	return s.store.ListBackfillFulltextEntryIDs(ctx, userID, feedID, limit)
}
