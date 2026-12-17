package opml

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/xml"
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
		WHERE user_id = ? AND unsubscribed_at IS NULL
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
