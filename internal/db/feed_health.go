package db

import (
	"context"
	"database/sql"
	"math"
	"sort"
	"strings"
	"time"
)

const (
	// DefaultFeedHealthWindowDays is the default activity lookback window for feed health checks.
	DefaultFeedHealthWindowDays = 90
	// DefaultFeedHealthStaleDays is the default inactivity threshold before flagging a feed as stale.
	DefaultFeedHealthStaleDays = 180
	// MinFeedHealthWindowDays bounds the minimum supported lookback window.
	MinFeedHealthWindowDays = 7
	// MaxFeedHealthWindowDays bounds the maximum supported lookback window.
	MaxFeedHealthWindowDays = 365
	// MinFeedHealthStaleDays bounds the minimum supported stale threshold.
	MinFeedHealthStaleDays = 30
	// MaxFeedHealthStaleDays bounds the maximum supported stale threshold.
	MaxFeedHealthStaleDays = 730

	feedHealthEmptyStaleDays        = 14
	feedHealthLowSignalMinEntries   = 10
	feedHealthLowSignalReadRate     = 0.10
	feedHealthLowSignalMinTracked   = 10
	feedHealthLowSignalOpenRate     = 0.05
	sqliteTimestampFormat           = "2006-01-02 15:04:05"
	openTrackingStartedAtSettingKey = "open_tracking_started_at"
)

// FeedHealthQuery controls lookback and filtering options for GetFeedHealthReport.
type FeedHealthQuery struct {
	WindowDays      int
	StaleDays       int
	IncludeArchived bool
}

// FeedHealthItem holds health metrics and status flags for a single subscribed feed.
type FeedHealthItem struct {
	FeedID                 int64      `json:"feed_id"`
	Title                  string     `json:"title"`
	FeedURL                string     `json:"feed_url"`
	SiteURL                string     `json:"site_url"`
	IconURL                string     `json:"icon_url"`
	FolderID               *int64     `json:"folder_id"`
	FolderName             string     `json:"folder_name"`
	IsPinned               bool       `json:"is_pinned"`
	IsArchived             bool       `json:"is_archived"`
	ErrorCount             int        `json:"error_count"`
	LastError              string     `json:"last_error"`
	LastFetchedAt          *time.Time `json:"last_fetched_at,omitempty"`
	CreatedAt              time.Time  `json:"created_at"`
	TotalEntries           int        `json:"total_entries"`
	UnreadEntries          int        `json:"unread_entries"`
	LatestEntryAt          *time.Time `json:"latest_entry_at,omitempty"`
	DaysSinceLatest        *int       `json:"days_since_latest,omitempty"`
	WindowEntries          int        `json:"window_entries"`
	WindowReadEntries      int        `json:"window_read_entries"`
	WindowOpenedEntries    int        `json:"window_opened_entries"`
	WindowProtectedEntries int        `json:"window_protected_entries"`
	ProtectedEntries       int        `json:"protected_entries"`
	TrackedEntries         int        `json:"tracked_entries"`
	TrackedOpenedEntries   int        `json:"tracked_opened_entries"`
	ReadRate               float64    `json:"read_rate"`
	OpenRate               *float64   `json:"open_rate,omitempty"`
	StatusFlags            []string   `json:"status_flags"`
}

// FeedHealthSummary aggregates counts across all evaluated feeds.
type FeedHealthSummary struct {
	TotalFeeds     int `json:"total_feeds"`
	HealthyCount   int `json:"healthy_count"`
	ErrorCount     int `json:"error_count"`
	StaleCount     int `json:"stale_count"`
	LowSignalCount int `json:"low_signal_count"`
}

// FeedHealthReport is the complete diagnostic payload returned for a user's subscriptions.
type FeedHealthReport struct {
	WindowDays            int               `json:"window_days"`
	StaleDays             int               `json:"stale_days"`
	IncludeArchived       bool              `json:"include_archived"`
	OpenTrackingStartedAt *time.Time        `json:"open_tracking_started_at,omitempty"`
	GeneratedAt           time.Time         `json:"generated_at"`
	Summary               FeedHealthSummary `json:"summary"`
	Items                 []FeedHealthItem  `json:"items"`
}

type feedEntryStats struct {
	totalEntries           int
	unreadEntries          int
	latestEntryRaw         string
	windowEntries          int
	windowReadEntries      int
	windowOpenedEntries    int
	windowProtectedEntries int
	protectedEntries       int
	trackedEntries         int
	trackedOpenedEntries   int
}

func parseFlexibleTimestamp(raw string) (time.Time, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}, false
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), true
		}
	}
	if len(s) >= 19 {
		norm := strings.Replace(s[:19], "T", " ", 1)
		if t, err := time.Parse(sqliteTimestampFormat, norm); err == nil {
			return t.UTC(), true
		}
	}
	if t, err := time.Parse(sqliteTimestampFormat, s); err == nil {
		return t.UTC(), true
	}
	return time.Time{}, false
}

func normalizeHealthCutoff(t time.Time) string {
	return t.UTC().Format(sqliteTimestampFormat)
}

func healthItemPriority(item FeedHealthItem) int {
	hasError := false
	hasLowSignal := false
	hasStale := false
	for _, flag := range item.StatusFlags {
		switch flag {
		case "error":
			hasError = true
		case "low_signal":
			hasLowSignal = true
		case "stale":
			hasStale = true
		}
	}
	switch {
	case hasError:
		return 0
	case hasLowSignal:
		return 1
	case hasStale:
		return 2
	default:
		return 3
	}
}

// GetFeedHealthReport computes per-feed health diagnostics strictly scoped to userID.
func (s *Store) GetFeedHealthReport(ctx context.Context, userID int64, q FeedHealthQuery) (*FeedHealthReport, error) {
	windowDays := q.WindowDays
	if windowDays == 0 {
		windowDays = DefaultFeedHealthWindowDays
	}
	staleDays := q.StaleDays
	if staleDays == 0 {
		staleDays = DefaultFeedHealthStaleDays
	}

	now := time.Now().UTC()
	windowCutoff := normalizeHealthCutoff(now.AddDate(0, 0, -windowDays))
	staleDuration := time.Duration(staleDays) * 24 * time.Hour

	var trackingRaw string
	err := s.readDB().QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, openTrackingStartedAtSettingKey).Scan(&trackingRaw)
	if err != nil && err != sql.ErrNoRows {
		return nil, err
	}
	var trackingStartedAt *time.Time
	// Use a far-future cutoff if tracking start time has not been initialized yet so open rate stays disabled.
	trackingCutoff := "9999-12-31 23:59:59"
	if parsed, ok := parseFlexibleTimestamp(trackingRaw); ok {
		trackingStartedAt = &parsed
		trackingCutoff = normalizeHealthCutoff(parsed)
	}

	feedQuery := `
		SELECT f.id, f.title, f.feed_url, f.site_url, f.icon_url,
		       f.folder_id, COALESCE(fo.name, ''),
		       f.is_pinned, f.archived_at, f.error_count, f.last_error,
		       f.last_fetched_at, f.created_at
		FROM feeds f
		LEFT JOIN folders fo ON fo.id = f.folder_id AND fo.user_id = f.user_id
		WHERE f.user_id = ? AND f.unsubscribed_at IS NULL AND ` + ExcludeVirtualFeedAliasSQL + `
	`
	if !q.IncludeArchived {
		feedQuery += ` AND f.archived_at IS NULL`
	}
	feedRows, err := s.readDB().QueryContext(ctx, feedQuery, userID)
	if err != nil {
		return nil, err
	}
	defer feedRows.Close()

	var items []FeedHealthItem
	for feedRows.Next() {
		var item FeedHealthItem
		var folderID sql.NullInt64
		var isPinned int
		var archivedAt sql.NullTime
		var lastFetchedAt sql.NullTime
		var createdAt time.Time
		if err := feedRows.Scan(
			&item.FeedID,
			&item.Title,
			&item.FeedURL,
			&item.SiteURL,
			&item.IconURL,
			&folderID,
			&item.FolderName,
			&isPinned,
			&archivedAt,
			&item.ErrorCount,
			&item.LastError,
			&lastFetchedAt,
			&createdAt,
		); err != nil {
			return nil, err
		}
		if folderID.Valid {
			v := folderID.Int64
			item.FolderID = &v
		}
		item.IsPinned = isPinned == 1
		item.IsArchived = archivedAt.Valid
		if lastFetchedAt.Valid {
			t := lastFetchedAt.Time.UTC()
			item.LastFetchedAt = &t
		}
		item.CreatedAt = createdAt.UTC()
		item.StatusFlags = []string{}
		items = append(items, item)
	}
	if err := feedRows.Err(); err != nil {
		return nil, err
	}

	// Aggregate entry metrics in a separate grouped query to avoid join fan-out.
	// Protected predicate matches FeedWeir's canonical retention rule in schema.go.
	const protectedExpr = `(
		e.is_read_later = 1
		OR e.is_media_pinned = 1
		OR EXISTS (SELECT 1 FROM entry_tags et WHERE et.entry_id = e.id)
		OR EXISTS (SELECT 1 FROM entry_annotations ea WHERE ea.entry_id = e.id AND ea.user_id = e.user_id)
		OR EXISTS (SELECT 1 FROM entry_links el WHERE el.user_id = e.user_id AND (el.source_entry_id = e.id OR el.target_entry_id = e.id))
	)`
	statsQuery := `
		SELECT
			e.feed_id,
			COUNT(*),
			SUM(CASE WHEN e.is_read = 0 AND e.archived_at IS NULL THEN 1 ELSE 0 END),
			COALESCE(MAX(replace(substr(e.published_at, 1, 19), 'T', ' ')), ''),
			SUM(CASE WHEN e.archived_at IS NULL AND replace(substr(e.published_at, 1, 19), 'T', ' ') >= ? THEN 1 ELSE 0 END),
			SUM(CASE WHEN e.archived_at IS NULL AND replace(substr(e.published_at, 1, 19), 'T', ' ') >= ? AND e.is_read = 1 THEN 1 ELSE 0 END),
			SUM(CASE WHEN e.archived_at IS NULL AND replace(substr(e.published_at, 1, 19), 'T', ' ') >= ? AND e.opened_at IS NOT NULL THEN 1 ELSE 0 END),
			SUM(CASE WHEN e.archived_at IS NULL AND replace(substr(e.published_at, 1, 19), 'T', ' ') >= ? AND ` + protectedExpr + ` THEN 1 ELSE 0 END),
			SUM(CASE WHEN ` + protectedExpr + ` THEN 1 ELSE 0 END),
			SUM(CASE WHEN e.archived_at IS NULL AND replace(substr(e.published_at, 1, 19), 'T', ' ') >= ? AND replace(substr(e.created_at, 1, 19), 'T', ' ') >= ? THEN 1 ELSE 0 END),
			SUM(CASE WHEN e.archived_at IS NULL AND replace(substr(e.published_at, 1, 19), 'T', ' ') >= ? AND replace(substr(e.created_at, 1, 19), 'T', ' ') >= ? AND e.opened_at IS NOT NULL THEN 1 ELSE 0 END)
		FROM entries e
		WHERE e.user_id = ? AND e.feed_id IS NOT NULL
		GROUP BY e.feed_id
	`
	statsRows, err := s.readDB().QueryContext(
		ctx,
		statsQuery,
		windowCutoff,
		windowCutoff,
		windowCutoff,
		windowCutoff,
		windowCutoff,
		trackingCutoff,
		windowCutoff,
		trackingCutoff,
		userID,
	)
	if err != nil {
		return nil, err
	}
	defer statsRows.Close()

	statsByFeed := make(map[int64]feedEntryStats, len(items))
	for statsRows.Next() {
		var feedID int64
		var st feedEntryStats
		if err := statsRows.Scan(
			&feedID,
			&st.totalEntries,
			&st.unreadEntries,
			&st.latestEntryRaw,
			&st.windowEntries,
			&st.windowReadEntries,
			&st.windowOpenedEntries,
			&st.windowProtectedEntries,
			&st.protectedEntries,
			&st.trackedEntries,
			&st.trackedOpenedEntries,
		); err != nil {
			return nil, err
		}
		statsByFeed[feedID] = st
	}
	if err := statsRows.Err(); err != nil {
		return nil, err
	}

	summary := FeedHealthSummary{TotalFeeds: len(items)}
	for i := range items {
		item := &items[i]
		if st, ok := statsByFeed[item.FeedID]; ok {
			item.TotalEntries = st.totalEntries
			item.UnreadEntries = st.unreadEntries
			item.WindowEntries = st.windowEntries
			item.WindowReadEntries = st.windowReadEntries
			item.WindowOpenedEntries = st.windowOpenedEntries
			item.WindowProtectedEntries = st.windowProtectedEntries
			item.ProtectedEntries = st.protectedEntries
			item.TrackedEntries = st.trackedEntries
			item.TrackedOpenedEntries = st.trackedOpenedEntries
			if latestAt, ok := parseFlexibleTimestamp(st.latestEntryRaw); ok {
				item.LatestEntryAt = &latestAt
				days := int(math.Floor(now.Sub(latestAt).Hours() / 24))
				if days < 0 {
					days = 0
				}
				item.DaysSinceLatest = &days
			}
		}

		if item.WindowEntries > 0 {
			item.ReadRate = float64(item.WindowReadEntries) / float64(item.WindowEntries)
		}
		if item.TrackedEntries > 0 {
			rate := float64(item.TrackedOpenedEntries) / float64(item.TrackedEntries)
			item.OpenRate = &rate
		}

		isError := item.ErrorCount > 0
		isStale := !item.IsArchived && (
			(item.LatestEntryAt != nil && now.Sub(*item.LatestEntryAt) >= staleDuration) ||
				(item.TotalEntries == 0 && now.Sub(item.CreatedAt) >= feedHealthEmptyStaleDays*24*time.Hour))
		isLowSignal := !item.IsArchived &&
			item.WindowEntries >= feedHealthLowSignalMinEntries &&
			item.WindowProtectedEntries == 0 &&
			(item.ReadRate < feedHealthLowSignalReadRate ||
				(item.TrackedEntries >= feedHealthLowSignalMinTracked && item.OpenRate != nil && *item.OpenRate < feedHealthLowSignalOpenRate))

		if isError {
			item.StatusFlags = append(item.StatusFlags, "error")
			summary.ErrorCount++
		}
		if isStale {
			item.StatusFlags = append(item.StatusFlags, "stale")
			summary.StaleCount++
		}
		if isLowSignal {
			item.StatusFlags = append(item.StatusFlags, "low_signal")
			summary.LowSignalCount++
		}
		if !isError && !isStale && !isLowSignal && !item.IsArchived {
			summary.HealthyCount++
		}
	}

	sort.Slice(items, func(i, j int) bool {
		pi := healthItemPriority(items[i])
		pj := healthItemPriority(items[j])
		if pi != pj {
			return pi < pj
		}
		if items[i].ErrorCount != items[j].ErrorCount {
			return items[i].ErrorCount > items[j].ErrorCount
		}
		if items[i].WindowEntries != items[j].WindowEntries {
			return items[i].WindowEntries > items[j].WindowEntries
		}
		ti := strings.ToLower(items[i].Title)
		tj := strings.ToLower(items[j].Title)
		if ti != tj {
			return ti < tj
		}
		return items[i].FeedID < items[j].FeedID
	})

	if items == nil {
		items = []FeedHealthItem{}
	}

	return &FeedHealthReport{
		WindowDays:            windowDays,
		StaleDays:             staleDays,
		IncludeArchived:       q.IncludeArchived,
		OpenTrackingStartedAt: trackingStartedAt,
		GeneratedAt:           now,
		Summary:               summary,
		Items:                 items,
	}, nil
}
