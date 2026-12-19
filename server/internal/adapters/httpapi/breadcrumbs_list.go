package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

const (
	breadcrumbsDefaultLimit = 50
	breadcrumbsMaxLimit     = 200
)

// breadcrumbResponse is one breadcrumb on the wire. Fields follow the sorted
// JSON names, the order the former map encoder used.
type breadcrumbResponse struct {
	CreatedAt string  `json:"created_at"`
	From      *string `json:"from"`
	ID        int64   `json:"id"`
	Kind      string  `json:"kind"`
	Line      string  `json:"line"`
	ThreadID  *int64  `json:"thread_id"`
}

// breadcrumbsPageResponse is a page of breadcrumbs.
type breadcrumbsPageResponse struct {
	HasMore    bool                 `json:"has_more"`
	Items      []breadcrumbResponse `json:"items"`
	NextCursor *int64               `json:"next_cursor"`
}

func (rt *Router) handleListBreadcrumbs(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	if !actor.IsAuthenticated() || actor.Kind == domain.ActorGateway {
		WriteError(w, r, rt.deps.Logger, domain.ErrUnauthorized)
		return
	}
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	afterID, err := parseBreadcrumbsAfter(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	limit, err := parseBreadcrumbsLimit(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	page, err := rt.listBreadcrumbs(r.Context(), actor, afterID, limit)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, page)
}

func parseBreadcrumbsAfter(r *http.Request) (int64, error) {
	raw := strings.TrimSpace(r.URL.Query().Get("after"))
	if raw == "" {
		return 0, nil
	}
	v, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || v < 0 {
		return 0, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Invalid 'after' cursor.",
			"Provide a non-negative integer cursor.",
			apiv3.FieldProblem{Name: "after", Problem: "must be a non-negative integer"},
		)
	}
	return v, nil
}

func parseBreadcrumbsLimit(r *http.Request) (int, error) {
	raw := strings.TrimSpace(r.URL.Query().Get("limit"))
	if raw == "" {
		return breadcrumbsDefaultLimit, nil
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v <= 0 {
		return 0, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Invalid 'limit' parameter.",
			"Provide a positive integer limit.",
			apiv3.FieldProblem{Name: "limit", Problem: "must be a positive integer"},
		)
	}
	return min(v, breadcrumbsMaxLimit), nil
}

// breadcrumbsQuery returns the query listing the caller's breadcrumbs: a
// session sees the ones addressed to its agent, anyone else the ones addressed
// to their human agent.
func breadcrumbsQuery(actor domain.Actor, afterID int64, limit int) (string, []any) {
	if actor.Kind == domain.ActorSession && actor.AgentID > 0 {
		return `
			SELECT b.id, b.kind, b.line, b.thread_id, b.created_at,
			       fa.name, fm.name
			FROM breadcrumbs b
			LEFT JOIN agents fa ON fa.id = b.from_agent
			LEFT JOIN machines fm ON fm.id = fa.machine_id
			WHERE b.to_agent = $1
			  AND (b.to_session IS NULL OR b.to_session = $2)
			  AND b.id > $3
			ORDER BY b.id ASC
			LIMIT $4
		`, []any{actor.AgentID, actor.SessionID, afterID, limit + 1}
	}
	return `
		SELECT b.id, b.kind, b.line, b.thread_id, b.created_at,
		       fa.name, fm.name
		FROM breadcrumbs b
		JOIN agents ta ON ta.id = b.to_agent
		LEFT JOIN agents fa ON fa.id = b.from_agent
		LEFT JOIN machines fm ON fm.id = fa.machine_id
		WHERE ta.user_id = $1
		  AND ta.agent_type = 'human'
		  AND b.id > $2
		ORDER BY b.id ASC
		LIMIT $3
	`, []any{actor.UserID, afterID, limit + 1}
}

// listBreadcrumbs reads up to limit rows; one extra row means more pages.
func (rt *Router) listBreadcrumbs(ctx context.Context, actor domain.Actor, afterID int64, limit int) (breadcrumbsPageResponse, error) {
	page := breadcrumbsPageResponse{Items: make([]breadcrumbResponse, 0, min(limit, breadcrumbsMaxLimit))}
	query, args := breadcrumbsQuery(actor, afterID, limit)
	rows, err := rt.deps.DB.Query(ctx, query, args...)
	if err != nil {
		return page, fmt.Errorf("list breadcrumbs: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			item      breadcrumbResponse
			createdAt time.Time
			fromName  *string
			fromMach  *string
		)
		if err := rows.Scan(&item.ID, &item.Kind, &item.Line, &item.ThreadID, &createdAt, &fromName, &fromMach); err != nil {
			return page, fmt.Errorf("scan breadcrumb: %w", err)
		}
		if len(page.Items) >= limit {
			page.HasMore = true
			break
		}
		if fromName != nil && fromMach != nil {
			handle := *fromName + "@" + *fromMach
			item.From = &handle
		}
		item.CreatedAt = createdAt.UTC().Format(time.RFC3339Nano)
		page.Items = append(page.Items, item)
		id := item.ID
		page.NextCursor = &id
	}
	if err := rows.Err(); err != nil {
		return page, fmt.Errorf("iterate breadcrumbs: %w", err)
	}
	if !page.HasMore {
		page.NextCursor = nil
	}
	return page, nil
}
