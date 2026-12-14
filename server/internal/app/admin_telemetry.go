package app

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/shared/apiv3"
)

const (
	feedbackMaxTitleRunes      = 200
	feedbackMaxDetailRunes     = 4000
	feedbackMaxCommandRunes    = 120
	feedbackMaxTriageNoteRunes = 1000
	feedbackDefaultListLimit   = 50
	feedbackMaxListLimit       = 200
)

// CreateAgentFeedbackInput holds the caller-supplied fields for submitting a
// new agent_feedback entry.
type CreateAgentFeedbackInput struct {
	OwnerUserID *int64
	SessionID   *int64
	ActorHandle string
	Category    string
	Title       string
	Detail      string
	Command     string
	ThreadID    *int64
}

// UpdateAgentFeedbackInput holds the fields for triaging an existing
// agent_feedback entry.
type UpdateAgentFeedbackInput struct {
	ID         int64
	Status     *string
	TriageNote *string
}

// AdminConsoleOverview holds the aggregated system, user, organization, and
// machine metadata for the platform admin console overview.
type AdminConsoleOverview struct {
	System        ports.AdminConsoleSystemStatsRow
	Users         []ports.AdminConsoleUserRow
	Organizations []ports.AdminConsoleOrgRow
	Machines      []ports.AdminConsoleMachineRow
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

func invalidField(msg, action string) error {
	return domain.InvalidInput(apiv3.CodeInvalidField, msg, action)
}

// CreateAgentFeedback validates and persists a new agent_feedback entry.
func (s *AuthService) CreateAgentFeedback(ctx context.Context, in CreateAgentFeedbackInput) (ports.AgentFeedbackRow, error) {
	category := strings.ToLower(strings.TrimSpace(in.Category))
	if !isValidFeedbackCategory(category) {
		return ports.AgentFeedbackRow{}, invalidField("Field 'category' must be one of: bug, friction, missing, ux, other.", "Pass a supported category value.")
	}
	title := strings.TrimSpace(in.Title)
	if title == "" {
		return ports.AgentFeedbackRow{}, invalidField("Field 'title' is required and cannot be empty.", "Provide a concise non-empty title.")
	}
	if utf8.RuneCountInString(title) > feedbackMaxTitleRunes {
		return ports.AgentFeedbackRow{}, invalidField(fmt.Sprintf("Field 'title' exceeds the %d-character limit.", feedbackMaxTitleRunes), "Shorten the title and place extra context in 'detail'.")
	}
	detail := strings.TrimSpace(in.Detail)
	if utf8.RuneCountInString(detail) > feedbackMaxDetailRunes {
		return ports.AgentFeedbackRow{}, invalidField(fmt.Sprintf("Field 'detail' exceeds the %d-character limit.", feedbackMaxDetailRunes), "Shorten the detail text and retry.")
	}
	command := strings.TrimSpace(in.Command)
	if utf8.RuneCountInString(command) > feedbackMaxCommandRunes {
		return ports.AgentFeedbackRow{}, invalidField(fmt.Sprintf("Field 'command' exceeds the %d-character limit.", feedbackMaxCommandRunes), "Provide only the short command name or invocation.")
	}
	if in.ThreadID != nil && *in.ThreadID <= 0 {
		return ports.AgentFeedbackRow{}, invalidField("Field 'thread_id' must be a positive integer when provided.", "Pass a valid thread_id or omit the field.")
	}
	return s.auth.CreateAgentFeedback(ctx, ports.CreateAgentFeedbackParams{
		OwnerUserID: in.OwnerUserID, SessionID: in.SessionID, ActorHandle: in.ActorHandle,
		Category: category, Title: title, Detail: detail, Command: command, ThreadID: in.ThreadID,
	})
}

// ListAgentFeedback validates filter/limit parameters and lists feedback rows.
func (s *AuthService) ListAgentFeedback(ctx context.Context, statusFilter, rawLimit string) ([]ports.AgentFeedbackRow, error) {
	status := strings.ToLower(strings.TrimSpace(statusFilter))
	if status != "" && !isValidFeedbackStatus(status) {
		return nil, invalidField("Query parameter 'status' must be one of: open, triaged, resolved, wontfix.", "Pass a valid status filter or omit it.")
	}
	limit := feedbackDefaultListLimit
	if trimmed := strings.TrimSpace(rawLimit); trimmed != "" {
		parsed, err := strconv.Atoi(trimmed)
		if err != nil || parsed <= 0 {
			return nil, invalidField("Query parameter 'limit' must be a positive integer.", "Pass a limit between 1 and 200.")
		}
		if parsed > feedbackMaxListLimit {
			parsed = feedbackMaxListLimit
		}
		limit = parsed
	}
	return s.auth.ListAgentFeedback(ctx, status, limit)
}

// UpdateAgentFeedback validates and applies status/triage_note updates to a
// feedback entry, returning 404 when the entry does not exist.
func (s *AuthService) UpdateAgentFeedback(ctx context.Context, in UpdateAgentFeedbackInput) (ports.AgentFeedbackRow, error) {
	if in.ID <= 0 {
		return ports.AgentFeedbackRow{}, invalidField("Path parameter 'id' must be a positive integer.", "Pass a valid feedback ID.")
	}
	if in.Status == nil && in.TriageNote == nil {
		return ports.AgentFeedbackRow{}, invalidField("At least one of 'status' or 'triage_note' must be provided.", "Send status and/or triage_note in the JSON body.")
	}
	var nextStatus *string
	if in.Status != nil {
		st := strings.ToLower(strings.TrimSpace(*in.Status))
		if !isValidFeedbackStatus(st) {
			return ports.AgentFeedbackRow{}, invalidField("Field 'status' must be one of: open, triaged, resolved, wontfix.", "Pass a valid status value.")
		}
		nextStatus = &st
	}
	var nextNote *string
	if in.TriageNote != nil {
		note := strings.TrimSpace(*in.TriageNote)
		if utf8.RuneCountInString(note) > feedbackMaxTriageNoteRunes {
			return ports.AgentFeedbackRow{}, invalidField(fmt.Sprintf("Field 'triage_note' exceeds the %d-character limit.", feedbackMaxTriageNoteRunes), "Shorten the triage note and retry.")
		}
		nextNote = &note
	}
	row, err := s.auth.UpdateAgentFeedback(ctx, in.ID, nextStatus, nextNote)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return ports.AgentFeedbackRow{}, domain.NotFound(apiv3.CodeNotFound, "Feedback entry not found.", "Verify the feedback ID and retry.")
		}
		return ports.AgentFeedbackRow{}, err
	}
	return row, nil
}

// GetHandoffsTelemetry returns aggregate handoff metrics with graceful
// zero-value defaults on repository failure.
func (s *AuthService) GetHandoffsTelemetry(ctx context.Context, recentLimit int) ports.AdminHandoffsTelemetryRow {
	empty := ports.AdminHandoffsTelemetryRow{
		Recent: make([]ports.AdminHandoffRecentRow, 0),
	}
	if s.auth == nil {
		return empty
	}
	row, err := s.auth.GetHandoffsTelemetry(ctx, recentLimit)
	if err != nil {
		return empty
	}
	if row.Recent == nil {
		row.Recent = make([]ports.AdminHandoffRecentRow, 0)
	}
	row.AvgCompletionS = round2(row.AvgCompletionS)
	return row
}

// GetArbitrationTelemetry returns arbitration summary metrics with graceful
// zero-value defaults on repository failure.
func (s *AuthService) GetArbitrationTelemetry(ctx context.Context, recentLimit int) ports.AdminArbitrationTelemetryRow {
	empty := ports.AdminArbitrationTelemetryRow{
		ByKind: make([]ports.AdminArbitrationCountRow, 0),
		ByTool: make([]ports.AdminArbitrationCountRow, 0),
		Recent: make([]ports.AdminArbitrationRecentRow, 0),
	}
	if s.auth == nil {
		return empty
	}
	row, err := s.auth.GetArbitrationTelemetry(ctx, recentLimit)
	if err != nil {
		return empty
	}
	if row.ByKind == nil {
		row.ByKind = make([]ports.AdminArbitrationCountRow, 0)
	}
	if row.ByTool == nil {
		row.ByTool = make([]ports.AdminArbitrationCountRow, 0)
	}
	if row.Recent == nil {
		row.Recent = make([]ports.AdminArbitrationRecentRow, 0)
	}
	return row
}

// GetFeedbackTelemetry returns feedback summary metrics with graceful
// zero-value defaults on repository failure.
func (s *AuthService) GetFeedbackTelemetry(ctx context.Context, recentLimit int) ports.AdminFeedbackTelemetryRow {
	empty := ports.AdminFeedbackTelemetryRow{
		Recent: make([]ports.AgentFeedbackRow, 0),
	}
	if s.auth == nil {
		return empty
	}
	row, err := s.auth.GetFeedbackTelemetry(ctx, recentLimit)
	if err != nil {
		return empty
	}
	if row.Recent == nil {
		row.Recent = make([]ports.AgentFeedbackRow, 0)
	}
	return row
}

// GetTechnicalDBTelemetry returns database reachability and 24-hour connector
// incident count.
func (s *AuthService) GetTechnicalDBTelemetry(ctx context.Context) (bool, int64) {
	if s.auth == nil {
		return false, 0
	}
	return s.auth.GetTechnicalDBTelemetry(ctx)
}

// GetAdminConsoleOverview gathers best-effort platform overview data for the
// admin console, returning non-nil empty slices if any query fails.
func (s *AuthService) GetAdminConsoleOverview(ctx context.Context, now, pulseCutoff time.Time) AdminConsoleOverview {
	out := AdminConsoleOverview{
		Users:         make([]ports.AdminConsoleUserRow, 0),
		Organizations: make([]ports.AdminConsoleOrgRow, 0),
		Machines:      make([]ports.AdminConsoleMachineRow, 0),
	}
	if s.auth == nil {
		return out
	}
	out.System = s.auth.GetAdminConsoleSystemStats(ctx, now)
	if users, err := s.auth.ListAdminConsoleUsers(ctx); err == nil && users != nil {
		out.Users = users
	}
	if orgs, err := s.auth.ListAdminConsoleOrganizations(ctx); err == nil && orgs != nil {
		out.Organizations = orgs
	}
	if machines, err := s.auth.ListAdminConsoleMachines(ctx, pulseCutoff); err == nil && machines != nil {
		out.Machines = machines
	}
	return out
}
