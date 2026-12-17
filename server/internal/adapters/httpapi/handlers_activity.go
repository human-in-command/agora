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

type activityResponseJSON struct {
	Now            string                            `json:"now"`
	Machines       []activityMachineJSON             `json:"machines"`
	WorkingThreads map[string]workingThreadStateJSON `json:"working_threads"`
}

type activityMachineJSON struct {
	Machine  string                `json:"machine"`
	Sessions []activitySessionJSON `json:"sessions"`
}

type activitySessionJSON struct {
	ID            int64                 `json:"id"`
	Code          string                `json:"code"`
	Role          any                   `json:"role"`
	Agent         string                `json:"agent"`
	Tool          string                `json:"tool"`
	Repo          string                `json:"repo"`
	Spaces        []string              `json:"spaces"`
	AllSpaces     bool                  `json:"all_spaces"`
	Activity      any                   `json:"activity"`
	Tokens        *activityTokensJSON   `json:"tokens"`
	InTurn        bool                  `json:"in_turn"`
	LastMessageAt any                   `json:"last_message_at"`
	LastHour      *activityLastHourJSON `json:"last_hour"`
	WhyNot        *activityWhyNotJSON   `json:"why_not,omitempty"`
}

type activityTokensJSON struct {
	Input      *int64 `json:"input"`
	Output     *int64 `json:"output"`
	CacheRead  *int64 `json:"cache_read"`
	CacheWrite *int64 `json:"cache_write"`
	At         string `json:"at"`
	Requests   *int   `json:"requests,omitempty"`
}

type activityLastHourJSON struct {
	WorkingSeconds int   `json:"working_seconds"`
	WorkingS       int   `json:"working_s"`
	Input          int64 `json:"input"`
	Output         int64 `json:"output"`
	CacheRead      int64 `json:"cache_read"`
	CacheWrite     int64 `json:"cache_write"`
	Requests       int   `json:"requests"`
}

type activityWhyNotJSON struct {
	Activity string `json:"activity,omitempty"`
	Tokens   string `json:"tokens,omitempty"`
}

type activityHistoryResponseJSON struct {
	Now      string                       `json:"now"`
	Start    string                       `json:"start"`
	StepMin  int                          `json:"step_min"`
	Sessions []activityHistorySessionJSON `json:"sessions"`
}

type activityHistorySessionJSON struct {
	ID      int64                      `json:"id"`
	Code    string                     `json:"code"`
	Role    any                        `json:"role"`
	Agent   string                     `json:"agent"`
	Tool    string                     `json:"tool"`
	Machine string                     `json:"machine"`
	Ended   bool                       `json:"ended"`
	Slices  []activityHistorySliceJSON `json:"slices"`
}

type activityHistorySliceJSON struct {
	Start          string `json:"start"`
	WorkingSeconds int    `json:"working_seconds"`
	Input          int64  `json:"input"`
	Output         int64  `json:"output"`
	CacheRead      int64  `json:"cache_read"`
	CacheWrite     int64  `json:"cache_write"`
	Requests       int    `json:"requests"`
}

func (rt *Router) handleActivityParity(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	contextMode, err := rt.contextModeParam(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	now := rt.deps.Clock.Now().UTC()
	machineFilter := strings.TrimSpace(r.URL.Query().Get("machine"))
	byMachine := make(map[string][]activitySessionJSON)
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

	machinesOut := make([]activityMachineJSON, 0, len(machOrder))
	for _, mach := range machOrder {
		machinesOut = append(machinesOut, activityMachineJSON{
			Machine:  mach,
			Sessions: byMachine[mach],
		})
	}
	WriteJSON(w, http.StatusOK, activityResponseJSON{
		Now:            now.Format(time.RFC3339Nano),
		Machines:       machinesOut,
		WorkingThreads: rt.visibleWorkingThreadsJSON(r.Context(), actor),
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
) activitySessionJSON {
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

	entry := activitySessionJSON{
		ID:            ar.SessionID,
		Code:          ar.Code,
		Role:          nullableString(ar.Role),
		Agent:         ar.AgentName,
		Tool:          ar.AgentType,
		Repo:          repoVal,
		Spaces:        nonNilStrings(spaces.Keys),
		AllSpaces:     spaces.AllSpaces,
		Activity:      actObj,
		Tokens:        buildActivityTokensJSON(ar, isOwned),
		InTurn:        inTurn,
		LastMessageAt: nullableTime(lastMsgPtr),
		LastHour:      buildActivityLastHourJSON(ar.SessionID, isOwned, hourMap),
	}
	if isOwned {
		if whyNot := buildActivityWhyNotJSON(ar.CapabilitiesRaw); whyNot.Activity != "" || whyNot.Tokens != "" {
			entry.WhyNot = &whyNot
		}
	}
	return entry
}
func buildActivityTokensJSON(ar ports.ActivitySessionRow, isOwned bool) *activityTokensJSON {
	if !isOwned || ar.TokensAt == nil {
		return nil
	}
	return &activityTokensJSON{
		Input:      ar.TokensInput,
		Output:     ar.TokensOutput,
		CacheRead:  ar.TokensCacheRead,
		CacheWrite: ar.TokensCacheWrite,
		At:         ar.TokensAt.UTC().Format(time.RFC3339Nano),
		Requests:   ar.TokensRequestCount,
	}
}
func buildActivityLastHourJSON(sessionID int64, isOwned bool, hourMap map[int64]ports.ActivityHourSummary) *activityLastHourJSON {
	if !isOwned {
		return nil
	}
	hs, ok := hourMap[sessionID]
	if !ok {
		return nil
	}
	return &activityLastHourJSON{
		WorkingSeconds: hs.WorkingSeconds,
		WorkingS:       hs.WorkingSeconds,
		Input:          hs.InputTokens,
		Output:         hs.OutputTokens,
		CacheRead:      hs.CacheReadTokens,
		CacheWrite:     hs.CacheWriteTokens,
		Requests:       hs.Requests,
	}
}
func buildActivityWhyNotJSON(capsRaw []byte) activityWhyNotJSON {
	var whyNot activityWhyNotJSON
	if r := extractCapabilityMissingReason(capsRaw, "agora/session.activity.read"); r != "" {
		whyNot.Activity = r
	}
	if r := extractCapabilityMissingReason(capsRaw, "agora/session.tokens.read"); r != "" {
		whyNot.Tokens = r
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

	sessionsOut := make([]activityHistorySessionJSON, 0)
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

	WriteJSON(w, http.StatusOK, activityHistoryResponseJSON{
		Now:      now.Format(time.RFC3339Nano),
		Start:    startStr,
		StepMin:  stepMin,
		Sessions: sessionsOut,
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

func buildActivityHistorySessionJSON(hs app.ActivityHistorySession, baseStart time.Time, stepMin int) activityHistorySessionJSON {
	slicesOut := make([]activityHistorySliceJSON, 0, len(hs.Slices))
	for _, sl := range hs.Slices {
		sliceStart := baseStart.Add(time.Duration(sl.Index*stepMin) * time.Minute).Format("2006-01-02T15:04Z")
		slicesOut = append(slicesOut, activityHistorySliceJSON{
			Start:          sliceStart,
			WorkingSeconds: sl.WorkingSeconds,
			Input:          sl.InputTokens,
			Output:         sl.OutputTokens,
			CacheRead:      sl.CacheReadTokens,
			CacheWrite:     sl.CacheWriteTokens,
			Requests:       sl.Requests,
		})
	}
	return activityHistorySessionJSON{
		ID:      hs.ID,
		Code:    hs.Code,
		Role:    nullableString(hs.Role),
		Agent:   hs.Agent,
		Tool:    hs.Tool,
		Machine: hs.Machine,
		Ended:   hs.Ended,
		Slices:  slicesOut,
	}
}
