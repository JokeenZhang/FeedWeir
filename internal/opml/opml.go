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
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return trimmed
	}
	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Host)
	if scheme == "http" && strings.HasSuffix(host, ":80") {
		host = strings.TrimSuffix(host, ":80")
	} else if scheme == "https" && strings.HasSuffix(host, ":443") {
		host = strings.TrimSuffix(host, ":443")
	}
	path := strings.TrimRight(u.EscapedPath(), "/")
	var b strings.Builder
	b.WriteString(scheme)
	b.WriteString("://")
	b.WriteString(host)
	b.WriteString(path)
	if u.RawQuery != "" {
		b.WriteByte('?')
		b.WriteString(u.RawQuery)
	}
	return b.String()
}

// ImportResult summarizes OPML import counts.
type ImportResult struct {
	ImportedFeeds  int     `json:"imported_feeds"`
	RestoredFeeds  int     `json:"restored_feeds"`
	SkippedFeeds   int     `json:"skipped_feeds"`
	CreatedFolders int     `json:"created_folders"`
	NewFeedIDs     []int64 `json:"new_feed_ids"`
}

// Import parses an OPML stream and creates folders and feeds for userID while deduplicating by normalized feed_url
// and restoring previously unsubscribed feeds in place without duplicating historical entries.
func Import(ctx context.Context, store *db.Store, userID int64, r io.Reader) (*ImportResult, error) {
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
		id           int64
		unsubscribed bool
	}
	existingByKey := make(map[string]existingFeedInfo)
	fRows, err := store.DB.QueryContext(ctx, `
		SELECT id, feed_url, unsubscribed_at
		FROM feeds
		WHERE user_id = ?
		ORDER BY (unsubscribed_at IS NOT NULL) ASC, id ASC
	`, userID)
	if err != nil {
		return nil, err
	}
	for fRows.Next() {
		var id int64
		var fURL string
		var unsub sql.NullTime
		if scanErr := fRows.Scan(&id, &fURL, &unsub); scanErr != nil {
			fRows.Close()
			return nil, scanErr
		}
		key := CanonicalFeedURLKey(fURL)
		if key != "" {
			if _, exists := existingByKey[key]; !exists {
				existingByKey[key] = existingFeedInfo{
					id:           id,
					unsubscribed: unsub.Valid,
				}
			}
		}
	}
	fRows.Close()
	if err := fRows.Err(); err != nil {
		return nil, err
	}
	seenInFile := make(map[string]bool)

	var walk func(outlines []Outline, folderID *int64) error
	walk = func(outlines []Outline, folderID *int64) error {
		for _, o := range outlines {
			xmlURL := strings.TrimSpace(o.XMLURL)
			name := firstNonEmpty(o.Title, o.Text)
			if xmlURL == "" && len(o.Outlines) > 0 {
				fid, created, err := ensureFolder(ctx, store, userID, firstNonEmpty(name, "未命名分类"))
				if err != nil {
					return err
				}
				if created {
					res.CreatedFolders++
				}
				if err := walk(o.Outlines, &fid); err != nil {
					return err
				}
				continue
			}

			if xmlURL != "" {
				key := CanonicalFeedURLKey(xmlURL)
				if seenInFile[key] {
					res.SkippedFeeds++
					continue
				}
				seenInFile[key] = true

				if existing, ok := existingByKey[key]; ok {
					if !existing.unsubscribed {
						res.SkippedFeeds++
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
					existing.unsubscribed = false
					existingByKey[key] = existing
					res.RestoredFeeds++
					res.NewFeedIDs = append(res.NewFeedIDs, existing.id)
					continue
				}

				title := firstNonEmpty(name, xmlURL)
				siteURL := strings.TrimSpace(o.HTMLURL)
				insertRes, err := store.DB.ExecContext(ctx, `
					INSERT INTO feeds(user_id, folder_id, title, feed_url, site_url, refresh_interval_min)
					VALUES (?, ?, ?, ?, ?, ?)
				`, userID, folderID, title, xmlURL, siteURL, defaultInterval)
				if err != nil {
					return err
				}
				newID, _ := insertRes.LastInsertId()
				existingByKey[key] = existingFeedInfo{id: newID, unsubscribed: false}
				res.ImportedFeeds++
				res.NewFeedIDs = append(res.NewFeedIDs, newID)
			}

			if len(o.Outlines) > 0 {
				if err := walk(o.Outlines, folderID); err != nil {
					return err
				}
			}
		}
		return nil
	}

	if err := walk(doc.Body.Outlines, nil); err != nil {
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
