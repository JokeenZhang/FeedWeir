package api

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/feedweir/feedweir/internal/applog"
	"github.com/feedweir/feedweir/internal/db"
)

func (s *Server) handleGetFeedHealth(w http.ResponseWriter, r *http.Request) {
	user, ok := mustUser(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	query := db.FeedHealthQuery{
		WindowDays: db.DefaultFeedHealthWindowDays,
		StaleDays:  db.DefaultFeedHealthStaleDays,
	}

	if raw := strings.TrimSpace(q.Get("window_days")); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v < db.MinFeedHealthWindowDays || v > db.MaxFeedHealthWindowDays {
			writeErr(w, http.StatusBadRequest, fmt.Sprintf("window_days 须为 %d ~ %d 之间的整数", db.MinFeedHealthWindowDays, db.MaxFeedHealthWindowDays))
			return
		}
		query.WindowDays = v
	}

	if raw := strings.TrimSpace(q.Get("stale_days")); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v < db.MinFeedHealthStaleDays || v > db.MaxFeedHealthStaleDays {
			writeErr(w, http.StatusBadRequest, fmt.Sprintf("stale_days 须为 %d ~ %d 之间的整数", db.MinFeedHealthStaleDays, db.MaxFeedHealthStaleDays))
			return
		}
		query.StaleDays = v
	}

	if raw := strings.TrimSpace(strings.ToLower(q.Get("include_archived"))); raw != "" {
		switch raw {
		case "true", "1":
			query.IncludeArchived = true
		case "false", "0":
			query.IncludeArchived = false
		default:
			writeErr(w, http.StatusBadRequest, "include_archived 参数非法")
			return
		}
	}

	report, err := s.store.GetFeedHealthReport(r.Context(), user.ID, query)
	if err != nil {
		applog.L("api").Error("get feed health report failed", "user_id", user.ID, "error", applog.RedactError(err))
		writeErr(w, http.StatusInternalServerError, "加载订阅源健康度报告失败")
		return
	}
	writeJSON(w, http.StatusOK, report)
}
