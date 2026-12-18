package httpapi

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// threadDecisionResponse is one decision on the wire. Fields follow the
// sorted JSON names, the order the former map encoder used. author is the
// handle of the author or null; said_by is null unless a speaker was recorded.
type threadDecisionResponse struct {
	Author      *string                 `json:"author"`
	CreatedAt   string                  `json:"created_at"`
	ID          int64                   `json:"id"`
	Kind        string                  `json:"kind"`
	MessageID   *int64                  `json:"message_id"`
	SaidBy      *decisionSaidByResponse `json:"said_by"`
	SaidByHuman bool                    `json:"said_by_human"`
	Text        string                  `json:"text"`
	ThreadID    int64                   `json:"thread_id"`
}

// decisionSaidByResponse names who said a decision; machine and handle are
// absent when the speaker has no machine.
type decisionSaidByResponse struct {
	Handle  string `json:"handle,omitempty"`
	Machine string `json:"machine,omitempty"`
	Name    string `json:"name"`
}

// threadDecisionListResponse is the envelope of GET /threads/{id}/decisions.
type threadDecisionListResponse struct {
	HasMore    bool                     `json:"has_more"`
	Items      []threadDecisionResponse `json:"items"`
	NextCursor *string                  `json:"next_cursor"`
	Total      int                      `json:"total"`
}

// threadDecisionRow is one decision joined with the names the wire shape needs.
type threadDecisionRow struct {
	ID, ThreadID  int64
	Kind, Text    string
	SaidByHuman   bool
	MessageID     *int64
	CreatedAt     time.Time
	AuthorName    *string
	AuthorMachine *string
	SessionCode   string
	SaidByName    *string
	SaidByMachine *string
}

func decisionAuthorHandle(r threadDecisionRow) *string {
	if r.AuthorName == nil || *r.AuthorName == "" {
		return nil
	}
	h := *r.AuthorName
	if r.AuthorMachine != nil && *r.AuthorMachine != "" {
		h += "@" + *r.AuthorMachine
		if r.SessionCode != "" {
			h += "#" + r.SessionCode
		}
	}
	return &h
}

func decisionSaidBy(r threadDecisionRow) *decisionSaidByResponse {
	if r.SaidByName == nil || *r.SaidByName == "" {
		return nil
	}
	sb := &decisionSaidByResponse{Name: *r.SaidByName}
	if r.SaidByMachine != nil && *r.SaidByMachine != "" {
		sb.Machine = *r.SaidByMachine
		sb.Handle = *r.SaidByName + "@" + *r.SaidByMachine
	}
	return sb
}

func threadDecisionToJSON(r threadDecisionRow) threadDecisionResponse {
	return threadDecisionResponse{
		Author:      decisionAuthorHandle(r),
		CreatedAt:   r.CreatedAt.UTC().Format(time.RFC3339Nano),
		ID:          r.ID,
		Kind:        r.Kind,
		MessageID:   r.MessageID,
		SaidBy:      decisionSaidBy(r),
		SaidByHuman: r.SaidByHuman,
		Text:        r.Text,
		ThreadID:    r.ThreadID,
	}
}

func (rt *Router) queryThreadDecisions(ctx context.Context, threadID int64, limit int) ([]threadDecisionResponse, int) {
	items, total, _ := rt.queryThreadDecisionsPage(ctx, threadID, 0, limit)
	return items, total
}

func (rt *Router) queryThreadDecisionsPage(ctx context.Context, threadID int64, afterID int64, limit int) ([]threadDecisionResponse, int, bool) {
	items := make([]threadDecisionResponse, 0)
	if rt.deps.DB == nil || threadID <= 0 {
		return items, 0, false
	}
	if limit <= 0 {
		limit = 50
	}
	if limit > 500 {
		limit = 500
	}
	var total int
	_ = rt.deps.DB.QueryRow(ctx, `SELECT COUNT(*) FROM decisions WHERE thread_id = $1`, threadID).Scan(&total)
	if total == 0 {
		return items, 0, false
	}
	rows, err := rt.deps.DB.Query(ctx, `
		SELECT d.id, d.thread_id, d.kind, d.text, d.said_by_human, d.message_id, d.created_at,
		       a.name, m.name, a.agent_type, COALESCE(s.code, ''),
		       sa.name, sm.name
		FROM decisions d
		LEFT JOIN agents a ON a.id = d.author_agent
		LEFT JOIN machines m ON m.id = a.machine_id
		LEFT JOIN sessions s ON s.id = d.session_id
		LEFT JOIN agents sa ON sa.id = d.said_by_agent
		LEFT JOIN machines sm ON sm.id = sa.machine_id
		WHERE d.thread_id = $1
		  AND ($2::bigint = 0 OR d.id > $2::bigint)
		ORDER BY d.id ASC
		LIMIT $3
	`, threadID, afterID, limit+1)
	if err != nil {
		return items, total, false
	}
	defer rows.Close()
	for rows.Next() {
		var (
			r          threadDecisionRow
			authorType *string
		)
		if err := rows.Scan(
			&r.ID, &r.ThreadID, &r.Kind, &r.Text, &r.SaidByHuman, &r.MessageID, &r.CreatedAt,
			&r.AuthorName, &r.AuthorMachine, &authorType, &r.SessionCode,
			&r.SaidByName, &r.SaidByMachine,
		); err != nil {
			continue
		}
		items = append(items, threadDecisionToJSON(r))
	}
	hasMore := len(items) > limit
	if hasMore {
		items = items[:limit]
	}
	return items, total, hasMore
}

func (rt *Router) handleListThreadDecisions(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if _, err := rt.deps.Messaging.GetThread(r.Context(), actor, threadID); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	limit, err := parseOptionalInt(r.URL.Query().Get("limit"), "limit")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if limit <= 0 {
		limit = 200
	}
	rawCursor := strings.TrimSpace(r.URL.Query().Get("after"))
	if rawCursor == "" {
		rawCursor = strings.TrimSpace(r.URL.Query().Get("cursor"))
	}
	var afterID int64
	if rawCursor != "" {
		afterID, err = parsePositiveID(rawCursor, "after")
		if err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
	}
	items, total, hasMore := rt.queryThreadDecisionsPage(r.Context(), threadID, afterID, limit)
	var nextCursor *string
	if hasMore && len(items) > 0 {
		c := strconv.FormatInt(items[len(items)-1].ID, 10)
		nextCursor = &c
	}
	WriteJSON(w, http.StatusOK, threadDecisionListResponse{
		HasMore:    hasMore,
		Items:      items,
		NextCursor: nextCursor,
		Total:      total,
	})
}
