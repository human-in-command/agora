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

// The history a quota forecast learns from, and the part of it served for the drawing. A
// window longer than a week learns from more than a month, and is drawn from its start.
const (
	quotaForecastHistory = 21 * 24 * time.Hour
	quotaMonthHistory    = 35 * 24 * time.Hour
	quotaForecastDrawn   = 7 * 24 * time.Hour
)

type quotaSeriesKey struct {
	accountID     int64
	scope, window string
}

// quotaSeries is the history of a quota window, and the stretches without any measure.
type quotaSeries struct {
	readings []domain.QuotaReading
	gaps     [][2]time.Time
}

// handleUIQuotasForecast serves GET /api/v3/ui/quotas/forecast: for each quota window of
// the caller, its recent readings and where it is heading before its reset. `forecast` is
// null when the history is too short to say; `starts_at` is the start of the running period
// of a window longer than a week, null for the others.
func (rt *Router) handleUIQuotasForecast(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	now := rt.deps.Clock.Now().UTC()
	out := make([]map[string]any, 0)
	if rt.deps.DB != nil {
		series, err := rt.loadQuotaSeries(r.Context(), actor.UserID, now.Add(-quotaMonthHistory))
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
			readings, gaps := series[k].readings, series[k].gaps
			drawn := now.Add(-quotaForecastDrawn)
			var forecast *domain.QuotaForecast
			start := domain.QuotaMonthStart(k.window, readings)
			if start != nil {
				drawn = *start
				forecast = domain.ForecastMonth(readings, now)
				readings = domain.QuotaPeriodReadings(readings)
			} else {
				readings = quotaReadingsSince(readings, now.Add(-quotaForecastHistory))
				forecast = domain.ForecastQuota(readings, now)
			}
			out = append(out, map[string]any{
				"tool_account_id": k.accountID,
				"scope":           k.scope,
				"window":          k.window,
				"starts_at":       formatTimePtr(start),
				"readings":        quotaReadingsJSON(quotaReadingsSince(readings, drawn)),
				"gaps":            quotaGapsJSON(gaps, drawn),
				"forecast":        quotaForecastJSON(forecast),
			})
		}
	}
	WriteJSON(w, http.StatusOK, map[string]any{"now": now.Format(time.RFC3339Nano), "quotas": out})
}

// loadQuotaSeries reads the history of every quota window, only where it moves: the middle
// readings of a flat stretch say nothing more than its two ends. The two ends of a stretch
// without any measure are kept too: a flat line and no line at all are not the same.
func (rt *Router) loadQuotaSeries(ctx context.Context, userID int64, since time.Time) (map[quotaSeriesKey]quotaSeries, error) {
	rows, err := rt.deps.DB.Query(ctx, `
		SELECT tool_account_id, scope, window_name, utilization, resets_at, measured_at, measured_before
		FROM (
			SELECT id, tool_account_id, scope, window_name, utilization, resets_at, measured_at,
			       LAG(utilization) OVER w AS previous, LEAD(utilization) OVER w AS next,
			       LAG(measured_at) OVER w AS measured_before, LEAD(measured_at) OVER w AS measured_after
			FROM quota_history
			WHERE owner_user_id = $1 AND measured_at >= $2 AND utilization IS NOT NULL
			WINDOW w AS (PARTITION BY tool_account_id, scope, window_name ORDER BY measured_at, id)
		) h
		WHERE previous IS DISTINCT FROM utilization OR next IS DISTINCT FROM utilization
		   OR measured_at - measured_before > $3 OR measured_after - measured_at > $3
		ORDER BY measured_at, id
	`, userID, since, domain.QuotaStaleAfter)
	if err != nil {
		return nil, fmt.Errorf("query quota series: %w", err)
	}
	defer rows.Close()
	out := make(map[quotaSeriesKey]quotaSeries)
	for rows.Next() {
		var (
			k        quotaSeriesKey
			util     float64
			resetsAt *time.Time
			at       time.Time
			before   *time.Time
		)
		if err := rows.Scan(&k.accountID, &k.scope, &k.window, &util, &resetsAt, &at, &before); err != nil {
			return nil, fmt.Errorf("scan quota series: %w", err)
		}
		k.scope = strings.ToLower(strings.TrimSpace(k.scope))
		k.window = normalizeQuotaWindow(k.window)
		s := out[k]
		s.readings = append(s.readings, domain.QuotaReading{At: at.UTC(), Utilization: util, ResetsAt: resetsAt})
		if before != nil && at.Sub(*before) > domain.QuotaStaleAfter {
			s.gaps = append(s.gaps, [2]time.Time{before.UTC(), at.UTC()})
		}
		out[k] = s
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate quota series: %w", err)
	}
	return out, nil
}

func quotaReadingsSince(readings []domain.QuotaReading, since time.Time) []domain.QuotaReading {
	first := sort.Search(len(readings), func(i int) bool { return !readings[i].At.Before(since) })
	return readings[first:]
}

func quotaReadingsJSON(readings []domain.QuotaReading) [][2]any {
	out := make([][2]any, 0, len(readings))
	for _, m := range readings {
		out = append(out, [2]any{m.At.Unix(), m.Utilization})
	}
	return out
}

func quotaGapsJSON(gaps [][2]time.Time, since time.Time) [][2]int64 {
	out := make([][2]int64, 0, len(gaps))
	for _, g := range gaps {
		if g[1].After(since) {
			out = append(out, [2]int64{g[0].Unix(), g[1].Unix()})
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
