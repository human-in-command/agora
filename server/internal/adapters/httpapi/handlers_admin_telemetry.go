package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/shared/apiv3"
)

const (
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

func feedbackRowToJSON(row ports.AgentFeedbackRow) agentFeedbackItem {
	return agentFeedbackItem{
		ID:          row.ID,
		OwnerUserID: row.OwnerUserID,
		SessionID:   row.SessionID,
		ActorHandle: row.ActorHandle,
		Category:    row.Category,
		Title:       row.Title,
		Detail:      row.Detail,
		Command:     row.Command,
		ThreadID:    row.ThreadID,
		Status:      row.Status,
		TriageNote:  row.TriageNote,
		CreatedAt:   row.CreatedAt,
		UpdatedAt:   row.UpdatedAt,
	}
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
		return domain.Actor{}, domain.Unauthorized(apiv3.CodeMissingToken, "Authentication is required for this endpoint.", "Sign in as a platform administrator and retry.")
	}
	if !actor.PlatformAdmin {
		return domain.Actor{}, domain.Forbidden(apiv3.CodeNotPlatformAdmin, "This endpoint is restricted to platform administrators.", "Sign in as a platform administrator.")
	}
	return actor, nil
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
		WriteError(w, r, rt.deps.Logger, domain.Unauthorized(apiv3.CodeMissingToken, "Authentication is required to submit feedback.", "Authenticate with a session, machine, or operator credential and retry."))
		return
	}
	if rt.deps.Auth == nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("auth service is not configured"))
		return
	}
	var req createFeedbackRequest
	if err := DecodeJSON(w, r, &req, 64<<10); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var ownerUserID, sessionID *int64
	if actor.UserID > 0 {
		uid := actor.UserID
		ownerUserID = &uid
	}
	if actor.SessionID > 0 {
		sid := actor.SessionID
		sessionID = &sid
	}
	row, err := rt.deps.Auth.CreateAgentFeedback(r.Context(), app.CreateAgentFeedbackInput{
		OwnerUserID: ownerUserID, SessionID: sessionID, ActorHandle: actorFeedbackHandle(actor),
		Category: req.Category, Title: req.Title, Detail: req.Detail, Command: req.Command, ThreadID: req.ThreadID,
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusCreated, feedbackRowToJSON(row))
}

func (rt *Router) handleAdminListFeedback(w http.ResponseWriter, r *http.Request) {
	if _, err := rt.requirePlatformAdmin(r); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if rt.deps.Auth == nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("auth service is not configured"))
		return
	}
	rows, err := rt.deps.Auth.ListAgentFeedback(r.Context(), r.URL.Query().Get("status"), r.URL.Query().Get("limit"))
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	items := make([]agentFeedbackItem, 0, len(rows))
	for _, row := range rows {
		items = append(items, feedbackRowToJSON(row))
	}
	WriteJSON(w, http.StatusOK, adminFeedbackListJSON{Items: items, Count: len(items)})
}

func (rt *Router) handleAdminPatchFeedback(w http.ResponseWriter, r *http.Request) {
	if _, err := rt.requirePlatformAdmin(r); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if rt.deps.Auth == nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("auth service is not configured"))
		return
	}
	id, err := strconv.ParseInt(strings.TrimSpace(r.PathValue("id")), 10, 64)
	if err != nil || id <= 0 {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "Path parameter 'id' must be a positive integer.", "Pass a valid feedback ID."))
		return
	}
	var req patchFeedbackRequest
	if err := DecodeJSON(w, r, &req, 32<<10); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	row, err := rt.deps.Auth.UpdateAgentFeedback(r.Context(), app.UpdateAgentFeedbackInput{ID: id, Status: req.Status, TriageNote: req.TriageNote})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, feedbackRowToJSON(row))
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

	WriteJSON(w, http.StatusOK, adminTelemetryJSON{
		ServerTime:  now.Format(time.RFC3339Nano),
		Endpoints:   endpoints,
		Handoffs:    handoffs,
		Arbitration: arbitration,
		Feedback:    feedback,
		Technical:   technical,
		Conduct:     conduct,
		Commands:    commands,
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

func (rt *Router) queryHandoffsTelemetry(ctx context.Context) handoffsTelemetryJSON {
	recent := make([]handoffRecentJSON, 0)
	out := handoffsTelemetryJSON{
		Total:          int64(0),
		Done:           int64(0),
		Abandoned:      int64(0),
		Pending:        int64(0),
		AvgCompletionS: 0.0,
		Recent:         recent,
	}
	if rt.deps.Auth == nil {
		return out
	}
	data := rt.deps.Auth.GetHandoffsTelemetry(ctx, telemetryRecentHandoffs)
	out.Total = data.Total
	out.Done = data.Done
	out.Abandoned = data.Abandoned
	out.Pending = data.Pending
	out.AvgCompletionS = data.AvgCompletionS
	for _, row := range data.Recent {
		recent = append(recent, handoffRecentJSON{
			ID:                 row.ID,
			SessionID:          row.SessionID,
			AgentID:            row.AgentID,
			State:              row.State,
			RequesterKind:      row.RequesterKind,
			RequesterHandle:    row.RequesterHandle,
			EndMode:            row.EndMode,
			Reason:             row.Reason,
			RequestedAt:        row.RequestedAt,
			DepositedAt:        row.DepositedAt,
			DoneAt:             row.DoneAt,
			SuccessorSessionID: row.SuccessorSessionID,
		})
	}
	out.Recent = recent
	return out
}
func (rt *Router) queryArbitrationTelemetry(ctx context.Context) arbitrationTelemetryJSON {
	byKind := make([]arbitrationKindCountJSON, 0)
	byTool := make([]arbitrationToolCountJSON, 0)
	recent := make([]arbitrationRecentJSON, 0)
	out := arbitrationTelemetryJSON{
		Summary: arbitrationSummaryJSON{
			Total:  int64(0),
			ByKind: byKind,
			ByTool: byTool,
		},
		Recent: recent,
	}
	if rt.deps.Auth == nil {
		return out
	}

	data := rt.deps.Auth.GetArbitrationTelemetry(ctx, telemetryRecentArbitration)
	for _, k := range data.ByKind {
		byKind = append(byKind, arbitrationKindCountJSON{Kind: k.Key, Count: k.Count})
	}
	for _, tl := range data.ByTool {
		byTool = append(byTool, arbitrationToolCountJSON{ChosenTool: tl.Key, Count: tl.Count})
	}
	for _, row := range data.Recent {
		var quota any
		if len(row.RawQuota) > 0 && json.Valid(row.RawQuota) {
			quota = json.RawMessage(row.RawQuota)
		} else {
			quota = struct{}{}
		}
		recent = append(recent, arbitrationRecentJSON{
			ID:              row.ID,
			OwnerUserID:     row.OwnerUserID,
			Kind:            row.Kind,
			RequestedLevel:  row.RequestedLevel,
			ChosenTool:      row.ChosenTool,
			ChosenModel:     row.ChosenModel,
			AccountProvider: row.AccountProvider,
			Reason:          row.Reason,
			QuotaSnapshot:   quota,
			CreatedAt:       row.CreatedAt,
		})
	}

	out.Summary = arbitrationSummaryJSON{
		Total:  data.Total,
		ByKind: byKind,
		ByTool: byTool,
	}
	out.Recent = recent
	return out
}
func (rt *Router) queryFeedbackTelemetry(ctx context.Context) feedbackTelemetryJSON {
	recent := make([]agentFeedbackItem, 0)
	out := feedbackTelemetryJSON{
		OpenCount:  int64(0),
		TotalCount: int64(0),
		Recent:     recent,
	}
	if rt.deps.Auth == nil {
		return out
	}

	data := rt.deps.Auth.GetFeedbackTelemetry(ctx, telemetryRecentFeedback)
	for _, row := range data.Recent {
		recent = append(recent, feedbackRowToJSON(row))
	}
	out.OpenCount = data.OpenCount
	out.TotalCount = data.TotalCount
	out.Recent = recent
	return out
}
func (rt *Router) queryTechnicalTelemetry(ctx context.Context, now time.Time) technicalTelemetryJSON {
	var activeSSE int64
	if rt.deps.Metrics != nil {
		activeSSE = rt.deps.Metrics.ActiveSSEStreams()
	}
	uiTelemetry24h := rt.telemetry.CountFrontSince(now.Add(-24 * time.Hour))

	var dbOK bool
	var incidents24h int64
	if rt.deps.Auth != nil {
		dbOK, incidents24h = rt.deps.Auth.GetTechnicalDBTelemetry(ctx)
	}

	return technicalTelemetryJSON{
		ActiveSSEStreams:      activeSSE,
		UITelemetry24h:        uiTelemetry24h,
		ConnectorIncidents24h: incidents24h,
		DBOK:                  dbOK,
	}
}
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
