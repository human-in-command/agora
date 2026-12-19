package httpapi

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"time"
)

const (
	forYouContextSessionsMax = 50
)

// forYouCompactionJSON is an open compaction request of a session of the
// viewer. Fields follow the sorted JSON names, the order the former map encoder
// used.
type forYouCompactionJSON struct {
	forYouSpaces
	Handle      string             `json:"handle"`
	HumanLine   *string            `json:"human_line"`
	ID          int64              `json:"id"`
	Metrics     sessionMetricsView `json:"metrics"`
	RequestedOn string             `json:"requested_on"`
	Requester   *string            `json:"requester"`
	SessionCode string             `json:"session_code"`
	SessionRole *string            `json:"session_role"`
	State       string             `json:"state"`
	Type        string             `json:"type"`
	Why         *string            `json:"why"`

	session int64
}

func (c *forYouCompactionJSON) sessionID() int64 { return c.session }

// forYouContextSessionJSON is an active session whose context window is
// measured, in the fullest-first list.
type forYouContextSessionJSON struct {
	forYouSpaces
	AgentType           string             `json:"agent_type"`
	Code                string             `json:"code"`
	CompactionRequested *int64             `json:"compaction_requested"`
	Handle              string             `json:"handle"`
	Metrics             sessionMetricsView `json:"metrics"`
	Repo                *string            `json:"repo"`
	Role                *string            `json:"role"`
	SessionID           int64              `json:"session_id"`
}

func (c *forYouContextSessionJSON) sessionID() int64 { return c.SessionID }

// sessionMeasure is the metrics columns of a session row.
type sessionMeasure struct {
	machID                   int64
	aType                    string
	model                    *string
	lastSeen                 time.Time
	ctxMax                   *int
	mNature, mState, mReason *string
	measAt, measFor          *time.Time
}

func (m sessionMeasure) view(now time.Time, used *int, declared map[machineToolKey][]DeclaredModelWindow) sessionMetricsView {
	return buildSessionMetricsView(now, SessionMetricsInput{
		Model:          m.model,
		AgentType:      m.aType,
		ContextUsed:    used,
		ContextMax:     m.ctxMax,
		Nature:         m.mNature,
		State:          m.mState,
		Reason:         m.mReason,
		MeasuredAt:     m.measAt,
		MeasuredFor:    m.measFor,
		LastSeenAt:     &m.lastSeen,
		DeclaredModels: lookupDeclaredModelsForSession(declared, m.machID, m.aType),
	})
}

// compactionRow is an open compaction action with its session's metrics.
type compactionRow struct {
	actID, sessID   int64
	actType         string
	actState        string
	sCode           string
	requesterHandle string
	paramsRaw       []byte
	handle          string
	sRole           *string
	reqAt           time.Time
	ctxUsed         *int
	sessionMeasure
}

// forYouCompactions lists the open compaction requests of the viewer's active
// sessions, and the request of each session for the context list.
func (rt *Router) forYouCompactions(ctx context.Context, userID int64, now time.Time) ([]forYouCompactionJSON, map[int64]int64) {
	out := make([]forYouCompactionJSON, 0)
	bySession := make(map[int64]int64)
	list := rt.loadCompactionRows(ctx, userID)
	declared := rt.declaredModelsOf(ctx, machineIDsOf(list, func(r compactionRow) int64 { return r.machID }))
	for _, cr := range list {
		bySession[cr.sessID] = cr.actID
		why, humanLine := compactionNotes(cr.paramsRaw)
		out = append(out, forYouCompactionJSON{
			Handle:      cr.handle,
			HumanLine:   humanLine,
			ID:          cr.actID,
			Metrics:     cr.view(now, cr.ctxUsed, declared),
			RequestedOn: cr.reqAt.UTC().Format(time.RFC3339Nano),
			Requester:   optionalString(cr.requesterHandle),
			SessionCode: cr.sCode,
			SessionRole: cr.sRole,
			State:       cr.actState,
			Type:        cr.actType,
			Why:         why,
			session:     cr.sessID,
		})
	}
	return out, bySession
}

func (rt *Router) loadCompactionRows(ctx context.Context, userID int64) []compactionRow {
	rows, err := rt.deps.DB.Query(ctx, `
		SELECT act.id, act.type, act.state, act.requested_at, act.requester_handle, act.parameters,
		       s.id, s.code, s.role, a.name || '@' || m.name,
		       m.id, a.agent_type, s.model, s.last_seen_at,
		       sm.context_used, sm.context_max, sm.nature, sm.metric_state, sm.metric_reason, sm.measured_at, sm.measured_for
		FROM actions act
		JOIN sessions s ON s.id = act.target_session_id
		JOIN agents a ON a.id = s.agent_id
		JOIN machines m ON m.id = a.machine_id
		LEFT JOIN session_metrics sm ON sm.session_id = s.id
		WHERE act.type IN ('odea/session.compact', 'compact', 'compacter')
		  AND act.finished_at IS NULL
		  AND s.ended_at IS NULL
		  AND m.owner_user_id = $1
		ORDER BY act.requested_at ASC, act.id ASC
		LIMIT 50
	`, userID)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var list []compactionRow
	for rows.Next() {
		var cr compactionRow
		if err := rows.Scan(
			&cr.actID, &cr.actType, &cr.actState, &cr.reqAt, &cr.requesterHandle, &cr.paramsRaw,
			&cr.sessID, &cr.sCode, &cr.sRole, &cr.handle,
			&cr.machID, &cr.aType, &cr.model, &cr.lastSeen,
			&cr.ctxUsed, &cr.ctxMax, &cr.mNature, &cr.mState, &cr.mReason, &cr.measAt, &cr.measFor,
		); err == nil {
			list = append(list, cr)
		}
	}
	return list
}

// compactionParams is the subset of action parameters read by compactionNotes.
type compactionParams struct {
	Why       json.RawMessage `json:"why"`
	Reason    json.RawMessage `json:"reason"`
	HumanLine json.RawMessage `json:"human_line"`
}

func decodeNonEmptyJSONString(raw json.RawMessage) *string {
	if len(raw) == 0 {
		return nil
	}
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return nil
	}
	v := strings.TrimSpace(s)
	if v == "" {
		return nil
	}
	return &v
}

// compactionNotes reads why a compaction was asked and its human line from the
// action parameters.
func compactionNotes(paramsRaw []byte) (why, humanLine *string) {
	if len(paramsRaw) == 0 {
		return nil, nil
	}
	var p compactionParams
	if json.Unmarshal(paramsRaw, &p) != nil {
		return nil, nil
	}
	if why = decodeNonEmptyJSONString(p.Why); why == nil {
		why = decodeNonEmptyJSONString(p.Reason)
	}
	humanLine = decodeNonEmptyJSONString(p.HumanLine)
	return why, humanLine
}

func machineIDsOf[T any](rows []T, id func(T) int64) []int64 {
	seen := make(map[int64]struct{}, len(rows))
	out := make([]int64, 0, len(rows))
	for _, r := range rows {
		if mid := id(r); mid != 0 {
			if _, dup := seen[mid]; !dup {
				seen[mid] = struct{}{}
				out = append(out, mid)
			}
		}
	}
	return out
}

func (rt *Router) declaredModelsOf(ctx context.Context, machineIDs []int64) map[machineToolKey][]DeclaredModelWindow {
	return loadInstallationDeclaredModels(ctx, rt.deps.DB, machineIDs)
}

// contextSessionRow is an active session with a measured context window.
type contextSessionRow struct {
	sessID  int64
	sCode   string
	handle  string
	repo    string
	sRole   *string
	ctxUsed int
	sessionMeasure
}

// forYouContextSessions lists the active sessions measuring their context
// window, the fullest first, at most fifty; compactionBySession marks the ones
// with a compaction already requested.
func (rt *Router) forYouContextSessions(ctx context.Context, userID int64, now time.Time, compactionBySession map[int64]int64) []forYouContextSessionJSON {
	out := make([]forYouContextSessionJSON, 0)
	list := rt.loadContextSessionRows(ctx, userID)
	declared := rt.declaredModelsOf(ctx, machineIDsOf(list, func(r contextSessionRow) int64 { return r.machID }))
	type scored struct {
		pct, ctxUsed int
		card         forYouContextSessionJSON
	}
	cards := make([]scored, 0, len(list))
	for _, cr := range list {
		used := cr.ctxUsed
		metrics := cr.view(now, &used, declared)
		if metrics == nil {
			continue
		}
		pct := metrics.metricsPercent()
		if pct == nil {
			continue
		}
		card := forYouContextSessionJSON{
			AgentType: cr.aType,
			Code:      cr.sCode,
			Handle:    cr.handle,
			Metrics:   metrics,
			Repo:      optionalString(cr.repo),
			Role:      cr.sRole,
			SessionID: cr.sessID,
		}
		if cid, ok := compactionBySession[cr.sessID]; ok {
			card.CompactionRequested = &cid
		}
		cards = append(cards, scored{pct: *pct, ctxUsed: cr.ctxUsed, card: card})
	}
	sort.Slice(cards, func(i, j int) bool {
		if cards[i].pct != cards[j].pct {
			return cards[i].pct > cards[j].pct
		}
		return cards[i].ctxUsed > cards[j].ctxUsed
	})
	for i := 0; i < len(cards) && i < forYouContextSessionsMax; i++ {
		out = append(out, cards[i].card)
	}
	return out
}

func (rt *Router) loadContextSessionRows(ctx context.Context, userID int64) []contextSessionRow {
	rows, err := rt.deps.DB.Query(ctx, `
		SELECT s.id, s.code, s.role, a.name || '@' || m.name, a.agent_type, `+sessionRepoSQLExpr("''")+`,
		       m.id, s.model, s.last_seen_at,
		       sm.context_used, sm.context_max, sm.nature, sm.metric_state, sm.metric_reason, sm.measured_at, sm.measured_for
		FROM session_metrics sm
		JOIN sessions s ON s.id = sm.session_id
		JOIN agents a ON a.id = s.agent_id
		JOIN machines m ON m.id = a.machine_id
		WHERE s.ended_at IS NULL
		  AND sm.context_used IS NOT NULL
		  AND m.owner_user_id = $1
		LIMIT 200
	`, userID)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var list []contextSessionRow
	for rows.Next() {
		var cr contextSessionRow
		if err := rows.Scan(
			&cr.sessID, &cr.sCode, &cr.sRole, &cr.handle, &cr.aType, &cr.repo,
			&cr.machID, &cr.model, &cr.lastSeen,
			&cr.ctxUsed, &cr.ctxMax, &cr.mNature, &cr.mState, &cr.mReason, &cr.measAt, &cr.measFor,
		); err == nil {
			list = append(list, cr)
		}
	}
	return list
}
