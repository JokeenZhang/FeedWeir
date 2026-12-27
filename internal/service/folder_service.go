package service

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/feedweir/feedweir/internal/db"
)

// FolderService provides user-scoped subscription folder operations shared across REST and other transports.
type FolderService struct {
	store *db.Store
}

// NewFolderService creates a FolderService backed by store.
func NewFolderService(store *db.Store) *FolderService {
	return &FolderService{store: store}
}

// List returns all folders owned by userID in display order.
func (s *FolderService) List(ctx context.Context, userID int64) ([]db.Folder, error) {
	return s.store.ListFoldersForUser(ctx, userID)
}

// Create validates input and creates a folder for userID.
func (s *FolderService) Create(ctx context.Context, userID int64, name string, sortOrder int) (*db.Folder, error) {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return nil, invalidInput("文件夹名称不能为空")
	}
	f, err := s.store.CreateFolder(ctx, userID, trimmed, sortOrder)
	if err != nil {
		return nil, conflict("文件夹名称已存在", err)
	}
	return f, nil
}

// Update validates optional fields and updates a folder owned by userID.
func (s *FolderService) Update(ctx context.Context, userID, folderID int64, name *string, sortOrder *int) (*db.Folder, error) {
	var cleanName *string
	if name != nil {
		trimmed := strings.TrimSpace(*name)
		if trimmed == "" {
			return nil, invalidInput("文件夹名称不能为空")
		}
		cleanName = &trimmed
	}
	f, err := s.store.UpdateFolder(ctx, userID, folderID, cleanName, sortOrder)
	if err != nil {
		if errors.Is(err, db.ErrFolderNameConflict) {
			return nil, conflict(err.Error(), err)
		}
		if errors.Is(err, sql.ErrNoRows) {
			return nil, notFound("folder not found")
		}
		return nil, err
	}
	return f, nil
}

// Delete removes a folder owned by userID.
func (s *FolderService) Delete(ctx context.Context, userID, folderID int64) error {
	if err := s.store.DeleteFolder(ctx, userID, folderID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return notFound("folder not found")
		}
		return err
	}
	return nil
}
