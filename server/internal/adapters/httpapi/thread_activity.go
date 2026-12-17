package httpapi

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"agora/server/internal/domain"
)

const (
	backgroundJobDetailFR = "job de fond"
	backgroundJobDetailEN = "background job"
)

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

type openActivitySession struct {
	id         int64
	agentID    int64
	name       string
	relaunchOf *int64
}

type threadActivityNode struct {
	id       int64
	refersTo *int64
}

func (rt *Router) loadOpenActivitySessions(ctx context.Context, viewerUserID int64) (map[int64]openActivitySession, []int64, map[int64]struct{}) {
	openSessions := make(map[int64]openActivitySession)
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
		return openSessions, openSessionIDs, openAgentIDSet
	}
	for rows.Next() {
		var sid, aid int64
		var code, role, agentName, repo string
		var relaunchOf *int64
		if scanErr := rows.Scan(&sid, &aid, &code, &role, &agentName, &repo, &relaunchOf); scanErr == nil {
			openSessions[sid] = openActivitySession{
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
	return openSessions, openSessionIDs, openAgentIDSet
}

func (rt *Router) loadSpawnActionEdges(ctx context.Context, openSessionIDs []int64, spawnParents, spawnOriginThreads map[int64][]int64) {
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
				applySpawnActionRow(reqSID, targetSID, resSID, originTID, spawnParents, spawnOriginThreads)
			}
		}
		aRows.Close()
	}
}

func (rt *Router) loadRelevantThreadNodes(ctx context.Context, reqTIDs, openSessionIDs, openAgentIDs []int64) (map[int64]*threadActivityNode, map[string][]int64, bool) {
	threadsByID := make(map[int64]*threadActivityNode)
	threadsByKey := make(map[string][]int64)

	// The recursive arm pulls in the open refers_to ancestors of every relevant thread,
	// with or without agent participants (UNION deduplicates, cycles cannot loop).
	tRows, tErr := rt.deps.DB.Query(ctx, `
		WITH RECURSIVE relevant_threads AS (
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
		    UNION
		    SELECT p.id, p.refers_to
		    FROM threads p
		    JOIN relevant_threads rt ON rt.refers_to = p.id
		    WHERE p.state = 'open'
		)
		SELECT rt.id, rt.refers_to, tp.agent_id, tp.session_id, a.agent_type
		FROM relevant_threads rt
		LEFT JOIN thread_participants tp ON tp.thread_id = rt.id
		LEFT JOIN agents a ON a.id = tp.agent_id
	`, reqTIDs, openSessionIDs, openAgentIDs)
	if tErr != nil {
		return threadsByID, threadsByKey, false
	}
	for tRows.Next() {
		var tid int64
		var refersTo, sid, aid *int64
		var agentType *string
		if scanErr := tRows.Scan(&tid, &refersTo, &aid, &sid, &agentType); scanErr != nil {
			continue
		}
		node, ok := threadsByID[tid]
		if !ok {
			node = &threadActivityNode{id: tid, refersTo: refersTo}
			threadsByID[tid] = node
		}
		if aid == nil || agentType == nil {
			// An ancestor thread pulled in by the recursive arm may have no participant row.
			continue
		}
		normType := strings.ToLower(strings.TrimSpace(*agentType))
		if normType == "human" || normType == "humain" {
			// Humans never carry the working state: only agent participants get a key.
			continue
		}
		var key string
		if sid != nil && *sid > 0 {
			// Session-scoped participant (#<code>): isolate strictly to this session.
			key = fmt.Sprintf("s:%d", *sid)
		} else {
			// Agent-scoped participant (no #<code>): matches any open session of this agent.
			key = fmt.Sprintf("a:%d", *aid)
		}
		threadsByKey[key] = append(threadsByKey[key], tid)
	}
	tRows.Close()
	return threadsByID, threadsByKey, true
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

	openSessions, openSessionIDs, openAgentIDSet := rt.loadOpenActivitySessions(ctx, viewerUserID)
	if len(openSessionIDs) == 0 {
		return out
	}

	presMap, err := rt.deps.Ephemeral.GetPresences(ctx, openSessionIDs)
	if err != nil || len(presMap) == 0 {
		return out
	}

	workingSessionIDs, bgJobSessionIDs := classifyActivitySessions(now, openSessionIDs, presMap)
	if len(workingSessionIDs) == 0 && len(bgJobSessionIDs) == 0 {
		return out
	}

	// Build bottom-up spawn/relaunch parent edges: childSessionID -> parentSessionIDs
	// and childSessionID -> originThreadIDs.
	spawnParents := make(map[int64][]int64)
	spawnOriginThreads := make(map[int64][]int64)
	for _, os := range openSessions {
		if os.relaunchOf != nil && *os.relaunchOf > 0 {
			addSpawnParentEdge(spawnParents, os.id, *os.relaunchOf)
		}
	}
	rt.loadSpawnActionEdges(ctx, openSessionIDs, spawnParents, spawnOriginThreads)

	// Collect all open threads relevant to the requested IDs or participating open sessions.
	openAgentIDs := make([]int64, 0, len(openAgentIDSet))
	for aid := range openAgentIDSet {
		openAgentIDs = append(openAgentIDs, aid)
	}
	reqTIDs := collectRelevantThreadIDs(threadIDs, spawnOriginThreads)

	threadsByID, threadsByKey, loaded := rt.loadRelevantThreadNodes(ctx, reqTIDs, openSessionIDs, openAgentIDs)
	if !loaded {
		return out
	}

	// Cycle-safe BFS from active sessions across:
	// 1. Direct thread participation (s:<sid> and agent-level a:<agent_id> without bleeding to other s:<sid2>).
	// 2. Bottom-up spawn / relaunch parent chains (child -> parent session, child -> origin_thread_id)
	//    and upward refers_to chains (a sub-thread referring to a parent lights the parent).
	// The working state never spreads sideways: agents sharing an open thread without a
	// human light each other only through an explicit parent link.
	prop := &workingStatePropagator{
		openSessions:       openSessions,
		spawnParents:       spawnParents,
		spawnOriginThreads: spawnOriginThreads,
		threadsByID:        threadsByID,
		threadsByKey:       threadsByKey,
		states:             make(map[int64]*threadWorkingState),
	}
	prop.propagate(workingSessionIDs, prop.markWorking)
	prop.propagate(bgJobSessionIDs, prop.markBackgroundJob)

	if includeAllOpen {
		for tid, st := range prop.states {
			out[tid] = *st
		}
		return out
	}

	for _, tid := range threadIDs {
		if st, ok := prop.states[tid]; ok {
			out[tid] = *st
		}
	}
	return out
}

type workingThreadStateJSON struct {
	HasWorkingAgent     bool     `json:"has_working_agent"`
	Direct              bool     `json:"direct"`
	Via                 any      `json:"via"`
	WorkingAgents       []string `json:"working_agents"`
	HasBackgroundJob    bool     `json:"has_background_job"`
	BackgroundJobAgents []string `json:"background_job_agents"`
}

// visibleWorkingThreadsJSON returns a JSON-ready map of thread_id -> working state
// restricted to open threads visible to actor, used by GET /api/v3/activity so live
// polling and SSE refreshes keep transitive working indicators accurate without
// leaking private threads across users.
func (rt *Router) visibleWorkingThreadsJSON(ctx context.Context, actor domain.Actor) map[string]workingThreadStateJSON {
	out := make(map[string]workingThreadStateJSON)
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
				out[strconv.FormatInt(tid, 10)] = workingThreadStateJSON{
					HasWorkingAgent:     st.HasWorkingAgent,
					Direct:              st.Direct,
					Via:                 nullableString(st.Via),
					WorkingAgents:       nonNilStrings(st.WorkingAgents),
					HasBackgroundJob:    st.HasBackgroundJob,
					BackgroundJobAgents: nonNilStrings(st.BackgroundJobAgents),
				}
			}
		}
	}
	return out
}
