package service

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/feedweir/feedweir/internal/db"
)

// TagService provides user-scoped tag CRUD and entry-tag binding logic shared across REST and MCP.
type TagService struct {
	store *db.Store
}

// NewTagService creates a TagService backed by store.
func NewTagService(store *db.Store) *TagService {
	return &TagService{store: store}
}

// List returns all tags owned by userID with attached entry counts.
func (s *TagService) List(ctx context.Context, userID int64) ([]db.Tag, error) {
	return s.store.ListTagsForUser(ctx, userID)
}

// Create validates and inserts a new tag for userID.
func (s *TagService) Create(ctx context.Context, userID int64, name, color string) (*db.Tag, error) {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return nil, invalidInput("标签名称不能为空")
	}
	c := strings.TrimSpace(color)
	if c == "" {
		c = "#0ea5e9"
	}
	t, err := s.store.CreateTag(ctx, userID, trimmed, c)
	if err != nil {
		return nil, conflict("标签名称已存在", err)
	}
	return t, nil
}

// Update modifies optional name/color fields on a tag owned by userID.
func (s *TagService) Update(ctx context.Context, userID, tagID int64, name, color *string) (*db.Tag, error) {
	t, err := s.store.UpdateTag(ctx, userID, tagID, name, color)
	if err != nil {
		if errors.Is(err, db.ErrTagNameConflict) {
			return nil, conflict("标签名称已存在或更新失败", err)
		}
		if errors.Is(err, sql.ErrNoRows) {
			return nil, notFound("tag not found")
		}
		return nil, err
	}
	return t, nil
}

// Delete removes a user-owned tag and bumps sync_seq on affected entries.
func (s *TagService) Delete(ctx context.Context, userID, tagID int64) error {
	if err := s.store.DeleteTag(ctx, userID, tagID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return notFound("tag not found")
		}
		return err
	}
	return nil
}

// AttachToEntry binds a user-owned tag to a user-owned entry and returns (updatedEntry, tagName, error).
func (s *TagService) AttachToEntry(ctx context.Context, userID, entryID, tagID int64) (*db.Entry, string, error) {
	entry, err := s.store.GetEntryForUser(ctx, userID, entryID)
	if err != nil {
		return nil, "", err
	}
	if entry == nil {
		return nil, "", notFound("entry not found")
	}
	tagName, err := s.store.AttachEntryTag(ctx, userID, entryID, tagID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, "", notFound("entry not found")
		}
		if errors.Is(err, db.ErrTagNotFound) {
			return nil, "", notFound("tag not found")
		}
		return nil, "", err
	}
	updated, err := s.store.GetEntryForUser(ctx, userID, entryID)
	if err != nil {
		return nil, "", err
	}
	if updated == nil {
		return nil, "", notFound("entry not found")
	}
	return updated, tagName, nil
}

// BatchAttachToEntries attaches tagID to all owned entries in entryIDs.
func (s *TagService) BatchAttachToEntries(ctx context.Context, userID int64, entryIDs []int64, tagID int64) ([]int64, string, error) {
	if len(entryIDs) == 0 || tagID <= 0 {
		return nil, "", invalidInput("请选择文章和标签")
	}
	appliedIDs, tagName, err := s.store.BatchAttachEntryTag(ctx, userID, entryIDs, tagID)
	if err != nil {
		if errors.Is(err, db.ErrTagNotFound) {
			return nil, "", notFound("tag not found")
		}
		return nil, "", err
	}
	return appliedIDs, tagName, nil
}

// DetachFromEntry removes tagID from a user-owned entry and returns the updated entry.
func (s *TagService) DetachFromEntry(ctx context.Context, userID, entryID, tagID int64) (*db.Entry, error) {
	entry, err := s.store.GetEntryForUser(ctx, userID, entryID)
	if err != nil {
		return nil, err
	}
	if entry == nil {
		return nil, notFound("entry not found")
	}
	if err := s.store.DetachEntryTag(ctx, userID, entryID, tagID); err != nil {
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

// CreateOrAttachNamed ensures a named tag exists for userID and attaches it to entryID.
func (s *TagService) CreateOrAttachNamed(ctx context.Context, userID, entryID int64, name, color string) (int64, bool, error) {
	tagID, attached, err := s.store.CreateOrAttachTag(ctx, userID, entryID, name, color)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, false, notFound("entry not found")
		}
		return 0, false, err
	}
	return tagID, attached, nil
}
