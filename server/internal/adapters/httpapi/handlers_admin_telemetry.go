package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

const (
	feedbackMaxTitleRunes      = 200
	feedbackMaxDetailRunes     = 8000
	feedbackMaxCommandRunes    = 200
	feedbackMaxTriageNoteRunes = 4000
	feedbackDefaultListLimit   = 50
	feedbackMaxListLimit       = 200
	telemetryRecentHandoffs    = 20
	telemetryRecentArbitration = 30
	telemetryRecentFeedback    = 20
	telemetryMaxConductAgents  = 30
)

type agentFeedbackItem struct {
	ID          int64     `json:"id"`
	OwnerUserID *int64    `json:"owner_user_id,omitempty"`
	SessionID   *int64    `json:"session_id,omitempty"`
	ActorHandle string    `json:"actor_handle"`
	Category    string    `json:"category"`
	Title       string    `json:"title"`
	Detail      string    `json:"detail"`
	Command     string    `json:"command"`
	ThreadID    *int64    `json:"thread_id,omitempty"`
	Status      string    `json:"status"`
	TriageNote  string    `json:"triage_note"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type createFeedbackRequest struct {
	Category string `json:"category"`
	Title    string `json:"title"`
	Detail   string `json:"detail"`
	Command  string `json:"command"`
	ThreadID *int64 `json:"thread_id"`
}

type patchFeedbackRequest struct {
	Status     *string `json:"status"`
	TriageNote *string `json:"triage_note"`
}

func (rt *Router) registerAdminTelemetryRoutes() {
	rt.mux.HandleFunc("POST /api/v3/feedback", rt.handleCreateFeedback)
	rt.mux.HandleFunc("GET /api/v3/admin/feedback", rt.handleAdminListFeedback)
	rt.mux.HandleFunc("PATCH /api/v3/admin/feedback/{id}", rt.handleAdminPatchFeedback)
	rt.mux.HandleFunc("GET /api/v3/admin/telemetry/functional", rt.handleAdminFunctionalTelemetry)
}

func (rt *Router) requirePlatformAdmin(r *http.Request) (domain.Actor, error) {
	actor, ok := ActorFromContext(r.Context())
	if !ok || !actor.IsAuthenticated() {
		return domain.Actor{}, domain.Unauthorized(
			apiv3.CodeMissingToken,
			"Authentication is required for this endpoint.",
			"Sign in as a platform administrator and retry.",
		)
	}
	if !actor.PlatformAdmin {
		return domain.Actor{}, domain.Forbidden(
			apiv3.CodeNotPlatformAdmin,
			"This endpoint is restricted to platform administrators.",
			"Sign in as a platform administrator.",
		)
	}
	return actor, nil
}

func isValidFeedbackCategory(cat string) bool {
	switch cat {
	case "bug", "friction", "missing", "ux", "other":
		return true
	default:
		return false
	}
}

func isValidFeedbackStatus(status string) bool {
	switch status {
	case "open", "triaged", "resolved", "wontfix":
		return true
	default:
		return false
	}
}

func actorFeedbackHandle(actor domain.Actor) string {
	if actor.AgentName != "" && actor.MachineName != "" {
		return actor.AgentName + "@" + actor.MachineName
	}
	if actor.AgentName != "" {
		return actor.AgentName
	}
	if actor.UserLogin != "" {
		return actor.UserLogin
	}
	if actor.MachineName != "" {
		return actor.MachineName
	}
	return string(actor.Kind)
}

func (rt *Router) handleCreateFeedback(w http.ResponseWriter, r *http.Request) {
	actor, ok := ActorFromContext(r.Context())
	if !ok || !actor.IsAuthenticated() {
		WriteError(w, r, rt.deps.Logger, domain.Unauthorized(
			apiv3.CodeMissingToken,
			"Authentication is required to submit feedback.",
			"Authenticate with a session, machine, or operator credential and retry.",
		))
		return
	}
	if rt.deps.DB == nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("database pool is not configured"))
		return
	}

	var req createFeedbackRequest
	if err := DecodeJSON(w, r, &req, 64<<10); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	category := strings.ToLower(strings.TrimSpace(req.Category))
	if !isValidFeedbackCategory(category) {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Field 'category' must be one of: bug, friction, missing, ux, other.",
			"Pass a supported category value.",
		))
		return
	}

	title := strings.TrimSpace(req.Title)
	if title == "" {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Field 'title' is required and cannot be empty.",
			"Provide a concise non-empty title.",
		))
		return
	}
	if utf8.RuneCountInString(title) > feedbackMaxTitleRunes {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("Field 'title' exceeds the %d-character limit.", feedbackMaxTitleRunes),
			"Shorten the title and place extra context in 'detail'.",
		))
		return
	}

	detail := strings.TrimSpace(req.Detail)
	if utf8.RuneCountInString(detail) > feedbackMaxDetailRunes {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("Field 'detail' exceeds the %d-character limit.", feedbackMaxDetailRunes),
			"Shorten the detail text and retry.",
		))
		return
	}

	command := strings.TrimSpace(req.Command)
	if utf8.RuneCountInString(command) > feedbackMaxCommandRunes {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("Field 'command' exceeds the %d-character limit.", feedbackMaxCommandRunes),
			"Provide only the short command name or invocation.",
		))
		return
	}

	if req.ThreadID != nil && *req.ThreadID <= 0 {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Field 'thread_id' must be a positive integer when provided.",
			"Pass a valid thread_id or omit the field.",
		))
		return
	}

	var ownerUserID *int64
	if actor.UserID > 0 {
		uid := actor.UserID
		ownerUserID = &uid
	}
	var sessionID *int64
	if actor.SessionID > 0 {
		sid := actor.SessionID
		sessionID = &sid
	}
	handle := actorFeedbackHandle(actor)

	var item agentFeedbackItem
	err := rt.deps.DB.QueryRow(r.Context(), `
		INSERT INTO agent_feedback (
			owner_user_id, session_id, actor_handle, category, title, detail, command, thread_id
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		RETURNING id, owner_user_id, session_id, actor_handle, category, title, detail, command,
		          thread_id, status, triage_note, created_at, updated_at
	`, ownerUserID, sessionID, handle, category, title, detail, command, req.ThreadID).Scan(
		&item.ID, &item.OwnerUserID, &item.SessionID, &item.ActorHandle,
		&item.Category, &item.Title, &item.Detail, &item.Command,
		&item.ThreadID, &item.Status, &item.TriageNote, &item.CreatedAt, &item.UpdatedAt,
	)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("insert agent_feedback: %w", err))
		return
	}

	WriteJSON(w, http.StatusCreated, item)
}

func (rt *Router) handleAdminListFeedback(w http.ResponseWriter, r *http.Request) {
	if _, err := rt.requirePlatformAdmin(r); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if rt.deps.DB == nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("database pool is not configured"))
		return
	}

	statusFilter := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("status")))
	if statusFilter != "" && !isValidFeedbackStatus(statusFilter) {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Query parameter 'status' must be one of: open, triaged, resolved, wontfix.",
			"Pass a valid status filter or omit it.",
		))
		return
	}

	limit := feedbackDefaultListLimit
	if rawLimit := strings.TrimSpace(r.URL.Query().Get("limit")); rawLimit != "" {
		parsed, err := strconv.Atoi(rawLimit)
		if err != nil || parsed <= 0 {
			WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
				apiv3.CodeInvalidField,
				"Query parameter 'limit' must be a positive integer.",
				"Pass a limit between 1 and 200.",
			))
			return
		}
		if parsed > feedbackMaxListLimit {
			parsed = feedbackMaxListLimit
		}
		limit = parsed
	}

	var (
		rows pgx.Rows
		err  error
	)
	if statusFilter != "" {
		rows, err = rt.deps.DB.Query(r.Context(), `
			SELECT id, owner_user_id, session_id, actor_handle, category, title, detail, command,
			       thread_id, status, triage_note, created_at, updated_at
			FROM agent_feedback
			WHERE status = $1
			ORDER BY created_at DESC, id DESC
			LIMIT $2
		`, statusFilter, limit)
	} else {
		rows, err = rt.deps.DB.Query(r.Context(), `
			SELECT id, owner_user_id, session_id, actor_handle, category, title, detail, command,
			       thread_id, status, triage_note, created_at, updated_at
			FROM agent_feedback
			ORDER BY created_at DESC, id DESC
			LIMIT $1
		`, limit)
	}
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("list agent_feedback: %w", err))
		return
	}
	defer rows.Close()

	items := make([]agentFeedbackItem, 0)
	for rows.Next() {
		var item agentFeedbackItem
		if scanErr := rows.Scan(
			&item.ID, &item.OwnerUserID, &item.SessionID, &item.ActorHandle,
			&item.Category, &item.Title, &item.Detail, &item.Command,
			&item.ThreadID, &item.Status, &item.TriageNote, &item.CreatedAt, &item.UpdatedAt,
		); scanErr != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("scan agent_feedback: %w", scanErr))
			return
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("iterate agent_feedback: %w", err))
		return
	}

	WriteJSON(w, http.StatusOK, map[string]any{
		"items": items,
		"count": len(items),
	})
}

func (rt *Router) handleAdminPatchFeedback(w http.ResponseWriter, r *http.Request) {
	if _, err := rt.requirePlatformAdmin(r); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if rt.deps.DB == nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("database pool is not configured"))
		return
	}

	id, err := strconv.ParseInt(strings.TrimSpace(r.PathValue("id")), 10, 64)
	if err != nil || id <= 0 {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Path parameter 'id' must be a positive integer.",
			"Pass a valid feedback ID.",
		))
		return
	}

	var req patchFeedbackRequest
	if err := DecodeJSON(w, r, &req, 32<<10); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if req.Status == nil && req.TriageNote == nil {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"At least one of 'status' or 'triage_note' must be provided.",
			"Send status and/or triage_note in the JSON body.",
		))
		return
	}

	var nextStatus *string
	if req.Status != nil {
		st := strings.ToLower(strings.TrimSpace(*req.Status))
		if !isValidFeedbackStatus(st) {
			WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
				apiv3.CodeInvalidField,
				"Field 'status' must be one of: open, triaged, resolved, wontfix.",
				"Pass a valid status value.",
			))
			return
		}
		nextStatus = &st
	}

	var nextNote *string
	if req.TriageNote != nil {
		note := strings.TrimSpace(*req.TriageNote)
		if utf8.RuneCountInString(note) > feedbackMaxTriageNoteRunes {
			WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
				apiv3.CodeInvalidField,
				fmt.Sprintf("Field 'triage_note' exceeds the %d-character limit.", feedbackMaxTriageNoteRunes),
				"Shorten the triage note and retry.",
			))
			return
		}
		nextNote = &note
	}

	var item agentFeedbackItem
	err = rt.deps.DB.QueryRow(r.Context(), `
		UPDATE agent_feedback
		SET status = COALESCE($2, status),
		    triage_note = COALESCE($3, triage_note),
		    updated_at = NOW()
		WHERE id = $1
		RETURNING id, owner_user_id, session_id, actor_handle, category, title, detail, command,
		          thread_id, status, triage_note, created_at, updated_at
	`, id, nextStatus, nextNote).Scan(
		&item.ID, &item.OwnerUserID, &item.SessionID, &item.ActorHandle,
		&item.Category, &item.Title, &item.Detail, &item.Command,
		&item.ThreadID, &item.Status, &item.TriageNote, &item.CreatedAt, &item.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(
				apiv3.CodeNotFound,
				"Feedback entry not found.",
				"Verify the feedback ID and retry.",
			))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("update agent_feedback: %w", err))
		return
	}

	WriteJSON(w, http.StatusOK, item)
}

func (rt *Router) handleAdminFunctionalTelemetry(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requirePlatformAdmin(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	ctx := r.Context()
	now := rt.deps.Clock.Now().UTC()

	endpoints := rt.functionalMetrics.Snapshot()
	handoffs := rt.queryHandoffsTelemetry(ctx)
	arbitration := rt.queryArbitrationTelemetry(ctx)
	feedback := rt.queryFeedbackTelemetry(ctx)
	technical := rt.queryTechnicalTelemetry(ctx, now)
	conduct := rt.queryConductTelemetry(ctx, actor.UserID, now)
	commands := rt.queryCommandUsage(ctx, actor.UserID, now)

	WriteJSON(w, http.StatusOK, map[string]any{
		"server_time": now.Format(time.RFC3339Nano),
		"endpoints":   endpoints,
		"handoffs":    handoffs,
		"arbitration": arbitration,
		"feedback":    feedback,
		"technical":   technical,
		"conduct":     conduct,
		"commands":    commands,
	})
}

func (rt *Router) queryConductTelemetry(ctx context.Context, viewerUserID int64, now time.Time) domain.ConductTelemetryReport {
	out := domain.ConductTelemetryReport{
		Window7d:  domain.EmptyConductWindowReport(7),
		Window30d: domain.EmptyConductWindowReport(30),
	}
	if rt.deps.Conduct == nil {
		return out
	}
	logger := rt.deps.Logger
	if logger == nil {
		logger = slog.Default()
	}
	if w7, err := rt.deps.Conduct.QueryConductWindow(ctx, 7, now.AddDate(0, 0, -7), telemetryMaxConductAgents); err == nil {
		out.Window7d = w7
	} else {
		logger.Warn("conduct telemetry query failed", slog.Int("days", 7), slog.Any("error", err))
	}
	if w30, err := rt.deps.Conduct.QueryConductWindow(ctx, 30, now.AddDate(0, 0, -30), telemetryMaxConductAgents); err == nil {
		out.Window30d = w30
	} else {
		logger.Warn("conduct telemetry query failed", slog.Int("days", 30), slog.Any("error", err))
	}
	rt.maskConductAgentHandles(ctx, viewerUserID, &out.Window7d, &out.Window30d)
	return out
}

// maskConductAgentHandles applies the #16 public agent name resolver to every
// foreign-owned agent in conduct telemetry so another user's raw folder name
// or machine hostname never appears in /admin.
func (rt *Router) maskConductAgentHandles(ctx context.Context, viewerUserID int64, windows ...*domain.ConductWindowReport) {
	var foreignIDs []int64
	seen := make(map[int64]struct{})
	for _, w := range windows {
		if w == nil {
			continue
		}
		for _, a := range w.ByAgent {
			if a.AgentID <= 0 || !isForeignOwner(viewerUserID, a.OwnerUserID) {
				continue
			}
			if _, ok := seen[a.AgentID]; !ok {
				seen[a.AgentID] = struct{}{}
				foreignIDs = append(foreignIDs, a.AgentID)
			}
		}
	}
	if len(foreignIDs) == 0 {
		return
	}
	pubNames := rt.resolvePublicAgentNames(ctx, foreignIDs, nil)
	for _, w := range windows {
		if w == nil || len(w.ByAgent) == 0 {
			continue
		}
		for i := range w.ByAgent {
			a := &w.ByAgent[i]
			if !isForeignOwner(viewerUserID, a.OwnerUserID) {
				continue
			}
			if pn, ok := pubNames[a.AgentID]; ok && strings.TrimSpace(pn.Name) != "" {
				a.AgentHandle = pn.Name
			} else {
				a.AgentHandle = fmt.Sprintf("agent #%d", a.AgentID)
			}
		}
		sort.Slice(w.ByAgent, func(i, j int) bool {
			ti := w.ByAgent[i].Reminded + w.ByAgent[i].Blocked
			tj := w.ByAgent[j].Reminded + w.ByAgent[j].Blocked
			if ti != tj {
				return ti > tj
			}
			if w.ByAgent[i].AgentHandle != w.ByAgent[j].AgentHandle {
				return w.ByAgent[i].AgentHandle < w.ByAgent[j].AgentHandle
			}
			return w.ByAgent[i].AgentID < w.ByAgent[j].AgentID
		})
	}
}

func (rt *Router) queryHandoffsTelemetry(ctx context.Context) map[string]any {
	recent := make([]map[string]any, 0)
	out := map[string]any{
		"total":            int64(0),
		"done":             int64(0),
		"abandoned":        int64(0),
		"pending":          int64(0),
		"avg_completion_s": 0.0,
		"recent":           recent,
	}
	if rt.deps.DB == nil {
		return out
	}

	var total, done, abandoned, pending int64
	var avgSec float64
	if err := rt.deps.DB.QueryRow(ctx, `
		SELECT
			COUNT(*)::bigint,
			COUNT(*) FILTER (WHERE state = 'done')::bigint,
			COUNT(*) FILTER (WHERE state = 'abandoned')::bigint,
			COUNT(*) FILTER (WHERE state IN ('handoff_note', 'launch'))::bigint,
			COALESCE(
				AVG(EXTRACT(EPOCH FROM (done_at - requested_at)))
				FILTER (WHERE state = 'done' AND done_at IS NOT NULL),
				0
			)::double precision
		FROM handoffs
	`).Scan(&total, &done, &abandoned, &pending, &avgSec); err == nil {
		out["total"] = total
		out["done"] = done
		out["abandoned"] = abandoned
		out["pending"] = pending
		out["avg_completion_s"] = round2(avgSec)
	}

	rows, err := rt.deps.DB.Query(ctx, `
		SELECT id, session_id, agent_id, state, requester_kind, requester_handle,
		       COALESCE(end_mode, ''), COALESCE(reason, ''),
		       requested_at, deposited_at, done_at, successor_session_id
		FROM handoffs
		ORDER BY requested_at DESC, id DESC
		LIMIT $1
	`, telemetryRecentHandoffs)
	if err != nil {
		return out
	}
	defer rows.Close()

	for rows.Next() {
		var (
			id, sessionID, agentID                 int64
			state, requesterKind, requesterHandle  string
			endMode, reason                        string
			requestedAt                            time.Time
			depositedAt, doneAt                    *time.Time
			successorSessionID                     *int64
		)
		if scanErr := rows.Scan(
			&id, &sessionID, &agentID, &state, &requesterKind, &requesterHandle,
			&endMode, &reason, &requestedAt, &depositedAt, &doneAt, &successorSessionID,
		); scanErr != nil {
			continue
		}
		entry := map[string]any{
			"id":               id,
			"session_id":       sessionID,
			"agent_id":         agentID,
			"state":            state,
			"requester_kind":   requesterKind,
			"requester_handle": requesterHandle,
			"end_mode":         endMode,
			"reason":           reason,
			"requested_at":     requestedAt,
		}
		if depositedAt != nil {
			entry["deposited_at"] = depositedAt
		}
		if doneAt != nil {
			entry["done_at"] = doneAt
		}
		if successorSessionID != nil {
			entry["successor_session_id"] = *successorSessionID
		}
		recent = append(recent, entry)
	}
	out["recent"] = recent
	return out
}

func (rt *Router) queryArbitrationTelemetry(ctx context.Context) map[string]any {
	byKind := make([]map[string]any, 0)
	byTool := make([]map[string]any, 0)
	recent := make([]map[string]any, 0)
	out := map[string]any{
		"summary": map[string]any{
			"total":   int64(0),
			"by_kind": byKind,
			"by_tool": byTool,
		},
		"recent": recent,
	}
	if rt.deps.DB == nil {
		return out
	}

	var total int64
	_ = rt.deps.DB.QueryRow(ctx, `SELECT COUNT(*)::bigint FROM arbitration_audit_log`).Scan(&total)

	if rows, err := rt.deps.DB.Query(ctx, `
		SELECT kind, COUNT(*)::bigint
		FROM arbitration_audit_log
		GROUP BY kind
		ORDER BY COUNT(*) DESC, kind ASC
	`); err == nil {
		for rows.Next() {
			var kind string
			var cnt int64
			if rows.Scan(&kind, &cnt) == nil {
				byKind = append(byKind, map[string]any{"kind": kind, "count": cnt})
			}
		}
		rows.Close()
	}

	if rows, err := rt.deps.DB.Query(ctx, `
		SELECT COALESCE(chosen_tool, ''), COUNT(*)::bigint
		FROM arbitration_audit_log
		GROUP BY COALESCE(chosen_tool, '')
		ORDER BY COUNT(*) DESC, COALESCE(chosen_tool, '') ASC
	`); err == nil {
		for rows.Next() {
			var tool string
			var cnt int64
			if rows.Scan(&tool, &cnt) == nil {
				byTool = append(byTool, map[string]any{"chosen_tool": tool, "count": cnt})
			}
		}
		rows.Close()
	}

	if rows, err := rt.deps.DB.Query(ctx, `
		SELECT id, owner_user_id, kind, COALESCE(requested_level, ''), COALESCE(chosen_tool, ''),
		       COALESCE(chosen_model, ''), COALESCE(account_provider, ''), COALESCE(reason, ''),
		       quota_snapshot, created_at
		FROM arbitration_audit_log
		ORDER BY created_at DESC, id DESC
		LIMIT $1
	`, telemetryRecentArbitration); err == nil {
		for rows.Next() {
			var (
				id, ownerUserID                                   int64
				kind, reqLevel, tool, model, provider, reason     string
				rawQuota                                          []byte
				createdAt                                         time.Time
			)
			if rows.Scan(
				&id, &ownerUserID, &kind, &reqLevel, &tool,
				&model, &provider, &reason, &rawQuota, &createdAt,
			) != nil {
				continue
			}
			var quota any = map[string]any{}
			if len(rawQuota) > 0 && json.Valid(rawQuota) {
				quota = json.RawMessage(rawQuota)
			}
			recent = append(recent, map[string]any{
				"id":               id,
				"owner_user_id":    ownerUserID,
				"kind":             kind,
				"requested_level":  reqLevel,
				"chosen_tool":      tool,
				"chosen_model":     model,
				"account_provider": provider,
				"reason":           reason,
				"quota_snapshot":   quota,
				"created_at":       createdAt,
			})
		}
		rows.Close()
	}

	out["summary"] = map[string]any{
		"total":   total,
		"by_kind": byKind,
		"by_tool": byTool,
	}
	out["recent"] = recent
	return out
}

func (rt *Router) queryFeedbackTelemetry(ctx context.Context) map[string]any {
	recent := make([]agentFeedbackItem, 0)
	out := map[string]any{
		"open_count":  int64(0),
		"total_count": int64(0),
		"recent":      recent,
	}
	if rt.deps.DB == nil {
		return out
	}

	var openCount, totalCount int64
	if err := rt.deps.DB.QueryRow(ctx, `
		SELECT
			COUNT(*) FILTER (WHERE status = 'open')::bigint,
			COUNT(*)::bigint
		FROM agent_feedback
	`).Scan(&openCount, &totalCount); err == nil {
		out["open_count"] = openCount
		out["total_count"] = totalCount
	}

	rows, err := rt.deps.DB.Query(ctx, `
		SELECT id, owner_user_id, session_id, actor_handle, category, title, detail, command,
		       thread_id, status, triage_note, created_at, updated_at
		FROM agent_feedback
		ORDER BY created_at DESC, id DESC
		LIMIT $1
	`, telemetryRecentFeedback)
	if err != nil {
		return out
	}
	defer rows.Close()

	for rows.Next() {
		var item agentFeedbackItem
		if rows.Scan(
			&item.ID, &item.OwnerUserID, &item.SessionID, &item.ActorHandle,
			&item.Category, &item.Title, &item.Detail, &item.Command,
			&item.ThreadID, &item.Status, &item.TriageNote, &item.CreatedAt, &item.UpdatedAt,
		) == nil {
			recent = append(recent, item)
		}
	}
	out["recent"] = recent
	return out
}

func (rt *Router) queryTechnicalTelemetry(ctx context.Context, now time.Time) map[string]any {
	var activeSSE int64
	if rt.deps.Metrics != nil {
		activeSSE = rt.deps.Metrics.ActiveSSEStreams()
	}
	uiTelemetry24h := rt.telemetry.CountFrontSince(now.Add(-24 * time.Hour))

	var incidents24h int64
	dbOK := false
	if rt.deps.DB != nil {
		if err := rt.deps.DB.Ping(ctx); err == nil {
			dbOK = true
			_ = rt.deps.DB.QueryRow(ctx, `
				SELECT COUNT(*)::bigint
				FROM connector_incidents
				WHERE created_at >= NOW() - INTERVAL '24 hours'
			`).Scan(&incidents24h)
		}
	}

	return map[string]any{
		"active_sse_streams":      activeSSE,
		"ui_telemetry_24h":        uiTelemetry24h,
		"connector_incidents_24h": incidents24h,
		"db_ok":                   dbOK,
	}
}

// CountFrontSince returns the number of UI front-end anomaly beacons observed
// since the given cutoff timestamp.
func (c *uiTelemetryCollector) CountFrontSince(since time.Time) int64 {
	if c == nil {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	if !c.startedAt.Before(since) {
		return c.frontTotal
	}
	var count int64
	for _, ev := range c.frontRecent {
		raw, _ := ev["received_at"].(string)
		if raw == "" {
			continue
		}
		ts, err := time.Parse(time.RFC3339Nano, raw)
		if err == nil && !ts.Before(since) {
			count++
		}
	}
	return count
}
