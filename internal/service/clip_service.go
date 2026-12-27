package service

import (
	"context"
	"time"

	"github.com/feedweir/feedweir/internal/db"
)

// ClipService provides persistence operations for single-page web clipping.
type ClipService struct {
	store *db.Store
}

// NewClipService creates a ClipService backed by store.
func NewClipService(store *db.Store) *ClipService {
	return &ClipService{store: store}
}

// EnsureFeed ensures userID's virtual web clipper feed exists and returns its ID.
func (s *ClipService) EnsureFeed(ctx context.Context, userID int64) (int64, error) {
	return s.store.EnsureClipperFeed(ctx, userID)
}

// FindExisting checks whether normalizedURL already exists in userID's clipper feed.
func (s *ClipService) FindExisting(ctx context.Context, userID, feedID int64, normalizedURL string) (int64, bool, error) {
	return s.store.FindClipEntryByURL(ctx, userID, feedID, normalizedURL)
}

// ProtectDuplicate ensures an existing clipped entry remains read-later + media-pinned with requested tags.
func (s *ClipService) ProtectDuplicate(ctx context.Context, userID, entryID int64, tags []string, now time.Time) (*db.Entry, error) {
	if err := s.store.EnsureDuplicateClipProtected(ctx, userID, entryID, tags, now); err != nil {
		return nil, err
	}
	return s.store.GetEntryForUser(ctx, userID, entryID)
}

// Upsert inserts or refreshes a clipped entry, attaches tags, syncs FTS5, and returns (entry, concurrentDup, error).
func (s *ClipService) Upsert(ctx context.Context, p db.ClipUpsertParams) (*db.Entry, bool, error) {
	entryID, concurrentDup, err := s.store.UpsertClippedEntry(ctx, p)
	if err != nil {
		return nil, false, err
	}
	entry, err := s.store.GetEntryForUser(ctx, p.UserID, entryID)
	if err != nil || entry == nil {
		return nil, concurrentDup, err
	}
	return entry, concurrentDup, nil
}
