package opml

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/xml"
	"fmt"
	"io"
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

// ImportResult summarizes OPML import counts.
type ImportResult struct {
	ImportedFeeds  int     `json:"imported_feeds"`
	SkippedFeeds   int     `json:"skipped_feeds"`
	CreatedFolders int     `json:"created_folders"`
	NewFeedIDs     []int64 `json:"new_feed_ids"`
}

// Import parses an OPML stream and creates folders and feeds for userID while deduplicating by feed_url.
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
				var existingID int64
				err := store.DB.QueryRowContext(ctx, `SELECT id FROM feeds WHERE user_id = ? AND feed_url = ?`, userID, xmlURL).Scan(&existingID)
				if err == nil {
					res.SkippedFeeds++
					continue
				}
				if err != sql.ErrNoRows {
					return err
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
		WHERE user_id = ?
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
