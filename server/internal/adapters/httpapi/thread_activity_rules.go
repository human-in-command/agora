package httpapi

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"agora/server/internal/ports"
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

func addSpawnParentEdge(parents map[int64][]int64, childID, parentID int64) {
	if childID <= 0 || parentID <= 0 || childID == parentID {
		return
	}
	for _, existing := range parents[childID] {
		if existing == parentID {
			return
		}
	}
	parents[childID] = append(parents[childID], parentID)
}

func addSpawnOriginEdge(origins map[int64][]int64, childID, tid int64) {
	if childID <= 0 || tid <= 0 {
		return
	}
	for _, existing := range origins[childID] {
		if existing == tid {
			return
		}
	}
	origins[childID] = append(origins[childID], tid)
}

func collectRelevantThreadIDs(threadIDs []int64, spawnOriginThreads map[int64][]int64) []int64 {
	// Requested IDs plus every spawn origin thread (an origin without an open agent
	// participant must still be loaded and marked).
	reqTIDSet := map[int64]bool{}
	for _, tid := range threadIDs {
		reqTIDSet[tid] = true
	}
	for _, origins := range spawnOriginThreads {
		for _, tid := range origins {
			if tid > 0 {
				reqTIDSet[tid] = true
			}
		}
	}
	reqTIDs := make([]int64, 0, len(reqTIDSet))
	for tid := range reqTIDSet {
		reqTIDs = append(reqTIDs, tid)
	}
	return reqTIDs
}

func appendUniqueWorkingAgent(dst *[]string, name string) {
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

type workingStateBFSItem struct {
	key        string
	sessionID  int64
	direct     bool
	sourceName string
}

func enqueueWorkingStateItem(queue []workingStateBFSItem, visited map[string]bool, item workingStateBFSItem) []workingStateBFSItem {
	if visited[item.key] {
		return queue
	}
	visited[item.key] = true
	return append(queue, item)
}

type workingStatePropagator struct {
	openSessions       map[int64]openActivitySession
	spawnParents       map[int64][]int64
	spawnOriginThreads map[int64][]int64
	threadsByID        map[int64]*threadActivityNode
	threadsByKey       map[string][]int64
	states             map[int64]*threadWorkingState
}

func (p *workingStatePropagator) stateFor(tid int64) *threadWorkingState {
	node, ok := p.threadsByID[tid]
	if !ok || node == nil {
		return nil
	}
	st, exists := p.states[tid]
	if !exists {
		st = &threadWorkingState{}
		p.states[tid] = st
	}
	return st
}

func (p *workingStatePropagator) markWorking(tid int64, direct bool, sourceName string) {
	st := p.stateFor(tid)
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
	appendUniqueWorkingAgent(&st.WorkingAgents, sourceName)
}

func (p *workingStatePropagator) markBackgroundJob(tid int64, _ bool, sourceName string) {
	st := p.stateFor(tid)
	if st == nil {
		return
	}
	st.HasBackgroundJob = true
	appendUniqueWorkingAgent(&st.BackgroundJobAgents, sourceName)
}

// markWithRefersTo marks a thread and walks its upward refers_to chain, cycle-safe via
// a local visited set; every ancestor is marked indirect.
func (p *workingStatePropagator) markWithRefersTo(mark func(tid int64, direct bool, sourceName string), tid int64, direct bool, sourceName string) {
	visited := map[int64]bool{}
	for t := tid; t > 0 && !visited[t]; {
		visited[t] = true
		mark(t, direct, sourceName)
		if node := p.threadsByID[t]; node != nil && node.refersTo != nil && *node.refersTo > 0 {
			t, direct = *node.refersTo, false
		} else {
			break
		}
	}
}

func (p *workingStatePropagator) propagate(seedSessionIDs []int64, mark func(tid int64, direct bool, sourceName string)) {
	if len(seedSessionIDs) == 0 {
		return
	}
	// Sort seed session IDs for deterministic Via / agent-list ordering.
	sort.Slice(seedSessionIDs, func(i, j int) bool { return seedSessionIDs[i] < seedSessionIDs[j] })

	visitedKeys := make(map[string]bool)
	queue := make([]workingStateBFSItem, 0, len(seedSessionIDs)*2)

	for _, sid := range seedSessionIDs {
		os := p.openSessions[sid]
		queue = enqueueWorkingStateItem(queue, visitedKeys, workingStateBFSItem{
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
			if os, ok := p.openSessions[cur.sessionID]; ok && os.agentID > 0 {
				queue = enqueueWorkingStateItem(queue, visitedKeys, workingStateBFSItem{
					key:        fmt.Sprintf("a:%d", os.agentID),
					sessionID:  0,
					direct:     cur.direct,
					sourceName: cur.sourceName,
				})
			}

			// Propagate bottom-up to spawning parent sessions.
			for _, parentSID := range p.spawnParents[cur.sessionID] {
				queue = enqueueWorkingStateItem(queue, visitedKeys, workingStateBFSItem{
					key:        fmt.Sprintf("s:%d", parentSID),
					sessionID:  parentSID,
					direct:     false,
					sourceName: cur.sourceName,
				})
			}

			// Origin thread of the spawn plus its refers_to ancestors; no sideways
			// expansion: peers stay dark without an explicit parent link.
			for _, originTID := range p.spawnOriginThreads[cur.sessionID] {
				p.markWithRefersTo(mark, originTID, false, cur.sourceName)
			}
		}

		// Every open thread of this participant key plus its refers_to ancestors;
		// peers sharing the thread are never re-enqueued.
		for _, tid := range p.threadsByKey[cur.key] {
			p.markWithRefersTo(mark, tid, cur.direct, cur.sourceName)
		}
	}
}

func applySpawnActionRow(reqSID, targetSID, resSID, originTID *int64, spawnParents, spawnOriginThreads map[int64][]int64) {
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
			addSpawnParentEdge(spawnParents, cid, *reqSID)
		}
		if originTID != nil && *originTID > 0 {
			addSpawnOriginEdge(spawnOriginThreads, cid, *originTID)
		}
	}
}

func classifyActivitySessions(now time.Time, openSessionIDs []int64, presMap map[int64]ports.SessionPresence) ([]int64, []int64) {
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
	return workingSessionIDs, bgJobSessionIDs
}
