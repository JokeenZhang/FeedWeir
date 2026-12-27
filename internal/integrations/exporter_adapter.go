package integrations

import (
	"context"
	"io"

	"github.com/feedweir/feedweir/internal/db"
	"github.com/feedweir/feedweir/internal/exporter"
)

// DefaultArchiveExporter adapts internal/exporter to the ArchiveExporter interface.
type DefaultArchiveExporter struct{}

// NewDefaultArchiveExporter returns the default portable Markdown/ZIP archive exporter.
func NewDefaultArchiveExporter() *DefaultArchiveExporter {
	return &DefaultArchiveExporter{}
}

// RenderEntryMarkdown renders a single entry and its annotations as Markdown.
func (d *DefaultArchiveExporter) RenderEntryMarkdown(e db.Entry, anns []db.EntryAnnotation, opts exporter.MarkdownOptions) string {
	return exporter.RenderEntryMarkdown(e, anns, opts)
}

// ExportArchiveZIP streams a portable ZIP archive for userID into w.
func (d *DefaultArchiveExporter) ExportArchiveZIP(ctx context.Context, store *db.Store, userID int64, opts exporter.ArchiveOptions, w io.Writer) error {
	prepared, err := exporter.PrepareArchiveWithOptions(ctx, store, userID, opts)
	if err != nil {
		return err
	}
	return prepared.WriteZIP(w)
}
