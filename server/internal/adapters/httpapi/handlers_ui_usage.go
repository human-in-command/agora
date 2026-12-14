package httpapi

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

const maxUsageGroups = 12

type usageAgg struct {
	sessions int
	tokens   int64
	requests int64
}

type usageAccumulation struct {
	sessionsOut []map[string]any
	engines     map[string]int64
	repoAgg     map[string]*usageAgg
	threadAgg   map[int64]*usageAgg
	launcherAgg map[string]*usageAgg
	modelInputs []domain.UsageSessionModelInput
	openCount   int
	sumTokens   int64
	sumIn       int64
	sumOut      int64
	sumCR       int64
	sumCW       int64
	sumReq      int64
}

func (rt *Router) handleUIUsageParity(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	contextMode, err := rt.contextModeParam(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	now := rt.deps.Clock.Now().UTC()
	win := domain.ParseUsageWindow(strings.TrimSpace(r.URL.Query().Get("window")))
	// Whole minutes, the current one included: the window's bars end now.
	since := now.Truncate(time.Minute).Add(time.Minute - win.Span)

	acc := usageAccumulation{
		sessionsOut: make([]map[string]any, 0),
		engines:     make(map[string]int64),
		repoAgg:     make(map[string]*usageAgg),
		threadAgg:   make(map[int64]*usageAgg),
		launcherAgg: make(map[string]*usageAgg),
		modelInputs: make([]domain.UsageSessionModelInput, 0),
	}
	repoSlots := make(map[string]int)
	threadSubjects := make(map[int64]string)
	var measuredSince *time.Time

	if rt.deps.DB != nil && rt.deps.Sessions != nil {
		if snap, err := rt.deps.Sessions.GetUIUsageSnapshot(r.Context(), actor.UserID, since, win); err == nil {
			repoSlots = snap.RepoSlots
			threadSubjects = snap.ThreadSubjects
			measuredSince = snap.MeasuredSince
			sessionSpaces := rt.loadSessionSpaces(r.Context(), actor.UserID, snap.SessionIDs)
			levelOverrides := rt.loadUserLevelOverridesByOwners(r.Context(), []int64{actor.UserID})[actor.UserID]

			rawList := filterUsageSessionsBySpace(snap.Sessions, sessionSpaces, contextMode)
			sortUsageSessions(rawList)
			accumulateUsageSessions(rawList, snap, sessionSpaces, levelOverrides, &acc)
		}
	}

	WriteJSON(w, http.StatusOK, map[string]any{
		"totals": map[string]any{
			"sessions":    len(acc.sessionsOut),
			"open":        acc.openCount,
			"tokens":      acc.sumTokens,
			"requests":    acc.sumReq,
			"engines":     acc.engines,
			"input":       acc.sumIn,
			"output":      acc.sumOut,
			"cache_read":  acc.sumCR,
			"cache_write": acc.sumCW,
		},
		"sessions":     acc.sessionsOut,
		"repositories": buildUsageNamedGroups(acc.repoAgg, repoSlots, true, maxUsageGroups),
		"threads":      buildUsageThreadGroups(acc.threadAgg, threadSubjects, maxUsageGroups),
		"models":       buildUsageModelGroups(acc.modelInputs, maxUsageGroups),
		"launchers":    buildUsageNamedGroups(acc.launcherAgg, nil, false, maxUsageGroups),
		"now":          now.Format(time.RFC3339Nano),
		"window":       win.Name,
		"since":        since.Format(time.RFC3339Nano),
		// The grid of every session's `bars`, and the oldest minute still kept: before it
		// nothing is known, which is not the same as nothing used.
		"step_s":         int(win.Step.Seconds()),
		"bar_count":      win.Bars(),
		"measured_since": formatTimePtr(measuredSince),
	})
}

func filterUsageSessionsBySpace(
	rows []ports.UsageSessionRow,
	sessionSpaces map[int64]domain.SpaceSet,
	contextMode string,
) []ports.UsageSessionRow {
	if contextMode == domain.SpaceKeyAll {
		out := make([]ports.UsageSessionRow, len(rows))
		copy(out, rows)
		return out
	}
	// Space filter: sessions outside the selected space are absent from the rows
	// and from every figure computed from them.
	kept := make([]ports.UsageSessionRow, 0, len(rows))
	for _, row := range rows {
		if domain.SpaceSetVisible(sessionSpaces[row.ID], contextMode) {
			kept = append(kept, row)
		}
	}
	return kept
}

// sortUsageSessions sorts open sessions first, then by descending token consumption.
func sortUsageSessions(rows []ports.UsageSessionRow) {
	sort.Slice(rows, func(i, j int) bool {
		openI := rows[i].EndedAt == nil
		openJ := rows[j].EndedAt == nil
		if openI != openJ {
			return openI
		}
		tokI := rows[i].InTok + rows[i].OutTok + rows[i].CRTok + rows[i].CWTok
		tokJ := rows[j].InTok + rows[j].OutTok + rows[j].CRTok + rows[j].CWTok
		if tokI != tokJ {
			return tokI > tokJ
		}
		return rows[i].ID < rows[j].ID
	})
}

func addUsageAgg(m map[string]*usageAgg, key string, tok, req int64) {
	a, ok := m[key]
	if !ok {
		a = &usageAgg{}
		m[key] = a
	}
	a.sessions++
	a.tokens += tok
	a.requests += req
}

func addUsageThreadAgg(m map[int64]*usageAgg, tid, tok, req int64) {
	a, ok := m[tid]
	if !ok {
		a = &usageAgg{}
		m[tid] = a
	}
	a.sessions++
	a.tokens += tok
	a.requests += req
}

func accumulateUsageSessions(
	rawList []ports.UsageSessionRow,
	snap app.UIUsageSnapshot,
	sessionSpaces map[int64]domain.SpaceSet,
	levelOverrides []domain.UserLevelOverride,
	acc *usageAccumulation,
) {
	for _, r := range rawList {
		isOpen := r.EndedAt == nil
		if isOpen {
			acc.openCount++
		}
		tok := r.InTok + r.OutTok + r.CRTok + r.CWTok
		eng := engineFromAgentType(r.Adapter)
		acc.sumTokens += tok
		acc.sumIn += r.InTok
		acc.sumOut += r.OutTok
		acc.sumCR += r.CRTok
		acc.sumCW += r.CWTok
		acc.sumReq += r.Requests
		acc.engines[eng] += tok

		launcherVal, threadIDVal, threadSubjVal, levelVal := resolveUsageSessionLaunch(r, snap, levelOverrides, tok, acc)
		addUsageAgg(acc.repoAgg, r.Repo, tok, r.Requests)

		modelStr := ""
		if r.Model != nil {
			modelStr = strings.TrimSpace(*r.Model)
		}
		rawReasoning := effortStringFromVal(r.Reasoning)
		sessReasoning := domain.EffectiveMinuteReasoning("", rawReasoning, modelStr)
		sessSlices := domain.BuildSessionReasoningSlices(snap.Samples[r.ID], rawReasoning, modelStr)
		sessBars := domain.MergeUsageBars(snap.Samples[r.ID])
		acc.modelInputs = append(acc.modelInputs, domain.UsageSessionModelInput{
			Model:            modelStr,
			SessionReasoning: rawReasoning,
			Slices:           sessSlices,
			TotalTokens:      tok,
			TotalRequests:    r.Requests,
		})

		acc.sessionsOut = append(acc.sessionsOut, map[string]any{
			"id":             r.ID,
			"role":           nullableString(r.Role),
			"agent":          r.Agent,
			"machine":        r.Machine,
			"repository":     r.Repo,
			"spaces":         nonNilStrings(sessionSpaces[r.ID].Keys),
			"all_spaces":     sessionSpaces[r.ID].AllSpaces,
			"model":          r.Model,
			"reasoning":      nullableString(sessReasoning),
			"by_reasoning":   sessSlices,
			"level":          levelVal,
			"engine":         eng,
			"provider":       usageProvider(r.AgentType, r.Adapter),
			"launcher":       launcherVal,
			"thread_id":      threadIDVal,
			"thread_subject": threadSubjVal,
			"tokens":         tok,
			"input":          r.InTok,
			"output":         r.OutTok,
			"cache_read":     r.CRTok,
			"cache_write":    r.CWTok,
			"context_used":   r.ContextUsed,
			"context_max":    r.ContextMax,
			"requests":       r.Requests,
			"open":           isOpen,
			"started_at":     r.StartedAt.UTC().Format(time.RFC3339Nano),
			"ended_at":       nullableTime(r.EndedAt),
			"bars":           sessBars,
		})
	}
}

func resolveUsageSessionLaunch(
	r ports.UsageSessionRow,
	snap app.UIUsageSnapshot,
	levelOverrides []domain.UserLevelOverride,
	tok int64,
	acc *usageAccumulation,
) (launcherVal, threadIDVal, threadSubjVal, levelVal any) {
	if li, ok := snap.Launches[r.ID]; ok {
		if li.Launcher != "" {
			launcherVal = li.Launcher
			addUsageAgg(acc.launcherAgg, li.Launcher, tok, r.Requests)
		}
		if li.ThreadID != nil && *li.ThreadID > 0 {
			tid := *li.ThreadID
			threadIDVal = tid
			if subj, ok := snap.ThreadSubjects[tid]; ok && subj != "" {
				threadSubjVal = subj
			}
			addUsageThreadAgg(acc.threadAgg, tid, tok, r.Requests)
		}
		if lvl := parseActionLaunchLevel(li.ParametersRaw); lvl != "" {
			levelVal = lvl
		}
	}
	if levelVal == nil {
		rawReasoning := effortStringFromVal(r.Reasoning)
		levelVal = resolvedSessionLevelVal(r.Adapter, r.Model, rawReasoning, levelOverrides)
	}
	return launcherVal, threadIDVal, threadSubjVal, levelVal
}

func buildUsageNamedGroups(src map[string]*usageAgg, repoSlots map[string]int, withRepoColor bool, limit int) []map[string]any {
	type kv struct {
		name string
		agg  *usageAgg
	}
	list := make([]kv, 0, len(src))
	for k, v := range src {
		list = append(list, kv{name: k, agg: v})
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].agg.tokens != list[j].agg.tokens {
			return list[i].agg.tokens > list[j].agg.tokens
		}
		return list[i].name < list[j].name
	})
	if len(list) > limit {
		list = list[:limit]
	}
	out := make([]map[string]any, 0, len(list))
	for _, item := range list {
		var colorVal any
		if withRepoColor {
			if slot, ok := repoSlots[item.name]; ok {
				colorVal = slot
			}
		}
		out = append(out, map[string]any{
			"name":     item.name,
			"sessions": item.agg.sessions,
			"tokens":   item.agg.tokens,
			"requests": item.agg.requests,
			"color":    colorVal,
		})
	}
	return out
}

func buildUsageThreadGroups(threadAgg map[int64]*usageAgg, threadSubjects map[int64]string, limit int) []map[string]any {
	type tidKV struct {
		id  int64
		agg *usageAgg
	}
	tidList := make([]tidKV, 0, len(threadAgg))
	for tid, v := range threadAgg {
		tidList = append(tidList, tidKV{id: tid, agg: v})
	}
	sort.Slice(tidList, func(i, j int) bool {
		if tidList[i].agg.tokens != tidList[j].agg.tokens {
			return tidList[i].agg.tokens > tidList[j].agg.tokens
		}
		return tidList[i].id < tidList[j].id
	})
	if len(tidList) > limit {
		tidList = tidList[:limit]
	}
	out := make([]map[string]any, 0, len(tidList))
	for _, item := range tidList {
		subj := threadSubjects[item.id]
		if subj == "" {
			subj = fmt.Sprintf("thread %d", item.id)
		}
		out = append(out, map[string]any{
			"id":       item.id,
			"subject":  subj,
			"sessions": item.agg.sessions,
			"tokens":   item.agg.tokens,
			"requests": item.agg.requests,
			"color":    nil,
		})
	}
	return out
}

func buildUsageModelGroups(modelInputs []domain.UsageSessionModelInput, limit int) []map[string]any {
	modelBreakdown := domain.BuildModelReasoningBreakdown(modelInputs, limit)
	out := make([]map[string]any, 0, len(modelBreakdown))
	for _, mb := range modelBreakdown {
		out = append(out, map[string]any{
			"name":      mb.Name,
			"reasoning": nullableString(mb.Reasoning),
			"sessions":  mb.Sessions,
			"tokens":    mb.Tokens,
			"requests":  mb.Requests,
			"color":     nil,
		})
	}
	return out
}

// usageProvider names whose plan a session draws on ("" when unknown).
func usageProvider(agentType, adapter string) string {
	if p := domain.ProviderOfTool(agentType); p != "" {
		return p
	}
	return domain.ProviderOfTool(adapter)
}
