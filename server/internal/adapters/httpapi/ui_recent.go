package httpapi

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

const (
	recentPageLimit    = 200
	recentColdStartMax = 60
)

// uiRecentResponse is what the interface polls for new messages, delivery
// receipts and session activity. messages repeats items for older readers.
// Fields follow the sorted JSON names, the order the former map encoder used.
type uiRecentResponse struct {
	ActivityRev string             `json:"activity_rev"`
	DeliveredAt string             `json:"delivered_at"`
	Deliveries  []uiRecentDelivery `json:"deliveries"`
	Items       []uiRecentItem     `json:"items"`
	LastID      int64              `json:"last_id"`
	Messages    []uiRecentItem     `json:"messages"`
	ServerTime  string             `json:"server_time"`
}

// uiRecentItem is one new message. A foreign author shows under a public name,
// without handle and session code.
type uiRecentItem struct {
	AgentType        string  `json:"agent_type"`
	At               string  `json:"at"`
	Author           string  `json:"author"`
	CreatedAt        string  `json:"created_at"`
	External         bool    `json:"external"`
	Handle           *string `json:"handle"`
	ID               int64   `json:"id"`
	Kind             string  `json:"kind"`
	PublicNameSource *string `json:"public_name_source,omitempty"`
	SessionCode      *string `json:"session_code"`
	ThreadID         int64   `json:"thread_id"`
}

// uiRecentDelivery tells that a session of the viewer received a thread up to a
// message.
type uiRecentDelivery struct {
	At          string `json:"at"`
	SessionCode string `json:"session_code"`
	ThreadID    int64  `json:"thread_id"`
	Upto        int64  `json:"upto"`
}

// recentMessageRow is one message row of the recent query.
type recentMessageRow struct {
	id, threadID, agentID               int64
	kind, authorName, author, agentType string
	external                            bool
	code                                string
	createdAt                           time.Time
}

func (rt *Router) buildUIRecentJSON(ctx context.Context, actor domain.Actor, r *http.Request) uiRecentResponse {
	now := rt.deps.Clock.Now().UTC()
	resp := uiRecentResponse{
		Deliveries: make([]uiRecentDelivery, 0),
		Items:      make([]uiRecentItem, 0),
		ServerTime: now.Format(time.RFC3339Nano),
	}
	resp.DeliveredAt = resp.ServerTime
	if rt.deps.DB != nil {
		resp.LastID = rt.lastVisibleMessageID(ctx, actor.UserID)
		cursor := recentCursorFrom(r, now)
		resp.Items = rt.loadRecentItems(ctx, actor, cursor)
		resp.Deliveries = rt.loadRecentDeliveries(ctx, actor, r, cursor.since)
		resp.ActivityRev = rt.activityRevision(ctx, actor.UserID, now)
	}
	resp.Messages = resp.Items
	return resp
}

func (rt *Router) lastVisibleMessageID(ctx context.Context, userID int64) int64 {
	var lastID int64
	_ = rt.deps.DB.QueryRow(ctx, `
		SELECT COALESCE((
			SELECT m.id
			FROM messages m
			JOIN threads t ON t.id = m.thread_id
			WHERE m.deleted_at IS NULL
			  AND `+userSeesThreadSQL("t", "$1")+`
			ORDER BY m.id DESC
			LIMIT 1
		), 0)
	`, userID).Scan(&lastID)
	return lastID
}

// recentCursor says where a recent poll starts: after a message, or on a cold
// start in the last few seconds.
type recentCursor struct {
	afterID    int64
	afterGiven bool
	since      *time.Time
}

func recentCursorFrom(r *http.Request, now time.Time) recentCursor {
	var c recentCursor
	if raw := strings.TrimSpace(r.URL.Query().Get("after")); raw != "" {
		if v, err := strconv.ParseInt(raw, 10, 64); err == nil && v >= 0 {
			c.afterID = v
			c.afterGiven = true
		}
	}
	// since_s (clamped to 60s) seeds a cold start: with no cursor, return the
	// messages of the last few seconds so live traffic shows up right away.
	sinceS := min(queryInt(r, "since_s", 0), recentColdStartMax)
	if sinceS > 0 && c.afterID == 0 {
		t := now.Add(-time.Duration(sinceS) * time.Second)
		c.since = &t
	}
	return c
}

func (rt *Router) loadRecentItems(ctx context.Context, actor domain.Actor, c recentCursor) []uiRecentItem {
	items := make([]uiRecentItem, 0)
	recentSelect := `
		SELECT msg.id, msg.thread_id, msg.kind,
		       COALESCE(a.id, 0),
		       COALESCE(a.name, ''),
		       COALESCE(CASE WHEN a.agent_type IN ('human', 'humain') THEN a.name || '@agora' ELSE a.name || '@' || m.name END, ''),
		       COALESCE(a.agent_type, ''),
		       COALESCE(
		         (a.id IS NOT NULL AND COALESCE(a.user_id, m.owner_user_id) IS NOT NULL AND COALESCE(a.user_id, m.owner_user_id) <> $1)
		         OR a.agent_type IN ('invite', 'guest'),
		         false
		       ),
		       COALESCE(s.code, ''),
		       msg.created_at
		FROM messages msg
		JOIN threads t ON t.id = msg.thread_id
		LEFT JOIN agents a ON a.id = msg.author_agent
		LEFT JOIN machines m ON m.id = a.machine_id
		LEFT JOIN sessions s ON s.id = msg.author_session
		WHERE msg.deleted_at IS NULL
		  AND ` + userSeesThreadSQL("t", "$1") + `
	`
	var (
		query string
		args  []any
	)
	switch {
	case c.since != nil:
		query = recentSelect + " AND msg.created_at >= $2 ORDER BY msg.id ASC LIMIT 200"
		args = []any{actor.UserID, *c.since}
	case c.afterGiven:
		query = recentSelect + " AND msg.id > $2 ORDER BY msg.id ASC LIMIT 200"
		args = []any{actor.UserID, c.afterID}
	default:
		return items
	}
	rows, err := rt.deps.DB.Query(ctx, query, args...)
	if err != nil {
		return items
	}
	defer rows.Close()
	var (
		list       []recentMessageRow
		foreignIDs []int64
	)
	for rows.Next() {
		var row recentMessageRow
		if err := rows.Scan(&row.id, &row.threadID, &row.kind, &row.agentID, &row.authorName, &row.author, &row.agentType, &row.external, &row.code, &row.createdAt); err != nil {
			continue
		}
		if row.external && row.agentID > 0 && !isHumanAgentType(row.agentType) && !domain.IsGuestAgentType(row.agentType) {
			foreignIDs = append(foreignIDs, row.agentID)
		}
		list = append(list, row)
	}
	pubNames := rt.resolvePublicAgentNames(ctx, foreignIDs, nil)
	for _, row := range list {
		items = append(items, recentItemOf(row, pubNames))
	}
	return items
}

// recentItemOf shows a message; a foreign author keeps only a public name.
func recentItemOf(row recentMessageRow, pubNames map[int64]domain.PublicAgentName) uiRecentItem {
	ts := row.createdAt.UTC().Format(time.RFC3339Nano)
	item := uiRecentItem{
		AgentType: row.agentType,
		At:        ts,
		Author:    row.author,
		CreatedAt: ts,
		External:  row.external,
		Handle:    &row.author,
		ID:        row.id,
		Kind:      row.kind,
		ThreadID:  row.threadID,
	}
	if row.code != "" {
		code := row.code
		item.SessionCode = &code
	}
	if !row.external {
		return item
	}
	if row.agentID > 0 && !isHumanAgentType(row.agentType) && !domain.IsGuestAgentType(row.agentType) {
		pn, ok := pubNames[row.agentID]
		if !ok {
			pn = domain.ResolvePublicAgentName(domain.PublicAgentNameInput{AgentType: row.agentType})
		}
		item.Author = pn.Name
		src := pn.Source
		item.PublicNameSource = &src
	} else {
		item.Author = row.authorName
	}
	item.Handle = nil
	item.SessionCode = nil
	return item
}

// loadRecentDeliveries lists the delivery receipts since delivered_after (or
// since_s on a cold start), strictly scoped to sessions owned by the viewer in
// visible threads.
func (rt *Router) loadRecentDeliveries(ctx context.Context, actor domain.Actor, r *http.Request, coldStart *time.Time) []uiRecentDelivery {
	out := make([]uiRecentDelivery, 0)
	var since *time.Time
	if raw := strings.TrimSpace(r.URL.Query().Get("delivered_after")); raw != "" {
		if ts, err := time.Parse(time.RFC3339, raw); err == nil {
			since = &ts
		}
	}
	if since == nil {
		since = coldStart
	}
	if since == nil {
		return out
	}
	rows, err := rt.deps.DB.Query(ctx, `
		SELECT s.code, tr.thread_id, tr.received_upto, tr.received_at
		FROM thread_receipts tr
		JOIN sessions s ON s.id = tr.session_id
		JOIN agents a ON a.id = s.agent_id
		JOIN machines m ON m.id = a.machine_id
		JOIN threads t ON t.id = tr.thread_id
		WHERE tr.received_at >= $2
		  AND m.owner_user_id = $1
		  AND `+userSeesThreadSQL("t", "$1")+`
		ORDER BY tr.received_at ASC
		LIMIT 200
	`, actor.UserID, *since)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var d uiRecentDelivery
		var at time.Time
		if err := rows.Scan(&d.SessionCode, &d.ThreadID, &d.Upto, &at); err == nil {
			d.At = at.UTC().Format(time.RFC3339Nano)
			out = append(out, d)
		}
	}
	return out
}

// activityRevision joins "<id>:<state>:<detail>:<in_turn>" of the viewer's open
// sessions with "|": it changes whenever a session's activity does.
func (rt *Router) activityRevision(ctx context.Context, userID int64, now time.Time) string {
	rows, err := rt.deps.DB.Query(ctx, `
		SELECT s.id
		FROM sessions s
		JOIN agents a ON a.id = s.agent_id
		JOIN machines m ON m.id = a.machine_id
		WHERE s.ended_at IS NULL
		  AND a.agent_type NOT IN ('human', 'humain')
		  AND m.owner_user_id = $1
		ORDER BY s.id ASC
	`, userID)
	if err != nil {
		return ""
	}
	var openSIDs []int64
	for rows.Next() {
		var sid int64
		if err := rows.Scan(&sid); err == nil {
			openSIDs = append(openSIDs, sid)
		}
	}
	rows.Close()
	var presMap map[int64]ports.SessionPresence
	if rt.deps.Orchestration != nil && len(openSIDs) > 0 {
		presMap = rt.deps.Orchestration.GetSessionPresences(ctx, openSIDs)
	}
	parts := make([]string, 0, len(openSIDs))
	for _, sid := range openSIDs {
		state, detail, turn := "unknown", "", "0"
		if p, ok := presMap[sid]; ok {
			state, detail, turn = sessionActivityParts(now, p)
		}
		parts = append(parts, strconv.FormatInt(sid, 10)+":"+state+":"+detail+":"+turn)
	}
	return strings.Join(parts, "|")
}

// sessionActivityParts reads the state, detail and in-turn flag of a session
// presence; a stale or unreadable activity stays "unknown".
func sessionActivityParts(now time.Time, p ports.SessionPresence) (state, detail, turn string) {
	state, turn = "unknown", "0"
	actObj, inTurn := buildSessionActivityView(now, nil, &p, nil)
	if am, ok := actObj.(map[string]any); ok {
		if st, ok := am["state"].(string); ok && st != "" && am["stale"] != true {
			state = st
			if dt, ok := am["detail"].(string); ok {
				detail = dt
			}
		}
	}
	if inTurn {
		turn = "1"
	}
	return state, detail, turn
}
