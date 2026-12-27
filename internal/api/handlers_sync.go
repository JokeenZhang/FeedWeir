package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/feedweir/feedweir/internal/applog"
	"github.com/feedweir/feedweir/internal/auth"
	"github.com/feedweir/feedweir/internal/db"
)

const serverAPIVersion = "1.0"

func (s *Server) handleSyncBootstrap(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	ctx := r.Context()

	// Capture sync_seq before snapshot queries so clients never receive a cursor ahead of the returned state.
	syncSeq, err := s.store.GetLatestSyncSeq(ctx)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	folders, err := s.folders.List(ctx, user.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	feeds, counts, err := s.feeds.ListWithCounts(ctx, user.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	tags, err := s.tags.List(ctx, user.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	settings, err := s.store.GetEffectiveSettings(ctx, user.ID, user.Role == auth.RoleAdmin)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	annotationsCount, err := s.store.CountUserAnnotations(ctx, user.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"server_version":    serverAPIVersion,
		"user":              user,
		"sync_seq":          syncSeq,
		"total_unread":      counts.TotalUnread,
		"read_later_count":  counts.ReadLaterCount,
		"pinned_unread":     counts.PinnedUnread,
		"annotations_count": annotationsCount,
		"folders":           folders,
		"feeds":             feeds,
		"tags":              tags,
		"settings":          settings,
		"capabilities": map[string]bool{
			"mark_read_published_before": true,
			"mark_unread":                true,
			"markdown_export":            true,
			"cross_feed_dedup":           true,
		},
	})
}

func (s *Server) handleSyncChanges(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	q := r.URL.Query()

	var sinceSeq int64
	if raw := strings.TrimSpace(q.Get("since_seq")); raw != "" {
		parsed, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || parsed < 0 {
			writeErr(w, http.StatusBadRequest, "invalid since_seq")
			return
		}
		sinceSeq = parsed
	}
	limit, _ := strconv.Atoi(q.Get("limit"))
	includeContent := q.Get("include_content") != "false" && q.Get("include_content") != "0"

	changes, err := s.store.ListEntriesSince(ctx, user.ID, sinceSeq, limit, includeContent)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if changes.ResetRequired {
		applog.L("sync").Info("sync reset required for client cursor",
			"req_id", applog.RequestID(ctx),
			"user_id", user.ID,
			"since_seq", sinceSeq,
			"latest_seq", changes.LatestSeq,
		)
	}
	folders, err := s.folders.List(ctx, user.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	feeds, counts, err := s.feeds.ListWithCounts(ctx, user.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	tags, err := s.tags.List(ctx, user.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	totalUnread, readLaterCount, pinnedUnread := counts.TotalUnread, counts.ReadLaterCount, counts.PinnedUnread
	annotationsCount, err := s.store.CountUserAnnotations(ctx, user.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}

	resp := map[string]any{
		"entries":                changes.Entries,
		"deleted_entry_ids":      changes.DeletedEntryIDs,
		"annotations":            changes.Annotations,
		"deleted_annotation_ids": changes.DeletedAnnotationIDs,
		"has_more":               changes.HasMore,
		"next_seq":               changes.NextSeq,
		"latest_seq":             changes.LatestSeq,
		"reset_required":         changes.ResetRequired,
		"total_unread":           totalUnread,
		"read_later_count":       readLaterCount,
		"pinned_unread":          pinnedUnread,
		"annotations_count":      annotationsCount,
		"folders":                folders,
		"feeds":                  feeds,
		"tags":                   tags,
		"refresh_running":        s.isUserRefreshRunning(user.ID),
	}
	if !changes.ResetRequired {
		rawSettingsSeq, sErr := s.store.GetUserSecret(ctx, user.ID, db.SecretSettingsSyncSeq)
		if sErr != nil {
			writeErr(w, http.StatusInternalServerError, sErr.Error())
			return
		}
		var settingsSeq int64
		if rawSettingsSeq != "" {
			settingsSeq, _ = strconv.ParseInt(rawSettingsSeq, 10, 64)
		}
		if sinceSeq == 0 || (settingsSeq > sinceSeq && settingsSeq <= changes.NextSeq) {
			effSettings, eErr := s.store.GetEffectiveSettings(ctx, user.ID, user.Role == auth.RoleAdmin)
			if eErr != nil {
				writeErr(w, http.StatusInternalServerError, eErr.Error())
				return
			}
			resp["settings"] = effSettings
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

type syncMutationInput struct {
	ClientMutationID string `json:"client_mutation_id"`
	Op               string `json:"op"`
	EntryID          int64  `json:"entry_id"`
	Scope            string `json:"scope"`
	TargetID         int64  `json:"target_id"`
	Value            *bool  `json:"value"`
	TagID            int64  `json:"tag_id"`
	ClientTS         string `json:"client_ts"`
}

type syncMutationResult struct {
	ClientMutationID string `json:"client_mutation_id"`
	OK               bool   `json:"ok"`
	Error            string `json:"error,omitempty"`
	SyncSeq          int64  `json:"sync_seq,omitempty"`
	ConflictSkipped  bool   `json:"conflict_skipped,omitempty"`
}

func parseClampedRFC3339(raw string, now time.Time) (time.Time, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return time.Time{}, errors.New("empty timestamp")
	}
	parsed, err := time.Parse(time.RFC3339Nano, trimmed)
	if err != nil {
		parsed, err = time.Parse(time.RFC3339, trimmed)
		if err != nil {
			return time.Time{}, err
		}
	}
	clamped := parsed.UTC()
	maxFuture := now.UTC().Add(5 * time.Minute)
	if clamped.After(maxFuture) {
		clamped = maxFuture
	}
	return clamped, nil
}

func parseEffectiveClientTS(raw string, now time.Time) time.Time {
	clamped, err := parseClampedRFC3339(raw, now)
	if err != nil {
		return now
	}
	return clamped
}

func (s *Server) handleSyncMutations(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	var body struct {
		Mutations []db.SyncMutationInput `json:"mutations"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if len(body.Mutations) > 500 {
		writeErr(w, http.StatusBadRequest, "mutations batch exceeds maximum of 500")
		return
	}
	if len(body.Mutations) == 0 {
		latest, err := s.store.GetLatestSyncSeq(r.Context())
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"results":  []db.SyncMutationResult{},
			"sync_seq": latest,
		})
		return
	}

	ctx := r.Context()
	now := time.Now().UTC()
	results, latestSeq, archiveCandidates, err := s.store.ApplySyncMutations(ctx, user.ID, body.Mutations, now, parseEffectiveClientTS)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}

	if len(archiveCandidates) > 0 && s.store.GetSetting(ctx, "archive_media_on_save") == "true" {
		seen := make(map[int64]struct{}, len(archiveCandidates))
		for _, eid := range archiveCandidates {
			if _, ok := seen[eid]; ok {
				continue
			}
			seen[eid] = struct{}{}
			s.triggerArchiveMediaAsync(eid, false)
		}
	}

	rejected := 0
	var firstReject string
	for _, item := range results {
		if !item.OK {
			rejected++
			if firstReject == "" {
				firstReject = item.Error
			}
		}
	}
	if rejected > 0 {
		applog.L("sync").Warn("sync mutations had rejections",
			"req_id", applog.RequestID(ctx),
			"user_id", user.ID,
			"total", len(results),
			"rejected", rejected,
			"first_error", firstReject,
		)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"results":  results,
		"sync_seq": latestSeq,
	})
}
