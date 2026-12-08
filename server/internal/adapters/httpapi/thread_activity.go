package httpapi

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

const (
	backgroundJobDetailFR = "job de fond"
	backgroundJobDetailEN = "background job"
)

func isBackgroundJobDetail(detail string) bool {
	d := strings.ToLower(strings.TrimSpace(detail))
	return d == backgroundJobDetailFR || d == backgroundJobDetailEN
}

func normalizeActivityState(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "travaille":
		return "working"
	case "attend":
		return "waiting"
	case "inactif":
		return "idle"
	case "inconnu":
		return "unknown"
	default:
		return strings.ToLower(strings.TrimSpace(raw))
	}
}

func isPresenceActivityStale(now time.Time, pres *ports.SessionPresence) bool {
	if pres == nil {
		return true
	}
	refAt := pres.ActivityAt
	if refAt == nil && !pres.LastSeenAt.IsZero() {
		t := pres.LastSeenAt
		refAt = &t
	}
	return refAt != nil && now.Sub(*refAt) > activityStaleWindow
}

// threadWorkingState summarizes whether an open thread currently has at least
// one directly or transitively active LLM working session and/or background job
// session (including spawned child/grandchild sessions and agent-only
// delegation chains).
type threadWorkingState struct {
	HasWorkingAgent     bool
	Direct              bool
	Via                 string
	WorkingAgents       []string
	HasBackgroundJob    bool
	BackgroundJobAgents []string
}

// isSessionWorking reports whether an open session's live ephemeral presence
// indicates real active LLM work (connector working state, active turn,
// alive_busy pulse, or explicit busy presence), respecting staleness windows.
// Idle sessions running only a background job return false.
func isSessionWorking(now time.Time, pres *ports.SessionPresence) bool {
	if pres == nil {
		return false
	}

	if pres.ActivityState != "" {
		state := normalizeActivityState(pres.ActivityState)
		if !isPresenceActivityStale(now, pres) && state == "working" {
			return true
		}
	}

	if pres.InTurn != nil && *pres.InTurn {
		if pres.LastSeenAt.IsZero() || now.Sub(pres.LastSeenAt) <= inTurnBusyWindow {
			return true
		}
	}

	if strings.EqualFold(strings.TrimSpace(pres.PulseState), "alive_busy") {
		refAt := pres.LastPulseAt
		if refAt == nil && !pres.LastSeenAt.IsZero() {
			t := pres.LastSeenAt
			refAt = &t
		}
		if refAt == nil || now.Sub(*refAt) <= inTurnBusyWindow {
			return true
		}
	}

	if strings.EqualFold(strings.TrimSpace(pres.Presence), "busy") {
		return true
	}

	return false
}

// isSessionBackgroundJob reports whether an open session has a fresh
// background-job detail ("job de fond" or "background job") while not actively
// performing LLM work.
func isSessionBackgroundJob(now time.Time, pres *ports.SessionPresence) bool {
	if pres == nil || isSessionWorking(now, pres) {
		return false
	}
	if pres.ActivityDetail == "" || isPresenceActivityStale(now, pres) {
		return false
	}
	return isBackgroundJobDetail(pres.ActivityDetail)
}

func sessionActivityDisplayName(role, repo, code, agentName string) string {
	if r := strings.TrimSpace(role); r != "" {
		return r
	}
	if repo != "" && repo != "aucun" {
		if code != "" {
			return repo + " · " + code
		}
		return repo
	}
	if code != "" {
		return code
	}
	if agentName != "" {
		return agentName
	}
	return "—"
}

// computeThreadsWorkingState computes direct and transitive working-agent state
// for the requested thread IDs in a bounded number of batched queries (no N+1).
// If threadIDs is empty and includeAllOpen is false, it returns an empty map.
// When includeAllOpen is true, it returns the working state for all open threads
// reached by any currently busy session.
func (rt *Router) computeThreadsWorkingState(ctx context.Context, viewerUserID int64, threadIDs []int64, includeAllOpen bool) map[int64]threadWorkingState {
	out := make(map[int64]threadWorkingState)
	if rt.deps.DB == nil || rt.deps.Ephemeral == nil {
		return out
	}
	if !includeAllOpen && len(threadIDs) == 0 {
		return out
	}

	now := rt.deps.Clock.Now().UTC()

	type openSess struct {
		id         int64
		agentID    int64
		name       string
		relaunchOf *int64
	}
	openSessions := make(map[int64]openSess)
	openSessionIDs := make([]int64, 0)
	openAgentIDSet := make(map[int64]struct{})

	rows, err := rt.deps.DB.Query(ctx, `
		SELECT s.id, s.agent_id, s.code, COALESCE(s.role, ''), a.name,
		       COALESCE(NULLIF(a.repo, ''), 'aucun'),
		       s.relaunch_of
		FROM sessions s
		JOIN agents a ON a.id = s.agent_id
		JOIN machines m ON m.id = a.machine_id
		WHERE s.ended_at IS NULL
		  AND a.agent_type NOT IN ('human', 'humain')
		  AND ($1::bigint <= 0 OR COALESCE(a.user_id, m.owner_user_id, 0) = $1)
	`, viewerUserID)
	if err != nil {
		return out
	}
	for rows.Next() {
		var sid, aid int64
		var code, role, agentName, repo string
		var relaunchOf *int64
		if scanErr := rows.Scan(&sid, &aid, &code, &role, &agentName, &repo, &relaunchOf); scanErr == nil {
			openSessions[sid] = openSess{
				id:         sid,
				agentID:    aid,
				name:       sessionActivityDisplayName(role, repo, code, agentName),
				relaunchOf: relaunchOf,
			}
			openSessionIDs = append(openSessionIDs, sid)
			openAgentIDSet[aid] = struct{}{}
		}
	}
	rows.Close()

	if len(openSessionIDs) == 0 {
		return out
	}

	presMap, err := rt.deps.Ephemeral.GetPresences(ctx, openSessionIDs)
	if err != nil || len(presMap) == 0 {
		return out
	}

	workingSessionIDs := make([]int64, 0)
	bgJobSessionIDs := make([]int64, 0)
	for _, sid := range openSessionIDs {
		p, ok := presMap[sid]
		if !ok {
			continue
		}
		if isSessionWorking(now, &p) {
			workingSessionIDs = append(workingSessionIDs, sid)
		} else if isSessionBackgroundJob(now, &p) {
			bgJobSessionIDs = append(bgJobSessionIDs, sid)
		}
	}
	if len(workingSessionIDs) == 0 && len(bgJobSessionIDs) == 0 {
		return out
	}

	// Build bottom-up spawn/relaunch parent edges: childSessionID -> parentSessionIDs
	// and childSessionID -> originThreadIDs.
	spawnParents := make(map[int64][]int64)
	spawnOriginThreads := make(map[int64][]int64)
	addSpawnParent := func(childID, parentID int64) {
		if childID <= 0 || parentID <= 0 || childID == parentID {
			return
		}
		for _, existing := range spawnParents[childID] {
			if existing == parentID {
				return
			}
		}
		spawnParents[childID] = append(spawnParents[childID], parentID)
	}
	addSpawnOrigin := func(childID, tid int64) {
		if childID <= 0 || tid <= 0 {
			return
		}
		for _, existing := range spawnOriginThreads[childID] {
			if existing == tid {
				return
			}
		}
		spawnOriginThreads[childID] = append(spawnOriginThreads[childID], tid)
	}

	for _, os := range openSessions {
		if os.relaunchOf != nil && *os.relaunchOf > 0 {
			addSpawnParent(os.id, *os.relaunchOf)
		}
	}

	if aRows, aErr := rt.deps.DB.Query(ctx, `
		SELECT requester_session_id,
		       target_session_id,
		       CASE
		         WHEN result IS NOT NULL AND (result->>'session_id') ~ '^[0-9]+$'
		         THEN (result->>'session_id')::bigint
		         ELSE NULL
		       END AS result_session_id,
		       origin_thread_id
		FROM actions
		WHERE type IN ('agora/host.session.spawn', 'launch', 'spawn')
		  AND state IN ('requested', 'in_progress', 'done')
		  AND (
		    target_session_id = ANY($1::bigint[])
		    OR requester_session_id = ANY($1::bigint[])
		    OR (
		      result IS NOT NULL
		      AND (result->>'session_id') ~ '^[0-9]+$'
		      AND (result->>'session_id')::bigint = ANY($1::bigint[])
		    )
		  )
	`, openSessionIDs); aErr == nil {
		for aRows.Next() {
			var reqSID, targetSID, resSID, originTID *int64
			if scanErr := aRows.Scan(&reqSID, &targetSID, &resSID, &originTID); scanErr == nil {
				// Prefer result.session_id when present (e.g., handoff or post-register spawn);
				// fall back to target_session_id when result.session_id is absent.
				childIDs := make([]int64, 0, 2)
				if resSID != nil && *resSID > 0 {
					childIDs = append(childIDs, *resSID)
				} else if targetSID != nil && *targetSID > 0 {
					childIDs = append(childIDs, *targetSID)
				}
				for _, cid := range childIDs {
					if reqSID != nil && *reqSID > 0 {
						addSpawnParent(cid, *reqSID)
					}
					if originTID != nil && *originTID > 0 {
						addSpawnOrigin(cid, *originTID)
					}
				}
			}
		}
		aRows.Close()
	}

	// Collect all open threads relevant to the requested IDs or participating open sessions.
	openAgentIDs := make([]int64, 0, len(openAgentIDSet))
	for aid := range openAgentIDSet {
		openAgentIDs = append(openAgentIDs, aid)
	}
	reqTIDs := threadIDs
	if reqTIDs == nil {
		reqTIDs = []int64{}
	}

	type threadNode struct {
		id        int64
		refersTo  *int64
		hasHuman  bool
		agentKeys []string
	}
	threadsByID := make(map[int64]*threadNode)
	threadsByKey := make(map[string][]int64)

	tRows, tErr := rt.deps.DB.Query(ctx, `
		WITH relevant_threads AS (
		    SELECT t.id, t.refers_to
		    FROM threads t
		    WHERE t.state = 'open'
		      AND (
		        t.id = ANY($1::bigint[])
		        OR EXISTS (
		            SELECT 1 FROM thread_participants tp
		            WHERE tp.thread_id = t.id
		              AND (
		                tp.session_id = ANY($2::bigint[])
		                OR (tp.session_id IS NULL AND tp.agent_id = ANY($3::bigint[]))
		              )
		        )
		      )
		)
		SELECT rt.id, rt.refers_to, tp.agent_id, tp.session_id, a.agent_type
		FROM relevant_threads rt
		JOIN thread_participants tp ON tp.thread_id = rt.id
		JOIN agents a ON a.id = tp.agent_id
	`, reqTIDs, openSessionIDs, openAgentIDs)
	if tErr != nil {
		return out
	}
	for tRows.Next() {
		var tid, aid int64
		var refersTo, sid *int64
		var agentType string
		if scanErr := tRows.Scan(&tid, &refersTo, &aid, &sid, &agentType); scanErr != nil {
			continue
		}
		node, ok := threadsByID[tid]
		if !ok {
			node = &threadNode{id: tid, refersTo: refersTo}
			threadsByID[tid] = node
		}
		normType := strings.ToLower(strings.TrimSpace(agentType))
		if normType == "human" || normType == "humain" {
			node.hasHuman = true
			continue
		}
		var key string
		if sid != nil && *sid > 0 {
			// Session-scoped participant (#<code>): isolate strictly to this session.
			key = fmt.Sprintf("s:%d", *sid)
		} else {
			// Agent-scoped participant (no #<code>): matches any open session of this agent.
			key = fmt.Sprintf("a:%d", aid)
		}
		node.agentKeys = append(node.agentKeys, key)
		threadsByKey[key] = append(threadsByKey[key], tid)
	}
	tRows.Close()

	// Cycle-safe BFS from active sessions across:
	// 1. Direct thread participation (s:<sid> and agent-level a:<agent_id> without bleeding to other s:<sid2>).
	// 2. Bottom-up spawn / relaunch parent chains (child -> parent session, child -> origin_thread_id).
	// 3. Agent-only / delegation threads (stop at human-facing root threads to prevent sideways leaks).
	type bfsItem struct {
		key        string
		sessionID  int64
		direct     bool
		sourceName string
	}

	allStates := make(map[int64]*threadWorkingState)
	appendUnique := func(dst *[]string, name string) {
		if name == "" {
			return
		}
		for _, existing := range *dst {
			if existing == name {
				return
			}
		}
		*dst = append(*dst, name)
	}
	getOrCreateState := func(tid int64) *threadWorkingState {
		node, ok := threadsByID[tid]
		if !ok || node == nil {
			return nil
		}
		st, exists := allStates[tid]
		if !exists {
			st = &threadWorkingState{}
			allStates[tid] = st
		}
		return st
	}
	markWorking := func(tid int64, direct bool, sourceName string) {
		st := getOrCreateState(tid)
		if st == nil {
			return
		}
		if !st.HasWorkingAgent {
			st.HasWorkingAgent = true
			st.Direct = direct
			if !direct {
				st.Via = sourceName
			}
		} else if direct && !st.Direct {
			st.Direct = true
			st.Via = ""
		}
		appendUnique(&st.WorkingAgents, sourceName)
	}
	markBgJob := func(tid int64, _ bool, sourceName string) {
		st := getOrCreateState(tid)
		if st == nil {
			return
		}
		st.HasBackgroundJob = true
		appendUnique(&st.BackgroundJobAgents, sourceName)
	}

	propagate := func(seedSessionIDs []int64, mark func(tid int64, direct bool, sourceName string)) {
		if len(seedSessionIDs) == 0 {
			return
		}
		// Sort seed session IDs for deterministic Via / agent-list ordering.
		sort.Slice(seedSessionIDs, func(i, j int) bool { return seedSessionIDs[i] < seedSessionIDs[j] })

		visitedKeys := make(map[string]bool)
		visitedThreadsExpanded := make(map[int64]bool)
		queue := make([]bfsItem, 0, len(seedSessionIDs)*2)

		enqueue := func(item bfsItem) {
			if visitedKeys[item.key] {
				return
			}
			visitedKeys[item.key] = true
			queue = append(queue, item)
		}

		for _, sid := range seedSessionIDs {
			os := openSessions[sid]
			enqueue(bfsItem{
				key:        fmt.Sprintf("s:%d", sid),
				sessionID:  sid,
				direct:     true,
				sourceName: os.name,
			})
		}

		for head := 0; head < len(queue); head++ {
			cur := queue[head]

			// If this is a session key, also propagate to its agent-level key a:<agent_id>
			// for threads where the participant was added without a #<code> session_id.
			// Note: a:<agent_id> never expands back to unrelated s:<other_sid> keys.
			if cur.sessionID > 0 {
				if os, ok := openSessions[cur.sessionID]; ok && os.agentID > 0 {
					enqueue(bfsItem{
						key:        fmt.Sprintf("a:%d", os.agentID),
						sessionID:  0,
						direct:     cur.direct,
						sourceName: cur.sourceName,
					})
				}

				// Propagate bottom-up to spawning parent sessions.
				for _, parentSID := range spawnParents[cur.sessionID] {
					enqueue(bfsItem{
						key:        fmt.Sprintf("s:%d", parentSID),
						sessionID:  parentSID,
						direct:     false,
						sourceName: cur.sourceName,
					})
				}

				// Propagate to the origin thread from which this session was spawned.
				for _, originTID := range spawnOriginThreads[cur.sessionID] {
					mark(originTID, false, cur.sourceName)
					if node, ok := threadsByID[originTID]; ok && !node.hasHuman && !visitedThreadsExpanded[originTID] {
						visitedThreadsExpanded[originTID] = true
						for _, otherKey := range node.agentKeys {
							var otherSID int64
							if strings.HasPrefix(otherKey, "s:") {
								_, _ = fmt.Sscanf(otherKey, "s:%d", &otherSID)
							}
							enqueue(bfsItem{
								key:        otherKey,
								sessionID:  otherSID,
								direct:     false,
								sourceName: cur.sourceName,
							})
						}
					}
				}
			}

			// Mark every open thread containing this participant key.
			for _, tid := range threadsByKey[cur.key] {
				mark(tid, cur.direct, cur.sourceName)
				node := threadsByID[tid]
				if node == nil {
					continue
				}
				if node.refersTo != nil && *node.refersTo > 0 {
					mark(*node.refersTo, false, cur.sourceName)
				}
				isDelegation := !node.hasHuman || (node.refersTo != nil && *node.refersTo > 0)
				if isDelegation && !visitedThreadsExpanded[tid] {
					visitedThreadsExpanded[tid] = true
					for _, otherKey := range node.agentKeys {
						var otherSID int64
						if strings.HasPrefix(otherKey, "s:") {
							_, _ = fmt.Sscanf(otherKey, "s:%d", &otherSID)
						}
						enqueue(bfsItem{
							key:        otherKey,
							sessionID:  otherSID,
							direct:     false,
							sourceName: cur.sourceName,
						})
					}
				}
			}
		}
	}

	propagate(workingSessionIDs, markWorking)
	propagate(bgJobSessionIDs, markBgJob)

	if includeAllOpen {
		for tid, st := range allStates {
			out[tid] = *st
		}
		return out
	}

	for _, tid := range threadIDs {
		if st, ok := allStates[tid]; ok {
			out[tid] = *st
		}
	}
	return out
}

// visibleWorkingThreadsJSON returns a JSON-ready map of thread_id -> working state
// restricted to open threads visible to actor, used by GET /api/v3/activity so live
// polling and SSE refreshes keep transitive working indicators accurate without
// leaking private threads across users.
func (rt *Router) visibleWorkingThreadsJSON(ctx context.Context, actor domain.Actor) map[string]any {
	out := make(map[string]any)
	if rt.deps.DB == nil {
		return out
	}
	workingMap := rt.computeThreadsWorkingState(ctx, actor.UserID, nil, true)
	if len(workingMap) == 0 {
		return out
	}
	tids := make([]int64, 0, len(workingMap))
	for tid := range workingMap {
		tids = append(tids, tid)
	}
	rows, err := rt.deps.DB.Query(ctx, `
		SELECT t.id
		FROM threads t
		WHERE t.id = ANY($1::bigint[])
		  AND t.state = 'open'
		  AND (
		    $2::boolean
		    OR t.owner_user_id = $3
		    OR EXISTS (
		      SELECT 1
		      FROM team_members tm
		      JOIN teams team ON team.id = tm.team_id
		      LEFT JOIN memberships mb ON mb.organization_id = team.organization_id AND mb.user_id = tm.user_id
		      WHERE tm.team_id = t.team_id
		        AND tm.user_id = $3
		        AND COALESCE(mb.role, 'member') <> 'guest'
		    )
		  )
	`, tids, actor.PlatformAdmin, actor.UserID)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var tid int64
		if rows.Scan(&tid) == nil {
			if st, ok := workingMap[tid]; ok && (st.HasWorkingAgent || st.HasBackgroundJob) {
				out[strconv.FormatInt(tid, 10)] = map[string]any{
					"has_working_agent":     st.HasWorkingAgent,
					"direct":                st.Direct,
					"via":                   nullableString(st.Via),
					"working_agents":        nonNilStrings(st.WorkingAgents),
					"has_background_job":    st.HasBackgroundJob,
					"background_job_agents": nonNilStrings(st.BackgroundJobAgents),
				}
			}
		}
	}
	return out
}

