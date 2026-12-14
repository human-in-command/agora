package app

import (
	"context"
	"encoding/json"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

// UISessionsActionRef describes an open session action (compaction, end, or effort).
type UISessionsActionRef struct {
	ID          int64
	State       string
	RequestedAt time.Time
	Level       string
}

// UISessionsTakeoverRef describes the predecessor session for a handoff successor.
type UISessionsTakeoverRef struct {
	ID   int64
	Code string
	Name string
}

// UISessionsSnapshot aggregates durable sessions and best-effort secondary
// metadata needed by the UI sessions list endpoint.
type UISessionsSnapshot struct {
	Sessions              []ports.UISessionListRow
	SessionIDs            []int64
	MachineIDs            []int64
	PartsByAgent          map[int64][]ports.AgentThreadParticipationRow
	LastMsgBySession      map[int64]time.Time
	CompactionBySess      map[int64]UISessionsActionRef
	RequestedEndBySess    map[int64]UISessionsActionRef
	RequestedEffortBySess map[int64]UISessionsActionRef
	TakeoverOfBySess      map[int64]UISessionsTakeoverRef
	SpawnedByAgora        map[int64]bool
}

// GetUISessionsSnapshot loads visible sessions for ownerUserID and batch-loads
// thread participations, last messages, open actions, and takeover/spawn lineage.
func (s *SessionService) GetUISessionsSnapshot(ctx context.Context, ownerUserID int64) (UISessionsSnapshot, error) {
	rows, err := s.sessions.ListUISessions(ctx, ownerUserID)
	if err != nil {
		return UISessionsSnapshot{}, err
	}
	snap := UISessionsSnapshot{
		Sessions:              rows,
		PartsByAgent:          make(map[int64][]ports.AgentThreadParticipationRow),
		LastMsgBySession:      make(map[int64]time.Time),
		CompactionBySess:      make(map[int64]UISessionsActionRef),
		RequestedEndBySess:    make(map[int64]UISessionsActionRef),
		RequestedEffortBySess: make(map[int64]UISessionsActionRef),
		TakeoverOfBySess:      make(map[int64]UISessionsTakeoverRef),
		SpawnedByAgora:        make(map[int64]bool),
	}
	if len(rows) == 0 {
		return snap, nil
	}

	sessionIDs, machineIDs, agentIDs := collectUISessionsIDs(rows)
	snap.SessionIDs = sessionIDs
	snap.MachineIDs = machineIDs

	if len(agentIDs) > 0 {
		if parts, err := s.sessions.ListAgentThreadParticipations(ctx, agentIDs); err == nil {
			for _, pr := range parts {
				snap.PartsByAgent[pr.AgentID] = append(snap.PartsByAgent[pr.AgentID], pr)
			}
		}
	}
	if lastMsgs, err := s.sessions.ListUISessionLastMessages(ctx, sessionIDs); err == nil && lastMsgs != nil {
		snap.LastMsgBySession = lastMsgs
	}
	if actions, err := s.sessions.ListOpenSessionActions(ctx, sessionIDs); err == nil {
		applyOpenSessionActions(&snap, actions)
	}
	if takeovers, err := s.sessions.ListSessionTakeoverSources(ctx, sessionIDs); err == nil {
		applySessionTakeovers(&snap, takeovers)
	}
	if spawned, err := s.sessions.ListSpawnedSessionIDs(ctx, sessionIDs); err == nil {
		for sid, ok := range spawned {
			if ok {
				snap.SpawnedByAgora[sid] = true
			}
		}
	}
	return snap, nil
}

func collectUISessionsIDs(rows []ports.UISessionListRow) ([]int64, []int64, []int64) {
	sessionIDs := make([]int64, 0, len(rows))
	machineIDs := make([]int64, 0, len(rows))
	agentIDs := make([]int64, 0, len(rows))
	seenMachines := make(map[int64]struct{}, len(rows))
	seenAgents := make(map[int64]struct{}, len(rows))
	for _, sr := range rows {
		sessionIDs = append(sessionIDs, sr.ID)
		if _, ok := seenMachines[sr.MachineID]; !ok {
			seenMachines[sr.MachineID] = struct{}{}
			machineIDs = append(machineIDs, sr.MachineID)
		}
		if _, ok := seenAgents[sr.AgentID]; !ok {
			seenAgents[sr.AgentID] = struct{}{}
			agentIDs = append(agentIDs, sr.AgentID)
		}
	}
	return sessionIDs, machineIDs, agentIDs
}

func applyOpenSessionActions(snap *UISessionsSnapshot, actions []ports.SessionOpenActionRow) {
	for _, a := range actions {
		ref := UISessionsActionRef{
			ID:          a.ID,
			State:       a.State,
			RequestedAt: a.RequestedAt,
		}
		switch a.Type {
		case "compact", "compacter":
			if _, exists := snap.CompactionBySess[a.TargetSessionID]; !exists {
				snap.CompactionBySess[a.TargetSessionID] = ref
			}
		case "end", "terminer":
			if _, exists := snap.RequestedEndBySess[a.TargetSessionID]; !exists {
				snap.RequestedEndBySess[a.TargetSessionID] = ref
			}
		case domain.ActionTypeSessionEffortSet, "effort":
			if _, exists := snap.RequestedEffortBySess[a.TargetSessionID]; !exists {
				ref.Level = extractActionEffortLevel(a.Parameters)
				snap.RequestedEffortBySess[a.TargetSessionID] = ref
			}
		}
	}
}

func extractActionEffortLevel(raw []byte) string {
	if len(raw) == 0 {
		return ""
	}
	var pMap map[string]any
	if json.Unmarshal(raw, &pMap) != nil {
		return ""
	}
	for _, key := range []string{"reasoning", "level", "effort"} {
		if lvl, ok := pMap[key].(string); ok && lvl != "" {
			return lvl
		}
	}
	return ""
}

func applySessionTakeovers(snap *UISessionsSnapshot, takeovers []ports.SessionTakeoverRow) {
	for _, tr := range takeovers {
		snap.SpawnedByAgora[tr.SuccessorSessionID] = true
		if _, exists := snap.TakeoverOfBySess[tr.SuccessorSessionID]; !exists {
			snap.TakeoverOfBySess[tr.SuccessorSessionID] = UISessionsTakeoverRef{
				ID:   tr.PrevID,
				Code: tr.PrevCode,
				Name: tr.PrevName,
			}
		}
	}
}
