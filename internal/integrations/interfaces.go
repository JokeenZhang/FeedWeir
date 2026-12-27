package integrations

import (
	"context"
	"io"

	"github.com/feedweir/feedweir/internal/db"
	"github.com/feedweir/feedweir/internal/exporter"
)

// NoteSyncResult describes the outcome of pushing a FeedWeir entry to an external note system.
type NoteSyncResult struct {
	DocID          string `json:"doc_id"`
	Path           string `json:"path"`
	Status         string `json:"status"`
	UploadedAssets int    `json:"uploaded_assets"`
}

// NoteSyncTarget abstracts an external note destination (e.g. SiYuan Note, Obsidian, Notion).
type NoteSyncTarget interface {
	Name() string
	SyncEntry(ctx context.Context, userID, entryID int64, force bool) (*NoteSyncResult, error)
}

// ContentRenderer abstracts an external HTML rendering backend (e.g. Firecrawl-compatible sidecar).
type ContentRenderer interface {
	Name() string
	RenderHTML(ctx context.Context, targetURL string, allowPrivate bool) ([]byte, error)
}

// ArchiveExporter abstracts portable Markdown and ZIP archive generation.
type ArchiveExporter interface {
	RenderEntryMarkdown(e db.Entry, anns []db.EntryAnnotation, opts exporter.MarkdownOptions) string
	ExportArchiveZIP(ctx context.Context, store *db.Store, userID int64, opts exporter.ArchiveOptions, w io.Writer) error
}
