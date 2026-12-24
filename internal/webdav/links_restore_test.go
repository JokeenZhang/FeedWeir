package webdav

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/feedweir/feedweir/internal/db"
	"github.com/feedweir/feedweir/internal/exporter"
)

func TestFullArchiveExportAndRestoreEntryLinksAndMentions(t *testing.T) {
	ctx := context.Background()

	// 1. Build source store with two entries, a manual link, and an annotation mentioning both an existing and a deleted entry.
	srcStore, err := db.Open(t.TempDir())
	if err != nil {
		t.Fatalf("open src store: %v", err)
	}
	defer srcStore.Close()

	resU, err := srcStore.DB.ExecContext(ctx, `INSERT INTO users(username, password_hash, role) VALUES ('alice', 'hash', 'user')`)
	if err != nil {
		t.Fatal(err)
	}
	srcUID, _ := resU.LastInsertId()
	resF, err := srcStore.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (?, 'Blog', 'https://blog.example.com/rss')`, srcUID)
	if err != nil {
		t.Fatal(err)
	}
	srcFID, _ := resF.LastInsertId()

	now := time.Now().UTC()
	insEntry := func(st *db.Store, uid, fid int64, guid, title string) int64 {
		r, e := st.DB.ExecContext(ctx, `
			INSERT INTO entries(user_id, feed_id, feed_title_snapshot, guid, title, url, summary, content_html, published_at)
			VALUES (?, ?, 'Blog', ?, ?, ?, 'sum', '<p>hello world</p>', ?)
		`, uid, fid, guid, title, "https://blog.example.com/"+guid, now)
		if e != nil {
			t.Fatal(e)
		}
		id, _ := r.LastInsertId()
		return id
	}

	srcE1 := insEntry(srcStore, srcUID, srcFID, "g1", "源文章一")
	srcE2 := insEntry(srcStore, srcUID, srcFID, "g2", "源文章二")

	if _, err := srcStore.CreateManualEntryLink(ctx, srcUID, srcE1, srcE2, "原始手动备注"); err != nil {
		t.Fatalf("create src manual link: %v", err)
	}
	if _, err := srcStore.CreateEntryAnnotation(ctx, srcUID, srcE1, db.EntryAnnotation{
		ViewMode:  "feed",
		QuoteText: "hello world",
		Note:      fmt.Sprintf("参考 [[entry:%d|源文章二]] 与已删 [[entry:999|已删旧文]]", srcE2),
	}); err != nil {
		t.Fatalf("create src annotation: %v", err)
	}

	var zipBuf bytes.Buffer
	if err := exporter.BuildArchiveZIP(ctx, srcStore, srcUID, &zipBuf); err != nil {
		t.Fatalf("BuildArchiveZIP: %v", err)
	}
	zr, err := zip.NewReader(bytes.NewReader(zipBuf.Bytes()), int64(zipBuf.Len()))
	if err != nil {
		t.Fatalf("zip.NewReader: %v", err)
	}
	_, meta, err := extractMetadataFromZIPReader(zr)
	if err != nil {
		t.Fatalf("extractMetadataFromZIPReader: %v", err)
	}
	if len(meta.EntryLinks) != 1 {
		t.Fatalf("expected 1 exported manual link, got %+v", meta.EntryLinks)
	}

	// 2. Restore into a destination store that already has an unrelated entry (so entry IDs shift!).
	dstStore, err := db.Open(t.TempDir())
	if err != nil {
		t.Fatalf("open dst store: %v", err)
	}
	defer dstStore.Close()

	resDU, _ := dstStore.DB.ExecContext(ctx, `INSERT INTO users(username, password_hash, role) VALUES ('alice', 'hash', 'user')`)
	dstUID, _ := resDU.LastInsertId()
	resDF, _ := dstStore.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (?, 'Other', 'https://other.example.com/rss')`, dstUID)
	dstOtherFID, _ := resDF.LastInsertId()
	// Pre-populate unrelated entries so restored IDs are guaranteed to differ from source IDs,
	// and also insert an entry at id=999 to prove dead mention [[entry:999|已删旧文]] does NOT hijack it.
	_ = insEntry(dstStore, dstUID, dstOtherFID, "unrelated-1", "无关文章")
	if _, err := dstStore.DB.ExecContext(ctx, `
		INSERT INTO entries(id, user_id, feed_id, feed_title_snapshot, guid, title, url, summary, content_html, published_at)
		VALUES (999, ?, ?, 'Other', 'unrelated-999', '目标库999号无关文章', 'https://other.example.com/999', 's', '<p>x</p>', ?)
	`, dstUID, dstOtherFID, now); err != nil {
		t.Fatal(err)
	}

	summary := &RestoreSummary{Filename: "test.zip", Mode: "full"}
	feedIDMap, feedTitleByNewID, err := restoreFeedsFromArchive(ctx, dstStore, dstUID, meta.Folders, meta.Feeds, summary)
	if err != nil {
		t.Fatalf("restoreFeedsFromArchive: %v", err)
	}
	entryIDMap, _, err := restoreEntriesFromArchive(ctx, dstStore, dstUID, meta.Entries, feedIDMap, feedTitleByNewID, map[string]bool{}, summary)
	if err != nil {
		t.Fatalf("restoreEntriesFromArchive: %v", err)
	}
	if err := restoreAnnotationsFromArchive(ctx, dstStore, dstUID, meta.Annotations, entryIDMap, summary); err != nil {
		t.Fatalf("restoreAnnotationsFromArchive: %v", err)
	}
	if err := restoreEntryLinksFromArchive(ctx, dstStore, dstUID, meta.EntryLinks, entryIDMap, summary); err != nil {
		t.Fatalf("restoreEntryLinksFromArchive: %v", err)
	}

	if summary.RestoredLinks != 1 {
		t.Fatalf("expected RestoredLinks=1, got %d", summary.RestoredLinks)
	}

	dstE1 := entryIDMap[srcE1]
	dstE2 := entryIDMap[srcE2]
	if dstE1 == srcE1 || dstE2 == srcE2 {
		t.Fatalf("expected shifted entry IDs in destination store, got src=(%d,%d) dst=(%d,%d)", srcE1, srcE2, dstE1, dstE2)
	}

	// Verify both manual link and mention link point to remapped dstE2, NOT srcE2 or 999.
	linksE1, err := dstStore.ListEntryLinks(ctx, dstUID, dstE1)
	if err != nil {
		t.Fatalf("ListEntryLinks dstE1: %v", err)
	}
	if len(linksE1.Outgoing) != 2 {
		t.Fatalf("expected 2 outgoing links (1 manual + 1 remapped mention) on dstE1, got %+v", linksE1.Outgoing)
	}
	for _, l := range linksE1.Outgoing {
		if l.PeerEntryID != dstE2 {
			t.Fatalf("expected outgoing peer %d, got %+v", dstE2, l)
		}
	}
	// Entry 999 must have ZERO incoming links (dead mention degraded to plain text @已删旧文).
	links999, err := dstStore.ListEntryLinks(ctx, dstUID, 999)
	if err != nil {
		t.Fatalf("ListEntryLinks 999: %v", err)
	}
	if len(links999.Incoming) != 0 {
		t.Fatalf("dead mention must NOT hijack unrelated entry 999, got %+v", links999.Incoming)
	}
	annsE1, err := dstStore.ListEntryAnnotations(ctx, dstUID, dstE1)
	if err != nil || len(annsE1) != 1 {
		t.Fatalf("expected 1 restored annotation on dstE1, got %v %+v", err, annsE1)
	}
	if !strings.Contains(annsE1[0].Note, fmt.Sprintf("[[entry:%d|源文章二]]", dstE2)) || !strings.Contains(annsE1[0].Note, "@已删旧文") {
		t.Fatalf("unexpected remapped annotation note: %q", annsE1[0].Note)
	}

	// 3. Modify manual link note locally, then re-run restore: local note must NOT be overwritten and RestoredLinks must stay 0.
	if _, err := dstStore.CreateManualEntryLink(ctx, dstUID, dstE1, dstE2, "本地修改后的备注"); err != nil {
		t.Fatal(err)
	}
	summary2 := &RestoreSummary{Filename: "test.zip", Mode: "full"}
	if err := restoreEntryLinksFromArchive(ctx, dstStore, dstUID, meta.EntryLinks, entryIDMap, summary2); err != nil {
		t.Fatalf("second restoreEntryLinksFromArchive: %v", err)
	}
	if summary2.RestoredLinks != 0 {
		t.Fatalf("expected idempotent second restore RestoredLinks=0, got %d", summary2.RestoredLinks)
	}
	linksAfter, err := dstStore.ListEntryLinks(ctx, dstUID, dstE1)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range linksAfter.Outgoing {
		if l.RelationType == "manual" && l.Note != "本地修改后的备注" {
			t.Fatalf("second restore overwrote locally edited note: got %q", l.Note)
		}
	}
}
