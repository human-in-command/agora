package httpapi

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/shared/apiv3"
)

func (rt *Router) handleActivityParity(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	contextMode, err := rt.contextModeParam(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	now := rt.deps.Clock.Now().UTC()
	machineFilter := strings.TrimSpace(r.URL.Query().Get("machine"))
	byMachine := make(map[string][]map[string]any)
	machOrder := make([]string, 0)

	if rt.deps.DB != nil && rt.deps.Sessions != nil {
		if snap, err := rt.deps.Sessions.GetActivitySnapshot(r.Context(), actor, machineFilter, now); err == nil {
			var presences map[int64]ports.SessionPresence
			if rt.deps.Orchestration != nil && len(snap.SessionIDs) > 0 {
				presences = rt.deps.Orchestration.GetSessionPresences(r.Context(), snap.SessionIDs)
			}
			sessSpaces := rt.loadSessionSpaces(r.Context(), actor.UserID, snap.SessionIDs)

			for _, ar := range snap.Sessions {
				// Space filter: sessions outside the selected space are absent.
				if !domain.SpaceSetVisible(sessSpaces[ar.SessionID], contextMode) {
					continue
				}
				isOwned := ar.OwnerUserID == actor.UserID
				machKey := ar.MachineName
				if !isOwned {
					machKey = ""
				}
				if _, ok := byMachine[machKey]; !ok {
					machOrder = append(machOrder, machKey)
				}
				entry := buildActivitySessionEntry(now, ar, isOwned, sessSpaces[ar.SessionID], presences, snap.LastMessages, snap.LastHourBySID)
				byMachine[machKey] = append(byMachine[machKey], entry)
			}
		}
	}

	machinesOut := make([]map[string]any, 0, len(machOrder))
	for _, mach := range machOrder {
		machinesOut = append(machinesOut, map[string]any{
			"machine":  mach,
			"sessions": byMachine[mach],
		})
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"now":             now.Format(time.RFC3339Nano),
		"machines":        machinesOut,
		"working_threads": rt.visibleWorkingThreadsJSON(r.Context(), actor),
	})
}

func buildActivitySessionEntry(
	now time.Time,
	ar ports.ActivitySessionRow,
	isOwned bool,
	spaces domain.SpaceSet,
	presences map[int64]ports.SessionPresence,
	lastMessages map[int64]time.Time,
	hourMap map[int64]ports.ActivityHourSummary,
) map[string]any {
	repoVal := ar.Repo
	if !isOwned {
		repoVal = ""
	}
	var presPtr *ports.SessionPresence
	if p, ok := presences[ar.SessionID]; ok {
		cp := p
		presPtr = &cp
	}
	actObj, inTurn := buildSessionActivityView(now, nil, presPtr, ar.CapabilitiesRaw)

	var lastMsgPtr *time.Time
	if ts, ok := lastMessages[ar.SessionID]; ok {
		t := ts
		lastMsgPtr = &t
	}

	entry := map[string]any{
		"id":              ar.SessionID,
		"code":            ar.Code,
		"role":            nullableString(ar.Role),
		"agent":           ar.AgentName,
		"tool":            ar.AgentType,
		"repo":            repoVal,
		"spaces":          nonNilStrings(spaces.Keys),
		"all_spaces":      spaces.AllSpaces,
		"activity":        actObj,
		"tokens":          buildActivityTokensJSON(ar, isOwned),
		"in_turn":         inTurn,
		"last_message_at": nullableTime(lastMsgPtr),
		"last_hour":       buildActivityLastHourJSON(ar.SessionID, isOwned, hourMap),
	}
	if isOwned {
		if whyNot := buildActivityWhyNotJSON(ar.CapabilitiesRaw); len(whyNot) > 0 {
			entry["why_not"] = whyNot
		}
	}
	return entry
}

func buildActivityTokensJSON(ar ports.ActivitySessionRow, isOwned bool) any {
	if !isOwned || ar.TokensAt == nil {
		return nil
	}
	tm := map[string]any{
		"input":       ar.TokensInput,
		"output":      ar.TokensOutput,
		"cache_read":  ar.TokensCacheRead,
		"cache_write": ar.TokensCacheWrite,
		"at":          ar.TokensAt.UTC().Format(time.RFC3339Nano),
	}
	if ar.TokensRequestCount != nil {
		tm["requests"] = *ar.TokensRequestCount
	}
	return tm
}

func buildActivityLastHourJSON(sessionID int64, isOwned bool, hourMap map[int64]ports.ActivityHourSummary) any {
	if !isOwned {
		return nil
	}
	hs, ok := hourMap[sessionID]
	if !ok {
		return nil
	}
	return map[string]any{
		"working_seconds": hs.WorkingSeconds,
		"working_s":       hs.WorkingSeconds,
		"input":           hs.InputTokens,
		"output":          hs.OutputTokens,
		"cache_read":      hs.CacheReadTokens,
		"cache_write":     hs.CacheWriteTokens,
		"requests":        hs.Requests,
	}
}

func buildActivityWhyNotJSON(capsRaw []byte) map[string]string {
	whyNot := make(map[string]string)
	if r := extractCapabilityMissingReason(capsRaw, "agora/session.activity.read"); r != "" {
		whyNot["activity"] = r
	}
	if r := extractCapabilityMissingReason(capsRaw, "agora/session.tokens.read"); r != "" {
		whyNot["tokens"] = r
	}
	return whyNot
}

func (rt *Router) handleActivityHistoryParity(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	contextMode, err := rt.contextModeParam(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	now := rt.deps.Clock.Now().UTC()

	sinceMin, stepMin, machineFilter, err := parseActivityHistoryParams(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	baseStart := now.Add(-time.Duration(sinceMin) * time.Minute).Truncate(time.Minute)
	startStr := baseStart.Format("2006-01-02T15:04Z")

	sessionsOut := make([]map[string]any, 0)
	if rt.deps.DB != nil && rt.deps.Sessions != nil {
		histSessions, gotStart, err := rt.deps.Sessions.GetActivityHistory(r.Context(), actor, machineFilter, sinceMin, stepMin, now)
		if err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
		startStr = gotStart.Format("2006-01-02T15:04Z")

		// The Work / Personal filter: the other context's sessions are absent, so what is
		// summed from this read counts the chosen context only.
		var sessionSpaces map[int64]domain.SpaceSet
		if contextMode != domain.SpaceKeyAll && len(histSessions) > 0 {
			sids := make([]int64, 0, len(histSessions))
			for _, hs := range histSessions {
				sids = append(sids, hs.ID)
			}
			sessionSpaces = rt.loadSessionSpaces(r.Context(), actor.UserID, sids)
		}

		for _, hs := range histSessions {
			if contextMode != domain.SpaceKeyAll && !domain.SpaceSetVisible(sessionSpaces[hs.ID], contextMode) {
				continue
			}
			sessionsOut = append(sessionsOut, buildActivityHistorySessionJSON(hs, gotStart, stepMin))
		}
	}

	WriteJSON(w, http.StatusOK, map[string]any{
		"now":      now.Format(time.RFC3339Nano),
		"start":    startStr,
		"step_min": stepMin,
		"sessions": sessionsOut,
	})
}

func parseActivityHistoryParams(r *http.Request) (sinceMin, stepMin int, machineFilter string, err error) {
	sinceMin = 480
	rawSince := strings.TrimSpace(r.URL.Query().Get("since"))
	if rawSince == "" {
		rawSince = strings.TrimSpace(r.URL.Query().Get("depuis"))
	}
	if rawSince != "" {
		v, convErr := strconv.Atoi(rawSince)
		if convErr != nil || v < 1 || v > 7*24*60 {
			return 0, 0, "", domain.InvalidInput(
				apiv3.CodeInvalidField,
				"Invalid 'since' query parameter.",
				"Provide an integer between 1 and 10080 minutes.",
				apiv3.FieldProblem{Name: "since", Problem: "must be between 1 and 10080"},
			)
		}
		sinceMin = v
	}

	stepMin = 5
	rawStep := strings.TrimSpace(r.URL.Query().Get("step"))
	if rawStep == "" {
		rawStep = strings.TrimSpace(r.URL.Query().Get("pas"))
	}
	if rawStep != "" {
		v, convErr := strconv.Atoi(rawStep)
		if convErr != nil || v < 1 || v > 60 {
			return 0, 0, "", domain.InvalidInput(
				apiv3.CodeInvalidField,
				"Invalid 'step' query parameter.",
				"Provide an integer between 1 and 60 minutes.",
				apiv3.FieldProblem{Name: "step", Problem: "must be between 1 and 60"},
			)
		}
		stepMin = v
	}

	return sinceMin, stepMin, strings.TrimSpace(r.URL.Query().Get("machine")), nil
}

func buildActivityHistorySessionJSON(hs app.ActivityHistorySession, baseStart time.Time, stepMin int) map[string]any {
	slicesOut := make([]map[string]any, 0, len(hs.Slices))
	for _, sl := range hs.Slices {
		sliceStart := baseStart.Add(time.Duration(sl.Index*stepMin) * time.Minute).Format("2006-01-02T15:04Z")
		slicesOut = append(slicesOut, map[string]any{
			"start":           sliceStart,
			"working_seconds": sl.WorkingSeconds,
			"input":           sl.InputTokens,
			"output":          sl.OutputTokens,
			"cache_read":      sl.CacheReadTokens,
			"cache_write":     sl.CacheWriteTokens,
			"requests":        sl.Requests,
		})
	}
	return map[string]any{
		"id":      hs.ID,
		"code":    hs.Code,
		"role":    nullableString(hs.Role),
		"agent":   hs.Agent,
		"tool":    hs.Tool,
		"machine": hs.Machine,
		"ended":   hs.Ended,
		"slices":  slicesOut,
	}
}
