package httpapi

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"sort"
	"strings"
	"time"

	"agora/server/internal/domain"
)

// The history a quota forecast learns from, and the part of it served for the drawing.
const (
	quotaForecastHistory = 21 * 24 * time.Hour
	quotaForecastDrawn   = 7 * 24 * time.Hour
)

type quotaSeriesKey struct {
	accountID     int64
	scope, window string
}

// handleUIQuotasForecast serves GET /api/v3/ui/quotas/forecast: for each quota window of
// the caller, its recent readings and where it is heading before its reset. `forecast` is
// null when the history is too short to say.
func (rt *Router) handleUIQuotasForecast(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	now := rt.deps.Clock.Now().UTC()
	out := make([]map[string]any, 0)
	if rt.deps.DB != nil {
		series, err := rt.loadQuotaSeries(r.Context(), actor.UserID, now.Add(-quotaForecastHistory))
		if err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
		keys := make([]quotaSeriesKey, 0, len(series))
		for k := range series {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool {
			a, b := keys[i], keys[j]
			if a.accountID != b.accountID {
				return a.accountID < b.accountID
			}
			if a.scope != b.scope {
				return a.scope < b.scope
			}
			return a.window < b.window
		})
		for _, k := range keys {
			out = append(out, map[string]any{
				"tool_account_id": k.accountID,
				"scope":           k.scope,
				"window":          k.window,
				"readings":        quotaReadingsJSON(series[k], now.Add(-quotaForecastDrawn)),
				"forecast":        quotaForecastJSON(domain.ForecastQuota(series[k], now)),
			})
		}
	}
	WriteJSON(w, http.StatusOK, map[string]any{"now": now.Format(time.RFC3339Nano), "quotas": out})
}

// loadQuotaSeries reads the history of every quota window, only where it moves: the middle
// readings of a flat stretch say nothing more than its two ends.
func (rt *Router) loadQuotaSeries(ctx context.Context, userID int64, since time.Time) (map[quotaSeriesKey][]domain.QuotaReading, error) {
	rows, err := rt.deps.DB.Query(ctx, `
		SELECT tool_account_id, scope, window_name, utilization, resets_at, measured_at
		FROM (
			SELECT id, tool_account_id, scope, window_name, utilization, resets_at, measured_at,
			       LAG(utilization) OVER w AS previous, LEAD(utilization) OVER w AS next
			FROM quota_history
			WHERE owner_user_id = $1 AND measured_at >= $2 AND utilization IS NOT NULL
			WINDOW w AS (PARTITION BY tool_account_id, scope, window_name ORDER BY measured_at, id)
		) h
		WHERE previous IS DISTINCT FROM utilization OR next IS DISTINCT FROM utilization
		ORDER BY measured_at, id
	`, userID, since)
	if err != nil {
		return nil, fmt.Errorf("query quota series: %w", err)
	}
	defer rows.Close()
	out := make(map[quotaSeriesKey][]domain.QuotaReading)
	for rows.Next() {
		var (
			k        quotaSeriesKey
			util     float64
			resetsAt *time.Time
			at       time.Time
		)
		if err := rows.Scan(&k.accountID, &k.scope, &k.window, &util, &resetsAt, &at); err != nil {
			return nil, fmt.Errorf("scan quota series: %w", err)
		}
		k.scope = strings.ToLower(strings.TrimSpace(k.scope))
		k.window = normalizeQuotaWindow(k.window)
		out[k] = append(out[k], domain.QuotaReading{At: at.UTC(), Utilization: util, ResetsAt: resetsAt})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate quota series: %w", err)
	}
	return out, nil
}

func quotaReadingsJSON(readings []domain.QuotaReading, since time.Time) [][2]any {
	out := make([][2]any, 0, len(readings))
	for _, m := range readings {
		if !m.At.Before(since) {
			out = append(out, [2]any{m.At.Unix(), m.Utilization})
		}
	}
	return out
}

func quotaForecastJSON(f *domain.QuotaForecast) any {
	if f == nil {
		return nil
	}
	round := func(v float64) float64 { return math.Round(v*10) / 10 }
	points := make([][4]any, 0, len(f.Points))
	for _, p := range f.Points {
		points = append(points, [4]any{p.At.Unix(), round(p.Low), round(p.Mid), round(p.High)})
	}
	return map[string]any{
		"verdict":       f.Verdict,
		"full_at":       formatTimePtr(f.FullAt),
		"full_earliest": formatTimePtr(f.FullEarliest),
		"full_latest":   formatTimePtr(f.FullLatest),
		"recent_pace":   round(f.RecentPace),
		"usual_pace":    round(f.UsualPace),
		"points":        points,
	}
}
