package api

import (
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/feedweir/feedweir/internal/applog"
	"github.com/feedweir/feedweir/internal/db"
)

type locateResponse struct {
	Status     string    `json:"status"`
	MatchBy    string    `json:"match_by,omitempty"`
	Entry      *db.Entry `json:"entry,omitempty"`
	Feed       *db.Feed  `json:"feed,omitempty"`
	ArticleURL string    `json:"article_url,omitempty"`
	FeedURL    string    `json:"feed_url,omitempty"`
	Title      string    `json:"title,omitempty"`
	Pos        int       `json:"pos,omitempty"`
	Quote      string    `json:"quote,omitempty"`
}

type createShareLinkRequest struct {
	Type    string `json:"type"`
	EntryID int64  `json:"entry_id"`
	FeedID  int64  `json:"feed_id"`
	Pos     int    `json:"pos"`
	Quote   string `json:"quote"`
}

type createShareLinkResponse struct {
	Code     string `json:"code"`
	Type     string `json:"type"`
	HTTPPath string `json:"http_path"`
	DeepLink string `json:"deep_link"`
}

func sanitizeShareText(raw string, maxRunes int) string {
	var b strings.Builder
	b.Grow(len(raw))
	for _, r := range raw {
		if r < 0x20 || r == 0x7f {
			b.WriteByte(' ')
		} else {
			b.WriteRune(r)
		}
	}
	compact := strings.Join(strings.Fields(b.String()), " ")
	if maxRunes <= 0 || utf8.RuneCountInString(compact) <= maxRunes {
		return compact
	}
	runes := []rune(compact)
	return string(runes[:maxRunes])
}

func (s *Server) handleCreateShareLink(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	var req createShareLinkRequest
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "无效的请求体")
		return
	}
	locType := strings.ToLower(strings.TrimSpace(req.Type))
	if locType == "" {
		locType = "entry"
	}
	if locType != "entry" && locType != "feed" {
		writeErr(w, http.StatusBadRequest, "type 仅支持 entry 或 feed")
		return
	}

	ctx := r.Context()
	loadActiveFeed := func(fid int64) (*db.Feed, error) {
		if fid <= 0 {
			return nil, nil
		}
		f, err := s.getFeedByID(ctx, user.ID, fid)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		if f == nil || f.UnsubscribedAt != nil || db.IsVirtualFeedURL(f.FeedURL) {
			return nil, nil
		}
		return f, nil
	}

	var in db.ShareLinkInput
	in.CreatorUserID = user.ID
	in.LocType = locType

	if locType == "feed" {
		if req.FeedID <= 0 {
			writeErr(w, http.StatusBadRequest, "缺少有效的 feed_id")
			return
		}
		f, err := loadActiveFeed(req.FeedID)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		if f == nil {
			writeErr(w, http.StatusNotFound, "订阅源不存在")
			return
		}
		in.SourceFeedID = f.ID
		if cleaned, cErr := db.NormalizeClipURL(f.FeedURL); cErr == nil {
			in.FeedURL = cleaned
		}
		in.Title = sanitizeShareText(f.Title, 160)
	} else {
		if req.EntryID <= 0 {
			writeErr(w, http.StatusBadRequest, "缺少有效的 entry_id")
			return
		}
		e, err := s.store.GetEntryForUser(ctx, user.ID, req.EntryID)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		if e == nil {
			writeErr(w, http.StatusNotFound, "文章不存在")
			return
		}
		in.SourceEntryID = e.ID
		in.SourceFeedID = e.FeedID
		if cleaned, cErr := db.NormalizeClipURL(e.URL); cErr == nil {
			in.ArticleURL = cleaned
		}
		if f, fErr := loadActiveFeed(e.FeedID); fErr == nil && f != nil {
			if cleaned, cErr := db.NormalizeClipURL(f.FeedURL); cErr == nil {
				in.FeedURL = cleaned
			}
		}
		in.Title = sanitizeShareText(e.Title, 160)
		pos := req.Pos
		if pos < 0 {
			pos = 0
		} else if pos > 100 {
			pos = 100
		}
		in.Pos = pos
		in.Quote = sanitizeShareText(req.Quote, 200)
	}

	link, err := s.store.CreateOrGetShareLinkForUser(ctx, in)
	if err != nil {
		applog.L("api").Warn("create share link failed",
			"req_id", applog.RequestID(ctx),
			"user_id", user.ID,
			"type", locType,
			"error", applog.RedactError(err),
		)
		writeErr(w, http.StatusInternalServerError, "生成分享短链失败")
		return
	}
	applog.L("api").Info("share link created",
		"req_id", applog.RequestID(ctx),
		"user_id", user.ID,
		"type", link.LocType,
		"code", link.Code,
		"article_host", applog.RedactURL(link.ArticleURL),
		"feed_host", applog.RedactURL(link.FeedURL),
	)
	writeJSON(w, http.StatusOK, createShareLinkResponse{
		Code:     link.Code,
		Type:     link.LocType,
		HTTPPath: "/s/" + link.Code,
		DeepLink: "feedweir://s/" + link.Code,
	})
}

func parsePositiveInt64(raw string) int64 {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return 0
	}
	v, err := strconv.ParseInt(trimmed, 10, 64)
	if err != nil || v <= 0 {
		return 0
	}
	return v
}

func (s *Server) handleLocate(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	q := r.URL.Query()

	var shareTitle, shareQuote string
	var sharePos int
	var locType string
	var entryID, feedID int64
	var normArticleURL, normFeedURL string

	finish := func(resp locateResponse) {
		if resp.Title == "" && shareTitle != "" {
			resp.Title = shareTitle
		}
		if resp.Pos == 0 && sharePos > 0 {
			resp.Pos = sharePos
		}
		if resp.Quote == "" && shareQuote != "" {
			resp.Quote = shareQuote
		}
		applog.L("api").Info("locate resolved",
			"req_id", applog.RequestID(ctx),
			"user_id", user.ID,
			"type", locType,
			"status", resp.Status,
			"match_by", resp.MatchBy,
			"article_host", applog.RedactURL(resp.ArticleURL),
			"feed_host", applog.RedactURL(resp.FeedURL),
		)
		writeJSON(w, http.StatusOK, resp)
	}

	rawCode := strings.TrimSpace(q.Get("code"))
	if rawCode != "" {
		link, err := s.store.GetShareLinkByCode(ctx, rawCode)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		if link == nil {
			locType = "entry"
			finish(locateResponse{Status: "not_found"})
			return
		}
		locType = link.LocType
		if locType != "feed" {
			locType = "entry"
		}
		// Only pass creator's DB IDs when the requester IS the creator; other users match strictly via canonical URL.
		if link.CreatorUserID == user.ID {
			entryID = link.SourceEntryID
			feedID = link.SourceFeedID
		}
		if link.ArticleURL != "" {
			if cleaned, cErr := db.NormalizeClipURL(link.ArticleURL); cErr == nil {
				normArticleURL = cleaned
			}
		}
		if link.FeedURL != "" {
			if cleaned, cErr := db.NormalizeClipURL(link.FeedURL); cErr == nil {
				normFeedURL = cleaned
			}
		}
		shareTitle = link.Title
		sharePos = link.Pos
		shareQuote = link.Quote
	} else {
		locType = strings.ToLower(strings.TrimSpace(q.Get("type")))
		if locType == "" {
			locType = "entry"
		}
		if locType != "entry" && locType != "feed" {
			writeErr(w, http.StatusBadRequest, "type 仅支持 entry 或 feed")
			return
		}

		var sawPublicRef bool
		rawEntryParam := strings.TrimSpace(q.Get("entry_id"))
		if rawEntryParam == "" {
			rawEntryParam = strings.TrimSpace(q.Get("entry"))
		}
		if db.IsPublicIDFormat(db.PublicIDKindEntry, rawEntryParam) {
			sawPublicRef = true
			if decoded, decOK := s.store.DecodeEntryPublicID(ctx, user.ID, rawEntryParam); decOK {
				entryID = decoded
			}
		} else {
			entryID = parsePositiveInt64(rawEntryParam)
		}

		rawFeedParam := strings.TrimSpace(q.Get("feed_id"))
		if rawFeedParam == "" {
			rawFeedParam = strings.TrimSpace(q.Get("feed"))
		}
		if db.IsPublicIDFormat(db.PublicIDKindFeed, rawFeedParam) {
			sawPublicRef = true
			if decoded, decOK := s.store.DecodeFeedPublicID(ctx, user.ID, rawFeedParam); decOK {
				feedID = decoded
			}
		} else {
			feedID = parsePositiveInt64(rawFeedParam)
		}

		rawArticleURL := strings.TrimSpace(q.Get("u"))
		if rawArticleURL == "" {
			rawArticleURL = strings.TrimSpace(q.Get("url"))
		}
		rawFeedURL := strings.TrimSpace(q.Get("f"))
		if rawFeedURL == "" {
			rawFeedURL = strings.TrimSpace(q.Get("feed_url"))
		}

		if rawArticleURL != "" {
			if cleaned, err := db.NormalizeClipURL(rawArticleURL); err == nil {
				normArticleURL = cleaned
			}
		}
		if rawFeedURL != "" {
			if cleaned, err := db.NormalizeClipURL(rawFeedURL); err == nil {
				normFeedURL = cleaned
			}
		}
		if sawPublicRef && entryID == 0 && feedID == 0 && normArticleURL == "" && normFeedURL == "" {
			finish(locateResponse{Status: "not_found"})
			return
		}
	}

	if entryID == 0 && feedID == 0 && normArticleURL == "" && normFeedURL == "" {
		// Valid short code belonging to another user with no canonical URL must return not_found to avoid existence leaks.
		if rawCode != "" {
			finish(locateResponse{Status: "not_found"})
			return
		}
		writeErr(w, http.StatusBadRequest, "请提供有效的定位参数（code / entry_id / feed_id / u / f）")
		return
	}

	loadActiveFeed := func(fid int64) (*db.Feed, error) {
		if fid <= 0 {
			return nil, nil
		}
		f, err := s.getFeedByID(ctx, user.ID, fid)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		if f == nil || f.UnsubscribedAt != nil || db.IsVirtualFeedURL(f.FeedURL) {
			return nil, nil
		}
		return f, nil
	}

	if locType == "feed" {
		if feedID > 0 {
			f, err := loadActiveFeed(feedID)
			if err != nil {
				writeErr(w, http.StatusInternalServerError, err.Error())
				return
			}
			if f != nil {
				finish(locateResponse{
					Status:  "matched_feed",
					MatchBy: "feed_id",
					Feed:    f,
					FeedURL: f.FeedURL,
				})
				return
			}
		}
		if normFeedURL != "" {
			matchedFID, err := s.store.FindFeedByURLForUser(ctx, user.ID, normFeedURL)
			if err != nil {
				writeErr(w, http.StatusInternalServerError, err.Error())
				return
			}
			if matchedFID > 0 {
				f, err := loadActiveFeed(matchedFID)
				if err != nil {
					writeErr(w, http.StatusInternalServerError, err.Error())
					return
				}
				if f != nil {
					finish(locateResponse{
						Status:  "matched_feed",
						MatchBy: "canonical_feed_url",
						Feed:    f,
						FeedURL: f.FeedURL,
					})
					return
				}
			}
		}
		finish(locateResponse{
			Status:  "not_found",
			FeedURL: normFeedURL,
		})
		return
	}

	// locType == "entry": strictly scoped by user.ID so foreign entry IDs never leak across users.
	if entryID > 0 {
		e, err := s.store.GetEntryForUser(ctx, user.ID, entryID)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		if e != nil {
			f, fErr := loadActiveFeed(e.FeedID)
			if fErr != nil {
				applog.L("api").Warn("locate load entry feed failed", "user_id", user.ID, "entry_id", e.ID, "error", applog.RedactError(fErr))
			}
			finish(locateResponse{
				Status:     "matched_entry",
				MatchBy:    "entry_id",
				Entry:      e,
				Feed:       f,
				ArticleURL: e.URL,
				FeedURL:    normFeedURL,
			})
			return
		}
	}

	if normArticleURL != "" {
		e, err := s.store.FindEntryByURLForUser(ctx, user.ID, normArticleURL)
		if err != nil && !errors.Is(err, db.ErrInvalidClipURL) {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		if e != nil {
			f, fErr := loadActiveFeed(e.FeedID)
			if fErr != nil {
				applog.L("api").Warn("locate load matched entry feed failed", "user_id", user.ID, "entry_id", e.ID, "error", applog.RedactError(fErr))
			}
			finish(locateResponse{
				Status:     "matched_entry",
				MatchBy:    "canonical_url",
				Entry:      e,
				Feed:       f,
				ArticleURL: e.URL,
				FeedURL:    normFeedURL,
			})
			return
		}
	}

	if feedID > 0 {
		f, err := loadActiveFeed(feedID)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		if f != nil {
			finish(locateResponse{
				Status:     "matched_feed_only",
				MatchBy:    "feed_id",
				Feed:       f,
				ArticleURL: normArticleURL,
				FeedURL:    f.FeedURL,
			})
			return
		}
	}

	if normFeedURL != "" {
		matchedFID, err := s.store.FindFeedByURLForUser(ctx, user.ID, normFeedURL)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		if matchedFID > 0 {
			f, err := loadActiveFeed(matchedFID)
			if err != nil {
				writeErr(w, http.StatusInternalServerError, err.Error())
				return
			}
			if f != nil {
				finish(locateResponse{
					Status:     "matched_feed_only",
					MatchBy:    "canonical_feed_url",
					Feed:       f,
					ArticleURL: normArticleURL,
					FeedURL:    f.FeedURL,
				})
				return
			}
		}
	}

	finish(locateResponse{
		Status:     "not_found",
		ArticleURL: normArticleURL,
		FeedURL:    normFeedURL,
	})
}
