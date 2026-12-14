package app

import (
	"context"

	"agora/server/internal/ports"
)

// PulseSnapshot aggregates the durable agent, thread-link, ended-session, and
// open-session rows required by the pulse endpoint.
type PulseSnapshot struct {
	Agents              []ports.PulseAgentRow
	MachineIDs          []int64
	ThreadPairs         []ports.PulseAgentThreadPair
	ThreadIDs           []int64
	EndedPairs          []ports.PulseAgentSessionPair
	EndedSessionIDs     []int64
	OpenSessionsByAgent map[int64][]ports.PulseOpenSessionRow
	AllOpenSessionIDs   []int64
}

// GetPulseSnapshot loads visible agents and batch-loads their thread links,
// ended sessions, and open sessions using best-effort secondary reads matching
// the legacy pulse handler.
func (s *SessionService) GetPulseSnapshot(ctx context.Context, platformAdmin bool, userID int64) (PulseSnapshot, error) {
	agents, err := s.sessions.ListPulseAgents(ctx, platformAdmin, userID)
	if err != nil {
		return PulseSnapshot{}, err
	}
	snap := PulseSnapshot{
		Agents:              agents,
		OpenSessionsByAgent: make(map[int64][]ports.PulseOpenSessionRow),
	}
	if len(agents) == 0 {
		return snap, nil
	}

	agentIDs, machineIDs := collectPulseAgentAndMachineIDs(agents)
	snap.MachineIDs = machineIDs

	if pairs, err := s.sessions.ListPulseAgentThreadPairs(ctx, agentIDs, platformAdmin, userID); err == nil && len(pairs) > 0 {
		snap.ThreadPairs = pairs
		snap.ThreadIDs = make([]int64, 0, len(pairs))
		for _, p := range pairs {
			snap.ThreadIDs = append(snap.ThreadIDs, p.ThreadID)
		}
	}

	if pairs, err := s.sessions.ListPulseEndedSessionPairs(ctx, agentIDs, platformAdmin, userID); err == nil && len(pairs) > 0 {
		snap.EndedPairs = pairs
		snap.EndedSessionIDs = make([]int64, 0, len(pairs))
		for _, p := range pairs {
			snap.EndedSessionIDs = append(snap.EndedSessionIDs, p.SessionID)
		}
	}

	if openRows, err := s.sessions.ListPulseOpenSessions(ctx, agentIDs, platformAdmin, userID); err == nil && len(openRows) > 0 {
		snap.AllOpenSessionIDs = make([]int64, 0, len(openRows))
		for _, row := range openRows {
			snap.OpenSessionsByAgent[row.AgentID] = append(snap.OpenSessionsByAgent[row.AgentID], row)
			snap.AllOpenSessionIDs = append(snap.AllOpenSessionIDs, row.SessionID)
		}
	}

	return snap, nil
}

func collectPulseAgentAndMachineIDs(agents []ports.PulseAgentRow) ([]int64, []int64) {
	agentIDs := make([]int64, 0, len(agents))
	machineIDs := make([]int64, 0, len(agents))
	seenMachines := make(map[int64]struct{}, len(agents))
	for _, a := range agents {
		agentIDs = append(agentIDs, a.ID)
		if a.MachineID > 0 {
			if _, ok := seenMachines[a.MachineID]; !ok {
				seenMachines[a.MachineID] = struct{}{}
				machineIDs = append(machineIDs, a.MachineID)
			}
		}
	}
	return agentIDs, machineIDs
}
