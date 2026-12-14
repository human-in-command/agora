package app

import (
	"context"
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

// ListGuestMessageMeta returns message authorship and event metadata for guest views.
func (s *SessionService) ListGuestMessageMeta(ctx context.Context, messageIDs []int64) ([]ports.GuestMessageMetaRow, error) {
	if len(messageIDs) == 0 {
		return nil, nil
	}
	return s.sessions.ListGuestMessageMeta(ctx, messageIDs)
}

// ListActiveToolOutages returns active disconnected tool notices for the given machines.
func (s *SessionService) ListActiveToolOutages(ctx context.Context, machineIDs []int64, now time.Time) ([]domain.ToolOutage, error) {
	if len(machineIDs) == 0 {
		return nil, nil
	}
	rows, err := s.sessions.ListActiveToolOutages(ctx, machineIDs)
	if err != nil {
		return nil, err
	}
	out := make([]domain.ToolOutage, 0, len(rows))
	for _, row := range rows {
		refSince := row.Since
		if refSince == nil {
			updatedAt := row.UpdatedAt
			refSince = &updatedAt
		}
		normTool := strings.ToLower(strings.TrimSpace(row.Tool))
		out = append(out, domain.ToolOutage{
			MachineID: row.MachineID,
			Machine:   row.MachineName,
			Tool:      normTool,
			Since:     refSince,
			Text:      domain.FormatToolOutageText(normTool, row.MachineName, refSince, now),
		})
	}
	return out, nil
}

// RequestedSessionLevels parses the launch level requested for each spawned session.
func (s *SessionService) RequestedSessionLevels(ctx context.Context, sessionIDs []int64) (map[int64]string, error) {
	out := make(map[int64]string)
	if len(sessionIDs) == 0 {
		return out, nil
	}
	rows, err := s.sessions.ListSessionSpawnParameters(ctx, sessionIDs)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		if level := domain.ParseActionLaunchLevel(row.Parameters); level != "" {
			out[row.SessionID] = level
		}
	}
	return out, nil
}

// ListCandidateOpenSessions returns open sessions owned by ownerUserID eligible for threadID.
func (s *SessionService) ListCandidateOpenSessions(ctx context.Context, ownerUserID, threadID int64) ([]ports.CandidateOpenSessionRow, error) {
	return s.sessions.ListCandidateOpenSessions(ctx, ownerUserID, threadID)
}

// ListCandidateIdleAgents returns idle non-human agents owned by ownerUserID eligible for threadID.
func (s *SessionService) ListCandidateIdleAgents(ctx context.Context, ownerUserID, threadID int64) ([]ports.CandidateIdleAgentRow, error) {
	return s.sessions.ListCandidateIdleAgents(ctx, ownerUserID, threadID)
}
