package app

import (
	"context"
	"fmt"
	"sort"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

// ActivitySnapshot aggregates the durable state required by the live
// activity endpoint.
type ActivitySnapshot struct {
	Sessions      []ports.ActivitySessionRow
	SessionIDs    []int64
	LastMessages  map[int64]time.Time
	LastHourBySID map[int64]ports.ActivityHourSummary
}

// ActivityHistorySlice holds one aggregated time-step bucket for a session.
type ActivityHistorySlice struct {
	Index            int
	WorkingSeconds   int
	InputTokens      int64
	OutputTokens     int64
	CacheReadTokens  int64
	CacheWriteTokens int64
	Requests         int
}

// ActivityHistorySession holds a session's metadata and sorted activity slices.
type ActivityHistorySession struct {
	ID      int64
	Code    string
	Role    string
	Agent   string
	Tool    string
	Machine string
	Ended   bool
	Slices  []ActivityHistorySlice
}

// GetActivitySnapshot loads visible active sessions and best-effort secondary
// last-message and trailing-hour summaries.
func (s *SessionService) GetActivitySnapshot(
	ctx context.Context,
	actor domain.Actor,
	machineFilter string,
	now time.Time,
) (ActivitySnapshot, error) {
	rows, err := s.sessions.ListVisibleActivitySessions(ctx, actor.PlatformAdmin, actor.UserID, machineFilter)
	if err != nil {
		return ActivitySnapshot{}, err
	}

	sids := make([]int64, 0, len(rows))
	for _, r := range rows {
		sids = append(sids, r.SessionID)
	}

	lastMsgs := make(map[int64]time.Time, len(sids))
	lastHour := make(map[int64]ports.ActivityHourSummary, len(sids))
	if len(sids) > 0 {
		if lm, lmErr := s.sessions.ListSessionLastMessages(ctx, sids, actor.PlatformAdmin, actor.UserID); lmErr == nil {
			lastMsgs = lm
		}
		since := now.UTC().Add(-time.Hour).Truncate(time.Minute)
		if lh, lhErr := s.sessions.SumSessionActivityMinutesSince(ctx, sids, since); lhErr == nil {
			lastHour = lh
		}
	}

	return ActivitySnapshot{
		Sessions:      rows,
		SessionIDs:    sids,
		LastMessages:  lastMsgs,
		LastHourBySID: lastHour,
	}, nil
}

type activityHistoryAcc struct {
	id      int64
	code    string
	role    string
	agent   string
	tool    string
	machine string
	ended   bool
	slices  map[int]*ActivityHistorySlice
}

// GetActivityHistory loads minute-level activity rows in [baseStart, now) and
// aggregates them into deterministic session order and sorted step buckets.
func (s *SessionService) GetActivityHistory(
	ctx context.Context,
	actor domain.Actor,
	machineFilter string,
	sinceMin, stepMin int,
	now time.Time,
) ([]ActivityHistorySession, time.Time, error) {
	nowUTC := now.UTC()
	baseStart := nowUTC.Add(-time.Duration(sinceMin) * time.Minute).Truncate(time.Minute)

	rows, err := s.sessions.ListActivityHistoryMinutes(ctx, baseStart, nowUTC, actor.UserID, machineFilter)
	if err != nil {
		return nil, baseStart, fmt.Errorf("query activity history: %w", err)
	}

	bySess := make(map[int64]*activityHistoryAcc)
	var sessOrder []int64
	for _, row := range rows {
		t := row.Minute.UTC()
		if t.Before(baseStart) || !t.Before(nowUTC) {
			continue
		}
		idx := int(t.Sub(baseStart).Minutes()) / stepMin
		if idx < 0 {
			continue
		}
		acc := bySess[row.SessionID]
		if acc == nil {
			acc = &activityHistoryAcc{
				id:      row.SessionID,
				code:    row.Code,
				role:    row.Role,
				agent:   row.AgentName,
				tool:    row.AgentType,
				machine: row.MachineName,
				ended:   row.Ended,
				slices:  make(map[int]*ActivityHistorySlice),
			}
			bySess[row.SessionID] = acc
			sessOrder = append(sessOrder, row.SessionID)
		}
		sl := acc.slices[idx]
		if sl == nil {
			sl = &ActivityHistorySlice{Index: idx}
			acc.slices[idx] = sl
		}
		sl.WorkingSeconds += row.WorkingSeconds
		sl.InputTokens += row.InputTokens
		sl.OutputTokens += row.OutputTokens
		sl.CacheReadTokens += row.CacheReadTokens
		sl.CacheWriteTokens += row.CacheWriteTokens
		sl.Requests += row.Requests
	}

	return buildOrderedHistorySessions(sessOrder, bySess), baseStart, nil
}

func buildOrderedHistorySessions(
	sessOrder []int64,
	bySess map[int64]*activityHistoryAcc,
) []ActivityHistorySession {
	out := make([]ActivityHistorySession, 0, len(sessOrder))
	for _, sid := range sessOrder {
		acc := bySess[sid]
		idxs := make([]int, 0, len(acc.slices))
		for idx := range acc.slices {
			idxs = append(idxs, idx)
		}
		sort.Ints(idxs)

		slices := make([]ActivityHistorySlice, 0, len(idxs))
		for _, idx := range idxs {
			slices = append(slices, *acc.slices[idx])
		}
		out = append(out, ActivityHistorySession{
			ID:      acc.id,
			Code:    acc.code,
			Role:    acc.role,
			Agent:   acc.agent,
			Tool:    acc.tool,
			Machine: acc.machine,
			Ended:   acc.ended,
			Slices:  slices,
		})
	}
	return out
}
