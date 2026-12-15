package app

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

// SessionLaunchMeta holds the parsed launcher handle, origin thread ID, and
// raw launch parameters from a session's spawn action.
type SessionLaunchMeta struct {
	Launcher      string
	ThreadID      *int64
	ParametersRaw []byte
}

// UIUsageSnapshot aggregates the durable state required by the UI usage
// endpoint for a [since, until) range.
type UIUsageSnapshot struct {
	RepoSlots      map[string]int
	Sessions       []ports.UsageSessionRow
	SessionIDs     []int64
	Launches       map[int64]SessionLaunchMeta
	ThreadSubjects map[int64]string
	Samples        map[int64][]domain.UsageMinuteSample
	CacheMinutes   map[int64][]domain.UsageCacheMinute
	MessageCounts  map[int64]ports.SessionMessageCounts
	QuotaHistory   []domain.QuotaHistorySample
	MeasuredSince  *time.Time
}

// GetUIUsageSnapshot loads repository colors, usage sessions, spawn metadata,
// origin thread subjects, minute-bucketed usage samples, non-system message
// counts, and quota_history readings using best-effort reads.
func (s *SessionService) GetUIUsageSnapshot(
	ctx context.Context,
	ownerUserID int64,
	since, until time.Time,
	win domain.UsageWindow,
) (UIUsageSnapshot, error) {
	snap := UIUsageSnapshot{
		RepoSlots:      make(map[string]int),
		Launches:       make(map[int64]SessionLaunchMeta),
		ThreadSubjects: make(map[int64]string),
		Samples:        make(map[int64][]domain.UsageMinuteSample),
		CacheMinutes:   make(map[int64][]domain.UsageCacheMinute),
		MessageCounts:  make(map[int64]ports.SessionMessageCounts),
	}

	if rc, err := s.sessions.ListOwnerRepoColors(ctx, ownerUserID); err == nil && rc != nil {
		snap.RepoSlots = rc
	}

	if rows, err := s.sessions.ListUsageSessions(ctx, ownerUserID, since, until); err == nil {
		snap.Sessions = rows
		snap.SessionIDs = make([]int64, 0, len(rows))
		for _, r := range rows {
			snap.SessionIDs = append(snap.SessionIDs, r.ID)
		}
	}

	if len(snap.SessionIDs) > 0 {
		if actions, err := s.sessions.ListSessionSpawnActions(ctx, snap.SessionIDs); err == nil {
			var tids []int64
			snap.Launches, tids = parseUsageSpawnLaunches(actions)
			if len(tids) > 0 {
				if subjs, err := s.sessions.ListThreadSubjectsByIDs(ctx, tids); err == nil && subjs != nil {
					snap.ThreadSubjects = subjs
				}
			}
		}
		if msgs, err := s.sessions.ListSessionMessageCounts(ctx, snap.SessionIDs, since, until); err == nil && msgs != nil {
			snap.MessageCounts = msgs
		}
		if samples, err := s.sessions.ListUsageMinuteSamples(ctx, snap.SessionIDs, since, until, win.Step.Seconds(), int64(win.Bars()-1)); err == nil && samples != nil {
			snap.Samples = samples
		}
		if cacheMinutes, err := s.sessions.ListUsageCacheMinutes(ctx, snap.SessionIDs, since, until); err == nil && cacheMinutes != nil {
			snap.CacheMinutes = cacheMinutes
		}
	}

	if oldest, err := s.sessions.GetOldestActivityMinute(ctx); err == nil {
		snap.MeasuredSince = oldest
	}

	if qh, err := s.sessions.ListOwnerQuotaHistoryInRange(ctx, ownerUserID, since, until); err == nil {
		snap.QuotaHistory = qh
	}

	return snap, nil
}

// GetOldestActivityMinute returns the earliest recorded activity minute (nil when empty).
func (s *SessionService) GetOldestActivityMinute(ctx context.Context) *time.Time {
	oldest, err := s.sessions.GetOldestActivityMinute(ctx)
	if err != nil {
		return nil
	}
	return oldest
}

// GetOwnerAccountUsageSummary loads trailing 24h and 7d real observed token
// usage per tool account and provider for the Subscriptions screen and ribbon.
func (s *SessionService) GetOwnerAccountUsageSummary(
	ctx context.Context,
	ownerUserID int64,
	now time.Time,
) ports.OwnerAccountUsageSummary {
	sum, err := s.sessions.ListOwnerAccountUsageSummary(ctx, ownerUserID, now)
	if err != nil {
		return ports.OwnerAccountUsageSummary{
			ByAccount:  make(map[int64]ports.AccountUsageSummary),
			ByProvider: make(map[string]ports.AccountUsageSummary),
		}
	}
	return sum
}

func parseUsageSpawnLaunches(actions []ports.SessionSpawnActionRow) (map[int64]SessionLaunchMeta, []int64) {
	launches := make(map[int64]SessionLaunchMeta)
	tidSet := make(map[int64]struct{})
	for _, a := range actions {
		var res struct {
			SessionID int64 `json:"session_id"`
		}
		if json.Unmarshal(a.ResultRaw, &res) != nil || res.SessionID <= 0 {
			continue
		}
		launcher := a.RequesterHandle
		if idx := strings.IndexByte(launcher, '@'); idx > 0 {
			launcher = launcher[:idx]
		}
		if launcher == "" {
			launcher = "?"
		}
		launches[res.SessionID] = SessionLaunchMeta{
			Launcher:      launcher,
			ThreadID:      a.OriginThreadID,
			ParametersRaw: a.ParametersRaw,
		}
		if a.OriginThreadID != nil && *a.OriginThreadID > 0 {
			tidSet[*a.OriginThreadID] = struct{}{}
		}
	}
	if len(tidSet) == 0 {
		return launches, nil
	}
	tids := make([]int64, 0, len(tidSet))
	for tid := range tidSet {
		tids = append(tids, tid)
	}
	return launches, tids
}
