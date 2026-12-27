package service

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"strconv"
	"strings"

	"github.com/feedweir/feedweir/internal/applog"
	"github.com/feedweir/feedweir/internal/db"
	"github.com/feedweir/feedweir/internal/httputil"
	"github.com/feedweir/feedweir/internal/readability"
)

// FeedCreateResult carries the created or reactivated feed along with whether it was restored.
type FeedCreateResult struct {
	Feed        *db.Feed
	Reactivated bool
}

// FeedService provides user-scoped subscription feed operations.
type FeedService struct {
	store *db.Store
}

// NewFeedService creates a FeedService backed by store.
func NewFeedService(store *db.Store) *FeedService {
	return &FeedService{store: store}
}

// ListWithCounts returns active/archived feeds and global unread/saved counters for userID.
func (s *FeedService) ListWithCounts(ctx context.Context, userID int64) ([]db.Feed, db.FeedListCounts, error) {
	return s.store.ListFeedsWithCountsForUser(ctx, userID)
}

// Get returns a single feed owned by userID.
func (s *FeedService) Get(ctx context.Context, userID, feedID int64) (*db.Feed, error) {
	f, err := s.store.GetFeedByIDForUser(ctx, userID, feedID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, notFound("feed not found")
		}
		return nil, err
	}
	return f, nil
}

// ListUnsubscribed returns unsubscribed feeds owned by userID.
func (s *FeedService) ListUnsubscribed(ctx context.Context, userID int64) ([]db.Feed, error) {
	return s.store.ListUnsubscribedFeedsForUser(ctx, userID)
}

// ActiveFeedIDs returns active non-virtual feed IDs owned by userID.
func (s *FeedService) ActiveFeedIDs(ctx context.Context, userID int64) ([]int64, error) {
	return s.store.ListActiveFeedIDsForUser(ctx, userID)
}

// GetUseProxy reports whether feedID enables proxy routing.
func (s *FeedService) GetUseProxy(ctx context.Context, userID, feedID int64) bool {
	return s.store.GetFeedUseProxy(ctx, userID, feedID)
}

// GetFetchParams loads per-feed HTTP and scraper settings scoped to userID.
func (s *FeedService) GetFetchParams(ctx context.Context, userID, feedID int64) db.FeedFetchParams {
	return s.store.GetFeedFetchParams(ctx, userID, feedID)
}

// CreateOrReactivate validates and inserts a new feed or restores a previously unsubscribed match in place.
// The caller is responsible for triggering the initial feed fetch.
func (s *FeedService) CreateOrReactivate(ctx context.Context, userID int64, p db.FeedCreateParams) (*FeedCreateResult, error) {
	feedURL := strings.TrimSpace(p.FeedURL)
	parsedFeedURL, pErr := url.Parse(feedURL)
	feedScheme := ""
	if parsedFeedURL != nil {
		feedScheme = strings.ToLower(parsedFeedURL.Scheme)
	}
	if pErr != nil || (feedScheme != "http" && feedScheme != "https") || parsedFeedURL.Host == "" {
		return nil, invalidInput("请输入有效的 http/https 订阅地址")
	}

	p.FeedURL = feedURL
	p.SiteURL = httputil.SafeExternalURL(p.SiteURL)
	p.Title = strings.TrimSpace(p.Title)
	p.ScraperSelector = strings.TrimSpace(p.ScraperSelector)
	p.UserAgent = strings.TrimSpace(p.UserAgent)
	p.RequestCookie = strings.TrimSpace(p.RequestCookie)

	if p.FolderID != nil {
		owned, err := s.store.FolderOwnedByUser(ctx, userID, *p.FolderID)
		if err != nil || !owned {
			return nil, invalidInput("目标文件夹不存在")
		}
	}

	if p.RefreshIntervalMin <= 0 {
		p.RefreshIntervalMin, _ = strconv.Atoi(s.store.GetSetting(ctx, "default_refresh_min"))
	}
	if p.RefreshIntervalMin <= 0 {
		p.RefreshIntervalMin = 30
	}

	canonKey := db.CanonicalFeedURLKey(feedURL)
	match, err := s.store.FindFeedMatchByCanonicalURL(ctx, userID, canonKey)
	if err != nil {
		return nil, err
	}
	if match != nil {
		if !match.UnsubscribedAt.Valid {
			if match.ArchivedAt.Valid {
				return nil, conflict("该订阅源已在「归档订阅」中，可直接移出归档", nil)
			}
			return nil, conflict("该订阅源已存在", nil)
		}
		if err := s.store.ReactivateFeed(ctx, userID, match.ID, p); err != nil {
			return nil, err
		}
		if cErr := s.store.ClearUnsubscribedFeedHistory(ctx, userID, feedURL); cErr != nil {
			applog.L("feed").Warn("clear unsubscribed history failed on restore", "user_id", userID, "error", applog.RedactError(cErr))
		}
		return &FeedCreateResult{
			Feed:        &db.Feed{ID: match.ID, UserID: userID, FeedURL: feedURL},
			Reactivated: true,
		}, nil
	}

	if p.Title == "" {
		p.Title = feedURL
	}
	id, err := s.store.CreateFeed(ctx, userID, p)
	if err != nil {
		return nil, conflict("该订阅源已存在或参数无效", err)
	}
	if cErr := s.store.ClearUnsubscribedFeedHistory(ctx, userID, feedURL); cErr != nil {
		applog.L("feed").Warn("clear unsubscribed history failed on create", "user_id", userID, "error", applog.RedactError(cErr))
	}
	return &FeedCreateResult{
		Feed:        &db.Feed{ID: id, UserID: userID, FeedURL: feedURL},
		Reactivated: false,
	}, nil
}

// Update validates and applies patch updates to a user-owned feed, returning the updated feed.
func (s *FeedService) Update(ctx context.Context, userID, feedID int64, p db.FeedPatch) (*db.Feed, error) {
	if p.DefaultView != nil {
		dv := strings.TrimSpace(*p.DefaultView)
		if !db.IsValidFeedDefaultView(dv) {
			return nil, invalidInput("无效的缺省视图设置")
		}
		p.DefaultView = &dv
	}
	if p.MarginNotesMode != nil {
		mnm := strings.TrimSpace(*p.MarginNotesMode)
		if !db.IsValidFeedMarginNotesMode(mnm) {
			return nil, invalidInput("无效的边注开关设置")
		}
		p.MarginNotesMode = &mnm
	}
	if p.ScraperSelector != nil {
		sel := strings.TrimSpace(*p.ScraperSelector)
		if err := readability.ValidateSelector(sel); err != nil {
			return nil, invalidInput(err.Error())
		}
		p.ScraperSelector = &sel
	}
	if p.UserAgent != nil {
		ua := strings.TrimSpace(*p.UserAgent)
		if err := readability.ValidateHeaderValue(ua, 512); err != nil {
			return nil, invalidInput(err.Error())
		}
		p.UserAgent = &ua
	}
	if !p.ClearCookie && p.RequestCookie != nil {
		cookie := strings.TrimSpace(*p.RequestCookie)
		if err := readability.ValidateHeaderValue(cookie, 4096); err != nil {
			return nil, invalidInput(err.Error())
		}
		p.RequestCookie = &cookie
	}
	if err := s.store.UpdateFeed(ctx, userID, feedID, p); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, notFound("feed not found")
		}
		if errors.Is(err, db.ErrFolderNotFound) {
			return nil, invalidInput("目标文件夹不存在")
		}
		return nil, err
	}
	return s.store.GetFeedByIDForUser(ctx, userID, feedID)
}

// Delete removes or unsubscribes a user-owned feed according to cleanup mode ("none", "unprotected", "all").
func (s *FeedService) Delete(ctx context.Context, userID, feedID int64, cleanup string) error {
	mode := strings.TrimSpace(cleanup)
	if mode == "" {
		mode = "unprotected"
	}
	var err error
	switch mode {
	case "none":
		err = s.store.UnsubscribeFeedKeepData(ctx, userID, feedID)
	case "unprotected":
		err = s.store.DeleteFeedPreservingProtected(ctx, userID, feedID)
	case "all":
		err = s.store.DeleteFeedAndAllEntries(ctx, userID, feedID)
	default:
		return invalidInput("无效的 cleanup 参数（支持 none / unprotected / all）")
	}
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return notFound("feed not found")
		}
		return err
	}
	return nil
}

// Restore restores a previously unsubscribed feed owned by userID.
func (s *FeedService) Restore(ctx context.Context, userID, feedID int64) (*db.Feed, error) {
	if err := s.store.RestoreUnsubscribedFeed(ctx, userID, feedID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, notFound("feed not found")
		}
		return nil, err
	}
	return s.store.GetFeedByIDForUser(ctx, userID, feedID)
}

// BatchResubscribe validates items and inserts/restores feeds for userID atomically.
func (s *FeedService) BatchResubscribe(ctx context.Context, userID int64, rawItems []db.ResubscribeItem) (*db.ResubscribeResult, error) {
	if len(rawItems) > 500 {
		return nil, invalidInput("一次最多重新订阅 500 个源")
	}
	if len(rawItems) == 0 {
		return &db.ResubscribeResult{FeedIDs: []int64{}}, nil
	}
	validated := make([]db.ResubscribeItem, 0, len(rawItems))
	for _, item := range rawItems {
		feedURL := strings.TrimSpace(item.FeedURL)
		if feedURL == "" {
			continue
		}
		parsedURL, pErr := url.Parse(feedURL)
		scheme := ""
		if parsedURL != nil {
			scheme = strings.ToLower(parsedURL.Scheme)
		}
		if pErr != nil || (scheme != "http" && scheme != "https") || parsedURL.Host == "" {
			return nil, invalidInput("无效的订阅源地址: " + feedURL)
		}
		validated = append(validated, db.ResubscribeItem{
			FeedURL:    feedURL,
			CanonKey:   db.CanonicalFeedURLKey(feedURL),
			Title:      strings.TrimSpace(item.Title),
			SiteURL:    httputil.SafeExternalURL(item.SiteURL),
			FolderName: strings.TrimSpace(item.FolderName),
		})
	}
	defaultInterval, _ := strconv.Atoi(s.store.GetSetting(ctx, "default_refresh_min"))
	if defaultInterval <= 0 {
		defaultInterval = 30
	}
	return s.store.BatchResubscribeFeeds(ctx, userID, validated, len(rawItems)-len(validated), defaultInterval)
}
