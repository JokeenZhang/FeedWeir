package opml

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/feedweir/feedweir/internal/db"
	"github.com/feedweir/feedweir/internal/httputil"
)

// Document represents an OPML 2.0 XML document.
type Document struct {
	XMLName xml.Name `xml:"opml"`
	Version string   `xml:"version,attr"`
	Head    Head     `xml:"head"`
	Body    Body     `xml:"body"`
}

// Head holds OPML metadata.
type Head struct {
	Title       string `xml:"title"`
	DateCreated string `xml:"dateCreated,omitempty"`
}

// Body wraps top-level outlines.
type Body struct {
	Outlines []Outline `xml:"outline"`
}

// Outline represents either a folder or a feed subscription.
type Outline struct {
	Text     string    `xml:"text,attr,omitempty"`
	Title    string    `xml:"title,attr,omitempty"`
	Type     string    `xml:"type,attr,omitempty"`
	XMLURL   string    `xml:"xmlUrl,attr,omitempty"`
	HTMLURL  string    `xml:"htmlUrl,attr,omitempty"`
	Outlines []Outline `xml:"outline,omitempty"`
}

// CanonicalFeedURLKey normalizes a feed URL for deduplication across case, default ports, fragments, and trailing slashes.
func CanonicalFeedURLKey(raw string) string {
	return db.CanonicalFeedURLKey(raw)
}

// ImportOptions customizes OPML import behavior.
type ImportOptions struct {
	DeferUnsubscribed bool
}

// UnsubscribedCandidate describes an OPML feed matching a previously unsubscribed subscription.
type UnsubscribedCandidate struct {
	FeedID         int64  `json:"feed_id,omitempty"`
	FeedURL        string `json:"feed_url"`
	Title          string `json:"title"`
	SiteURL        string `json:"site_url"`
	FolderName     string `json:"folder_name,omitempty"`
	UnsubscribedAt string `json:"unsubscribed_at,omitempty"`
	CleanupMode    string `json:"cleanup_mode,omitempty"`
}

// ErrInvalidFeedURL indicates a malformed or non-HTTP(S) feed URL in OPML import input.
var ErrInvalidFeedURL = errors.New("无效的订阅源地址")

// PreviewStatus describes the current subscription status of an OPML feed item.
const (
	PreviewStatusNew          = "new"
	PreviewStatusActive       = "active"
	PreviewStatusArchived     = "archived"
	PreviewStatusUnsubscribed = "unsubscribed"
)

// PreviewItem describes a parsed OPML feed item annotated with the user's current subscription status.
type PreviewItem struct {
	FeedURL            string `json:"feed_url"`
	CanonicalURL       string `json:"canonical_url"`
	Title              string `json:"title"`
	SiteURL            string `json:"site_url"`
	FolderName         string `json:"folder_name,omitempty"`
	Status             string `json:"status"`
	ExistingFeedID     int64  `json:"existing_feed_id,omitempty"`
	ExistingTitle      string `json:"existing_title,omitempty"`
	ExistingFolderName string `json:"existing_folder_name,omitempty"`
	ArchivedAt         string `json:"archived_at,omitempty"`
	UnsubscribedAt     string `json:"unsubscribed_at,omitempty"`
	CleanupMode        string `json:"cleanup_mode,omitempty"`
}

// PreviewSummary aggregates counts across all parsed items in an OPML file.
type PreviewSummary struct {
	Total                int `json:"total"`
	NewCount             int `json:"new_count"`
	ActiveCount          int `json:"active_count"`
	ArchivedCount        int `json:"archived_count"`
	UnsubscribedCount    int `json:"unsubscribed_count"`
	InvalidCount         int `json:"invalid_count"`
	DuplicateInFileCount int `json:"duplicate_in_file_count"`
}

// PreviewResult is returned by Preview without mutating the database.
type PreviewResult struct {
	Summary PreviewSummary `json:"summary"`
	Items   []PreviewItem  `json:"items"`
}

// SelectedFeedInput describes one user-confirmed OPML feed to import or restore.
type SelectedFeedInput struct {
	FeedURL    string `json:"feed_url"`
	Title      string `json:"title"`
	SiteURL    string `json:"site_url"`
	FolderName string `json:"folder_name"`
}

// ImportSelectedResult summarizes counts from a confirmed OPML batch import.
type ImportSelectedResult struct {
	ImportedFeeds   int     `json:"imported_feeds"`
	RestoredFeeds   int     `json:"restored_feeds"`
	UnarchivedFeeds int     `json:"unarchived_feeds"`
	SkippedFeeds    int     `json:"skipped_feeds"`
	CreatedFolders  int     `json:"created_folders"`
	NewFeedIDs      []int64 `json:"new_feed_ids"`
}

// ImportResult summarizes OPML import counts.
type ImportResult struct {
	ImportedFeeds          int                     `json:"imported_feeds"`
	RestoredFeeds          int                     `json:"restored_feeds"`
	SkippedFeeds           int                     `json:"skipped_feeds"`
	CreatedFolders         int                     `json:"created_folders"`
	NewFeedIDs             []int64                 `json:"new_feed_ids"`
	UnsubscribedCandidates []UnsubscribedCandidate `json:"unsubscribed_candidates,omitempty"`
}

// Import parses an OPML stream and creates folders and feeds for userID while deduplicating by normalized feed_url
// and restoring previously unsubscribed feeds in place without duplicating historical entries.
func Import(ctx context.Context, store *db.Store, userID int64, r io.Reader) (*ImportResult, error) {
	return ImportWithOptions(ctx, store, userID, r, ImportOptions{})
}

// ImportWithOptions parses an OPML stream and optionally defers previously unsubscribed feeds to explicit confirmation.
func ImportWithOptions(ctx context.Context, store *db.Store, userID int64, r io.Reader, opts ImportOptions) (*ImportResult, error) {
	data, err := io.ReadAll(io.LimitReader(r, 10*1024*1024))
	if err != nil {
		return nil, err
	}
	var doc Document
	if err := xml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("invalid OPML XML: %w", err)
	}

	defaultInterval, _ := strconv.Atoi(store.GetSetting(ctx, "default_refresh_min"))
	if defaultInterval <= 0 {
		defaultInterval = 30
	}
	res := &ImportResult{NewFeedIDs: []int64{}}

	type existingFeedInfo struct {
		id             int64
		title          string
		unsubscribed   bool
		unsubscribedAt string
	}
	existingByKey := make(map[string]existingFeedInfo)
	fRows, err := store.DB.QueryContext(ctx, `
		SELECT id, title, feed_url, unsubscribed_at
		FROM feeds
		WHERE user_id = ?
		ORDER BY (unsubscribed_at IS NOT NULL) ASC, id ASC
	`, userID)
	if err != nil {
		return nil, err
	}
	for fRows.Next() {
		var id int64
		var title, fURL string
		var unsub sql.NullTime
		if scanErr := fRows.Scan(&id, &title, &fURL, &unsub); scanErr != nil {
			fRows.Close()
			return nil, scanErr
		}
		key := CanonicalFeedURLKey(fURL)
		if key != "" {
			if _, exists := existingByKey[key]; !exists {
				unsubStr := ""
				if unsub.Valid {
					unsubStr = unsub.Time.UTC().Format(time.RFC3339)
				}
				existingByKey[key] = existingFeedInfo{
					id:             id,
					title:          title,
					unsubscribed:   unsub.Valid,
					unsubscribedAt: unsubStr,
				}
			}
		}
	}
	fRows.Close()
	if err := fRows.Err(); err != nil {
		return nil, err
	}

	historyByKey, err := store.ListUnsubscribedFeedHistory(ctx, userID)
	if err != nil {
		return nil, err
	}
	seenInFile := make(map[string]bool)

	var walk func(outlines []Outline, folderID *int64, folderName string) error
	walk = func(outlines []Outline, folderID *int64, folderName string) error {
		for _, o := range outlines {
			xmlURL := strings.TrimSpace(o.XMLURL)
			name := firstNonEmpty(o.Title, o.Text)
			if xmlURL == "" && len(o.Outlines) > 0 {
				nextFolderName := firstNonEmpty(name, "未命名分类")
				fid, created, err := ensureFolder(ctx, store, userID, nextFolderName)
				if err != nil {
					return err
				}
				if created {
					res.CreatedFolders++
				}
				if err := walk(o.Outlines, &fid, nextFolderName); err != nil {
					return err
				}
				continue
			}

			if xmlURL != "" {
				parsedURL, pErr := url.Parse(xmlURL)
				scheme := ""
				if parsedURL != nil {
					scheme = strings.ToLower(parsedURL.Scheme)
				}
				if pErr != nil || (scheme != "http" && scheme != "https") || parsedURL.Host == "" {
					res.SkippedFeeds++
					continue
				}
				key := CanonicalFeedURLKey(xmlURL)
				if seenInFile[key] {
					res.SkippedFeeds++
					continue
				}
				seenInFile[key] = true
				siteURL := httputil.SafeExternalURL(o.HTMLURL)

				if existing, ok := existingByKey[key]; ok {
					if !existing.unsubscribed {
						res.SkippedFeeds++
						continue
					}
					if opts.DeferUnsubscribed {
						hist := historyByKey[key]
						cleanupMode := hist.CleanupMode
						if cleanupMode == "" {
							cleanupMode = "none"
						}
						unsubAt := existing.unsubscribedAt
						if unsubAt == "" && !hist.UnsubscribedAt.IsZero() {
							unsubAt = hist.UnsubscribedAt.UTC().Format(time.RFC3339)
						}
						res.UnsubscribedCandidates = append(res.UnsubscribedCandidates, UnsubscribedCandidate{
							FeedID:         existing.id,
							FeedURL:        xmlURL,
							Title:          firstNonEmpty(name, existing.title),
							SiteURL:        siteURL,
							FolderName:     folderName,
							UnsubscribedAt: unsubAt,
							CleanupMode:    cleanupMode,
						})
						continue
					}
					// Restore unsubscribed feed in place, preserving its feed_id and historical entries.
					if _, err := store.DB.ExecContext(ctx, `
						UPDATE feeds
						SET unsubscribed_at = NULL,
						    archived_at = NULL,
						    folder_id = COALESCE(?, folder_id),
						    next_fetch_at = NULL,
						    updated_at = CURRENT_TIMESTAMP
						WHERE id = ? AND user_id = ?
					`, folderID, existing.id, userID); err != nil {
						return err
					}
					if cErr := store.ClearUnsubscribedFeedHistory(ctx, userID, xmlURL); cErr != nil {
						return cErr
					}
					existing.unsubscribed = false
					existingByKey[key] = existing
					res.RestoredFeeds++
					res.NewFeedIDs = append(res.NewFeedIDs, existing.id)
					continue
				}

				if opts.DeferUnsubscribed {
					if hist, ok := historyByKey[key]; ok {
						res.UnsubscribedCandidates = append(res.UnsubscribedCandidates, UnsubscribedCandidate{
							FeedURL:        xmlURL,
							Title:          firstNonEmpty(name, hist.Title),
							SiteURL:        siteURL,
							FolderName:     folderName,
							UnsubscribedAt: hist.UnsubscribedAt.UTC().Format(time.RFC3339),
							CleanupMode:    hist.CleanupMode,
						})
						continue
					}
				}

				title := firstNonEmpty(name, xmlURL)
				insertRes, err := store.DB.ExecContext(ctx, `
					INSERT INTO feeds(user_id, folder_id, title, feed_url, site_url, refresh_interval_min)
					VALUES (?, ?, ?, ?, ?, ?)
				`, userID, folderID, title, xmlURL, siteURL, defaultInterval)
				if err != nil {
					return err
				}
				if cErr := store.ClearUnsubscribedFeedHistory(ctx, userID, xmlURL); cErr != nil {
					return cErr
				}
				newID, _ := insertRes.LastInsertId()
				existingByKey[key] = existingFeedInfo{id: newID, title: title, unsubscribed: false}
				res.ImportedFeeds++
				res.NewFeedIDs = append(res.NewFeedIDs, newID)
			}

			if len(o.Outlines) > 0 {
				if err := walk(o.Outlines, folderID, folderName); err != nil {
					return err
				}
			}
		}
		return nil
	}

	if err := walk(doc.Body.Outlines, nil, ""); err != nil {
		return nil, err
	}
	return res, nil
}

// Preview parses an OPML stream read-only and annotates every unique valid feed with its current status for userID.
func Preview(ctx context.Context, store *db.Store, userID int64, r io.Reader) (*PreviewResult, error) {
	data, err := io.ReadAll(io.LimitReader(r, 10*1024*1024))
	if err != nil {
		return nil, err
	}
	var doc Document
	if err := xml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("invalid OPML XML: %w", err)
	}

	folderNameByID := make(map[int64]string)
	flRows, err := store.DB.QueryContext(ctx, `SELECT id, name FROM folders WHERE user_id = ?`, userID)
	if err != nil {
		return nil, err
	}
	for flRows.Next() {
		var fid int64
		var fname string
		if scanErr := flRows.Scan(&fid, &fname); scanErr != nil {
			flRows.Close()
			return nil, scanErr
		}
		folderNameByID[fid] = fname
	}
	flRows.Close()
	if err := flRows.Err(); err != nil {
		return nil, err
	}

	type existingFeedState struct {
		id             int64
		title          string
		folderName     string
		archived       bool
		archivedAt     string
		unsubscribed   bool
		unsubscribedAt string
	}
	existingByKey := make(map[string]existingFeedState)
	fRows, err := store.DB.QueryContext(ctx, `
		SELECT id, folder_id, title, feed_url, archived_at, unsubscribed_at
		FROM feeds
		WHERE user_id = ?
		ORDER BY (unsubscribed_at IS NOT NULL) ASC, (archived_at IS NOT NULL) ASC, id ASC
	`, userID)
	if err != nil {
		return nil, err
	}
	for fRows.Next() {
		var id int64
		var folderID sql.NullInt64
		var title, fURL string
		var archivedAt, unsubAt sql.NullTime
		if scanErr := fRows.Scan(&id, &folderID, &title, &fURL, &archivedAt, &unsubAt); scanErr != nil {
			fRows.Close()
			return nil, scanErr
		}
		key := CanonicalFeedURLKey(fURL)
		if key == "" {
			continue
		}
		if _, exists := existingByKey[key]; exists {
			continue
		}
		st := existingFeedState{
			id:           id,
			title:        title,
			archived:     archivedAt.Valid,
			unsubscribed: unsubAt.Valid,
		}
		if folderID.Valid {
			st.folderName = folderNameByID[folderID.Int64]
		}
		if archivedAt.Valid {
			st.archivedAt = archivedAt.Time.UTC().Format(time.RFC3339)
		}
		if unsubAt.Valid {
			st.unsubscribedAt = unsubAt.Time.UTC().Format(time.RFC3339)
		}
		existingByKey[key] = st
	}
	fRows.Close()
	if err := fRows.Err(); err != nil {
		return nil, err
	}

	historyByKey, err := store.ListUnsubscribedFeedHistory(ctx, userID)
	if err != nil {
		return nil, err
	}

	res := &PreviewResult{
		Items: []PreviewItem{},
	}
	seenInFile := make(map[string]bool)

	var walk func(outlines []Outline, folderName string)
	walk = func(outlines []Outline, folderName string) {
		for _, o := range outlines {
			xmlURL := strings.TrimSpace(o.XMLURL)
			name := firstNonEmpty(o.Title, o.Text)
			if xmlURL == "" && len(o.Outlines) > 0 {
				nextFolderName := firstNonEmpty(name, "未命名分类")
				walk(o.Outlines, nextFolderName)
				continue
			}

			if xmlURL != "" {
				parsedURL, pErr := url.Parse(xmlURL)
				scheme := ""
				if parsedURL != nil {
					scheme = strings.ToLower(parsedURL.Scheme)
				}
				if pErr != nil || (scheme != "http" && scheme != "https") || parsedURL.Host == "" {
					res.Summary.InvalidCount++
					continue
				}
				key := CanonicalFeedURLKey(xmlURL)
				if key == "" {
					res.Summary.InvalidCount++
					continue
				}
				if seenInFile[key] {
					res.Summary.DuplicateInFileCount++
					continue
				}
				seenInFile[key] = true

				siteURL := httputil.SafeExternalURL(o.HTMLURL)
				item := PreviewItem{
					FeedURL:      xmlURL,
					CanonicalURL: key,
					Title:        firstNonEmpty(name, xmlURL),
					SiteURL:      siteURL,
					FolderName:   folderName,
					Status:       PreviewStatusNew,
				}

				if existing, ok := existingByKey[key]; ok {
					item.ExistingFeedID = existing.id
					item.ExistingTitle = existing.title
					item.ExistingFolderName = existing.folderName
					if !existing.unsubscribed && !existing.archived {
						item.Status = PreviewStatusActive
						res.Summary.ActiveCount++
					} else if !existing.unsubscribed && existing.archived {
						item.Status = PreviewStatusArchived
						item.ArchivedAt = existing.archivedAt
						res.Summary.ArchivedCount++
					} else {
						item.Status = PreviewStatusUnsubscribed
						hist := historyByKey[key]
						cleanupMode := hist.CleanupMode
						if cleanupMode == "" {
							cleanupMode = "none"
						}
						unsubAt := existing.unsubscribedAt
						if unsubAt == "" && !hist.UnsubscribedAt.IsZero() {
							unsubAt = hist.UnsubscribedAt.UTC().Format(time.RFC3339)
						}
						item.UnsubscribedAt = unsubAt
						item.CleanupMode = cleanupMode
						res.Summary.UnsubscribedCount++
					}
				} else if hist, ok := historyByKey[key]; ok {
					item.Status = PreviewStatusUnsubscribed
					item.ExistingTitle = hist.Title
					item.UnsubscribedAt = hist.UnsubscribedAt.UTC().Format(time.RFC3339)
					item.CleanupMode = hist.CleanupMode
					res.Summary.UnsubscribedCount++
				} else {
					res.Summary.NewCount++
				}

				res.Summary.Total++
				res.Items = append(res.Items, item)
			}

			if len(o.Outlines) > 0 {
				walk(o.Outlines, folderName)
			}
		}
	}

	walk(doc.Body.Outlines, "")
	return res, nil
}

// ImportSelected atomically imports, unarchives, or restores the user-confirmed OPML feed items.
func ImportSelected(ctx context.Context, store *db.Store, userID int64, items []SelectedFeedInput) (*ImportSelectedResult, error) {
	res := &ImportSelectedResult{NewFeedIDs: []int64{}}
	if len(items) == 0 {
		return res, nil
	}

	type cleanItem struct {
		feedURL    string
		canonKey   string
		title      string
		siteURL    string
		folderName string
	}
	cleaned := make([]cleanItem, 0, len(items))
	seen := make(map[string]bool, len(items))
	for _, raw := range items {
		feedURL := strings.TrimSpace(raw.FeedURL)
		if feedURL == "" {
			res.SkippedFeeds++
			continue
		}
		parsedURL, pErr := url.Parse(feedURL)
		scheme := ""
		if parsedURL != nil {
			scheme = strings.ToLower(parsedURL.Scheme)
		}
		if pErr != nil || (scheme != "http" && scheme != "https") || parsedURL.Host == "" {
			return nil, fmt.Errorf("%w: %s", ErrInvalidFeedURL, feedURL)
		}
		canonKey := CanonicalFeedURLKey(feedURL)
		if canonKey == "" || seen[canonKey] {
			res.SkippedFeeds++
			continue
		}
		seen[canonKey] = true
		cleaned = append(cleaned, cleanItem{
			feedURL:    feedURL,
			canonKey:   canonKey,
			title:      strings.TrimSpace(raw.Title),
			siteURL:    httputil.SafeExternalURL(raw.SiteURL),
			folderName: strings.TrimSpace(raw.FolderName),
		})
	}
	if len(cleaned) == 0 {
		return res, nil
	}

	defaultInterval, _ := strconv.Atoi(store.GetSetting(ctx, "default_refresh_min"))
	if defaultInterval <= 0 {
		defaultInterval = 30
	}

	tx, err := store.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	type existingFeedInfo struct {
		id           int64
		hasFolder    bool
		archived     bool
		unsubscribed bool
	}
	existingByKey := make(map[string]existingFeedInfo)
	fRows, err := tx.QueryContext(ctx, `
		SELECT id, folder_id, feed_url, archived_at, unsubscribed_at
		FROM feeds
		WHERE user_id = ?
		ORDER BY (unsubscribed_at IS NOT NULL) ASC, (archived_at IS NOT NULL) ASC, id ASC
	`, userID)
	if err != nil {
		return nil, err
	}
	for fRows.Next() {
		var fid int64
		var folderID sql.NullInt64
		var fURL string
		var archivedAt, unsubAt sql.NullTime
		if scanErr := fRows.Scan(&fid, &folderID, &fURL, &archivedAt, &unsubAt); scanErr != nil {
			fRows.Close()
			return nil, scanErr
		}
		if key := CanonicalFeedURLKey(fURL); key != "" {
			if _, exists := existingByKey[key]; !exists {
				existingByKey[key] = existingFeedInfo{
					id:           fid,
					hasFolder:    folderID.Valid,
					archived:     archivedAt.Valid,
					unsubscribed: unsubAt.Valid,
				}
			}
		}
	}
	fRows.Close()
	if err := fRows.Err(); err != nil {
		return nil, err
	}

	folderCache := make(map[string]int64)
	resolveFolder := func(name string) (*int64, error) {
		if name == "" {
			return nil, nil
		}
		if cachedID, ok := folderCache[name]; ok {
			id := cachedID
			return &id, nil
		}
		var fid int64
		qErr := tx.QueryRowContext(ctx, `SELECT id FROM folders WHERE user_id = ? AND name = ?`, userID, name).Scan(&fid)
		if qErr == sql.ErrNoRows {
			insRes, iErr := tx.ExecContext(ctx, `INSERT INTO folders(user_id, name) VALUES (?, ?)`, userID, name)
			if iErr != nil {
				return nil, iErr
			}
			fid, _ = insRes.LastInsertId()
			res.CreatedFolders++
		} else if qErr != nil {
			return nil, qErr
		}
		folderCache[name] = fid
		id := fid
		return &id, nil
	}

	for _, item := range cleaned {
		existing, exists := existingByKey[item.canonKey]
		if exists && !existing.unsubscribed && !existing.archived {
			res.SkippedFeeds++
			continue
		}

		if exists && !existing.unsubscribed && existing.archived {
			var fallbackFolderID *int64
			if !existing.hasFolder {
				var fErr error
				fallbackFolderID, fErr = resolveFolder(item.folderName)
				if fErr != nil {
					return nil, fErr
				}
			}
			if _, uErr := tx.ExecContext(ctx, `
				UPDATE feeds
				SET archived_at = NULL,
				    folder_id = COALESCE(folder_id, ?),
				    next_fetch_at = NULL,
				    updated_at = CURRENT_TIMESTAMP
				WHERE id = ? AND user_id = ?
			`, fallbackFolderID, existing.id, userID); uErr != nil {
				return nil, uErr
			}
			existing.archived = false
			existing.hasFolder = existing.hasFolder || fallbackFolderID != nil
			existingByKey[item.canonKey] = existing
			res.UnarchivedFeeds++
			res.NewFeedIDs = append(res.NewFeedIDs, existing.id)
			continue
		}

		folderID, fErr := resolveFolder(item.folderName)
		if fErr != nil {
			return nil, fErr
		}

		if exists && existing.unsubscribed {
			if _, uErr := tx.ExecContext(ctx, `
				UPDATE feeds
				SET unsubscribed_at = NULL,
				    archived_at = NULL,
				    folder_id = COALESCE(?, folder_id),
				    next_fetch_at = NULL,
				    updated_at = CURRENT_TIMESTAMP
				WHERE id = ? AND user_id = ?
			`, folderID, existing.id, userID); uErr != nil {
				return nil, uErr
			}
			if _, hErr := tx.ExecContext(ctx, `DELETE FROM unsubscribed_feed_history WHERE user_id = ? AND canonical_url = ?`, userID, item.canonKey); hErr != nil {
				return nil, hErr
			}
			existing.unsubscribed = false
			existing.archived = false
			existingByKey[item.canonKey] = existing
			res.RestoredFeeds++
			res.NewFeedIDs = append(res.NewFeedIDs, existing.id)
			continue
		}

		title := item.title
		if title == "" {
			title = item.feedURL
		}
		insRes, iErr := tx.ExecContext(ctx, `
			INSERT INTO feeds(user_id, folder_id, title, feed_url, site_url, refresh_interval_min)
			VALUES (?, ?, ?, ?, ?, ?)
		`, userID, folderID, title, item.feedURL, item.siteURL, defaultInterval)
		if iErr != nil {
			return nil, iErr
		}
		newID, _ := insRes.LastInsertId()
		if _, hErr := tx.ExecContext(ctx, `DELETE FROM unsubscribed_feed_history WHERE user_id = ? AND canonical_url = ?`, userID, item.canonKey); hErr != nil {
			return nil, hErr
		}
		existingByKey[item.canonKey] = existingFeedInfo{id: newID}
		res.ImportedFeeds++
		res.NewFeedIDs = append(res.NewFeedIDs, newID)
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return res, nil
}

// Export serializes all folders and feeds owned by userID as an OPML 2.0 XML payload.
func Export(ctx context.Context, store *db.Store, userID int64) ([]byte, error) {
	folders := make(map[int64]string)
	var folderOrder []int64
	rows, err := store.DB.QueryContext(ctx, `SELECT id, name FROM folders WHERE user_id = ? ORDER BY sort_order ASC, id ASC`, userID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id int64
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			rows.Close()
			return nil, err
		}
		folders[id] = name
		folderOrder = append(folderOrder, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	grouped := make(map[int64][]Outline)
	var topLevel []Outline

	fRows, err := store.DB.QueryContext(ctx, `
		SELECT folder_id, title, feed_url, site_url
		FROM feeds
		WHERE user_id = ? AND unsubscribed_at IS NULL AND feed_url NOT LIKE 'feedweir://%'
		ORDER BY id ASC
	`, userID)
	if err != nil {
		return nil, err
	}
	for fRows.Next() {
		var folderID sql.NullInt64
		var title, feedURL, siteURL string
		if err := fRows.Scan(&folderID, &title, &feedURL, &siteURL); err != nil {
			fRows.Close()
			return nil, err
		}
		item := Outline{
			Text:    title,
			Title:   title,
			Type:    "rss",
			XMLURL:  feedURL,
			HTMLURL: siteURL,
		}
		if folderID.Valid {
			grouped[folderID.Int64] = append(grouped[folderID.Int64], item)
		} else {
			topLevel = append(topLevel, item)
		}
	}
	if err := fRows.Err(); err != nil {
		fRows.Close()
		return nil, err
	}
	fRows.Close()

	var bodyOutlines []Outline
	for _, fid := range folderOrder {
		items := grouped[fid]
		if len(items) == 0 {
			continue
		}
		name := folders[fid]
		bodyOutlines = append(bodyOutlines, Outline{
			Text:     name,
			Title:    name,
			Outlines: items,
		})
	}
	bodyOutlines = append(bodyOutlines, topLevel...)

	doc := Document{
		Version: "2.0",
		Head: Head{
			Title:       "讯堰 (FeedWeir) 订阅导出",
			DateCreated: time.Now().UTC().Format(time.RFC1123Z),
		},
		Body: Body{
			Outlines: bodyOutlines,
		},
	}

	var buf bytes.Buffer
	buf.WriteString(xml.Header)
	enc := xml.NewEncoder(&buf)
	enc.Indent("", "  ")
	if err := enc.Encode(doc); err != nil {
		return nil, err
	}
	buf.WriteByte('\n')
	return buf.Bytes(), nil
}

func ensureFolder(ctx context.Context, store *db.Store, userID int64, name string) (int64, bool, error) {
	var id int64
	err := store.DB.QueryRowContext(ctx, `SELECT id FROM folders WHERE user_id = ? AND name = ?`, userID, name).Scan(&id)
	if err == nil {
		return id, false, nil
	}
	if err != sql.ErrNoRows {
		return 0, false, err
	}
	res, err := store.DB.ExecContext(ctx, `INSERT INTO folders(user_id, name) VALUES (?, ?)`, userID, name)
	if err != nil {
		return 0, false, err
	}
	id, _ = res.LastInsertId()
	return id, true, nil
}

func firstNonEmpty(a, b string) string {
	if s := strings.TrimSpace(a); s != "" {
		return s
	}
	return strings.TrimSpace(b)
}
