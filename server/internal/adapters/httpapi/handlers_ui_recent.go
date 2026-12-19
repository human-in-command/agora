package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"time"

	"odea/server/internal/domain"
	"odea/server/internal/ports"
)

func (rt *Router) handleUIRecent(w http.ResponseWriter, r *http.Request) {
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
	payload := rt.buildUIRecentJSON(r.Context(), actor, r)
	rt.filterRecentByContext(r.Context(), actor.UserID, &payload, contextMode)
	WriteJSON(w, http.StatusOK, payload)
}

// silentCandidate is one row of the silent-sessions query that passed the
// waiting-human and threshold skips.
type silentCandidate struct {
	threadID      int64
	subject       string
	sessionID     int64
	code          string
	handle        string
	role          *string
	silentMin     int
	lastMessageAt *time.Time
}

// silentThreadGroup groups the silent sessions of one thread.
type silentThreadGroup struct {
	threadID int64
	subject  string
	sessions []silentCandidate
}

// clampSilentThreshold bounds the threshold_min parameter to [5, 1440].
func clampSilentThreshold(v int) int {
	if v < 5 {
		return 5
	}
	if v > 1440 {
		return 1440
	}
	return v
}

// loadSilentCandidates runs the silent-sessions query and applies the
// waiting-human skip and the silence threshold.
func (rt *Router) loadSilentCandidates(ctx context.Context, userID int64, now time.Time, thresholdMin int) ([]silentCandidate, error) {
	rows, err := rt.deps.DB.Query(ctx, `
			SELECT t.id, t.subject, s.id, s.code, a.name || '@' || m.name, s.role,
			       s.started_at,
			       MAX(CASE WHEN tp.session_id IS NOT NULL THEN tp.joined_at END) AS joined_at,
			       (SELECT MAX(msg.created_at)
			        FROM messages msg
			        WHERE msg.thread_id = t.id
			          AND msg.author_session = s.id
			          AND msg.kind IN ('message', 'request')
			          AND msg.deleted_at IS NULL) AS last_message_at,
			       (SELECT MAX(msg.created_at)
			        FROM messages msg
			        JOIN agents ha ON ha.id = msg.author_agent
			        WHERE msg.thread_id = t.id
			          AND ha.agent_type IN ('human', 'humain')
			          AND msg.kind IN ('message', 'request')
			          AND msg.deleted_at IS NULL) AS last_human_at,
			       EXISTS (
			           SELECT 1
			           FROM messages msg
			           JOIN request_statuses rs ON rs.message_id = msg.id
			           JOIN agents ha ON ha.id = rs.agent_id AND ha.agent_type IN ('human', 'humain')
			           WHERE msg.thread_id = t.id
			             AND msg.author_session = s.id
			             AND msg.kind = 'request'
			             AND msg.deleted_at IS NULL
			             AND msg.withdrawn_at IS NULL
			             AND rs.done_at IS NULL
			       ) AS waiting_human
			FROM thread_participants tp
			JOIN threads t ON t.id = tp.thread_id
			JOIN agents a ON a.id = tp.agent_id AND a.agent_type NOT IN ('human', 'humain')
			JOIN machines m ON m.id = a.machine_id
			JOIN sessions s ON s.agent_id = a.id
			  AND s.ended_at IS NULL
			  AND (s.id = tp.session_id OR (tp.session_id IS NULL AND EXISTS (
			      SELECT 1 FROM messages m2 WHERE m2.thread_id = t.id AND m2.author_session = s.id
			  )))
			WHERE t.state = 'open'
			  AND t.archived_at IS NULL
			  AND m.owner_user_id = $1
			GROUP BY t.id, t.subject, s.id, s.code, a.name, m.name, s.role, s.started_at
			ORDER BY t.id ASC, s.id ASC
			LIMIT 500
		`, userID)
	if err != nil {
		return nil, fmt.Errorf("query silent sessions: %w", err)
	}
	defer rows.Close()

	candidates := make([]silentCandidate, 0)
	for rows.Next() {
		var (
			tid, sid      int64
			subject, code string
			handle        string
			role          *string
			startedAt     time.Time
			joinedAt      *time.Time
			lastMsgAt     *time.Time
			lastHumanAt   *time.Time
			waitingHuman  bool
		)
		if err := rows.Scan(
			&tid, &subject, &sid, &code, &handle, &role,
			&startedAt, &joinedAt, &lastMsgAt, &lastHumanAt, &waitingHuman,
		); err != nil {
			return nil, fmt.Errorf("scan silent session: %w", err)
		}
		if waitingHuman {
			continue
		}
		ref := startedAt
		if joinedAt != nil && joinedAt.After(ref) {
			ref = *joinedAt
		}
		if lastMsgAt != nil && lastMsgAt.After(ref) {
			ref = *lastMsgAt
		}
		if lastHumanAt != nil && lastHumanAt.After(ref) {
			ref = *lastHumanAt
		}
		silentMin := int(now.Sub(ref).Minutes())
		if silentMin < thresholdMin {
			continue
		}
		candidates = append(candidates, silentCandidate{
			threadID:      tid,
			subject:       subject,
			sessionID:     sid,
			code:          code,
			handle:        handle,
			role:          role,
			silentMin:     silentMin,
			lastMessageAt: lastMsgAt,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate silent sessions: %w", err)
	}
	return candidates, nil
}

// groupSilentByThread groups the candidates per thread, sessions sorted by
// descending silence then id, groups by their most silent session then thread.
func groupSilentByThread(candidates []silentCandidate) []*silentThreadGroup {
	byThread := make(map[int64]*silentThreadGroup)
	for _, c := range candidates {
		g, ok := byThread[c.threadID]
		if !ok {
			g = &silentThreadGroup{threadID: c.threadID, subject: c.subject}
			byThread[c.threadID] = g
		}
		g.sessions = append(g.sessions, c)
	}
	groups := make([]*silentThreadGroup, 0, len(byThread))
	for _, g := range byThread {
		sort.Slice(g.sessions, func(i, j int) bool {
			if g.sessions[i].silentMin != g.sessions[j].silentMin {
				return g.sessions[i].silentMin > g.sessions[j].silentMin
			}
			return g.sessions[i].sessionID < g.sessions[j].sessionID
		})
		groups = append(groups, g)
	}
	sort.Slice(groups, func(i, j int) bool {
		if groups[i].sessions[0].silentMin != groups[j].sessions[0].silentMin {
			return groups[i].sessions[0].silentMin > groups[j].sessions[0].silentMin
		}
		return groups[i].threadID < groups[j].threadID
	})
	return groups
}

// silentSessionItem builds one session entry of a silent-thread group.
func silentSessionItem(c silentCandidate, presMap map[int64]ports.SessionPresence, sessSpaces map[int64]domain.SpaceSet) silentSessionJSON {
	var lastMsg *string
	if c.lastMessageAt != nil {
		lastMsg = ptrOf(c.lastMessageAt.UTC().Format(time.RFC3339Nano))
	}
	var presence *string
	inTurn := false
	if p, ok := presMap[c.sessionID]; ok {
		if p.Presence != "" {
			presence = ptrOf(p.Presence)
		}
		if p.PulseState == "alive_busy" || (p.InTurn != nil && *p.InTurn) {
			inTurn = true
		}
	}
	item := silentSessionJSON{
		Address:       c.handle + "#" + c.code,
		Code:          c.code,
		Handle:        c.handle,
		InTurn:        inTurn,
		LastMessageAt: lastMsg,
		Presence:      presence,
		Role:          derefStrPtr(c.role),
		SessionID:     c.sessionID,
		SilentMin:     c.silentMin,
	}
	item.setSpaces(sessSpaces[c.sessionID])
	return item
}

func (rt *Router) handleUISilentSessions(w http.ResponseWriter, r *http.Request) {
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
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	thresholdMin := clampSilentThreshold(queryInt(r, "threshold_min", 30))
	now := rt.deps.Clock.Now().UTC()
	threadsOut := make([]silentThreadJSON, 0)
	totalSessions := 0

	candidates, err := rt.loadSilentCandidates(r.Context(), actor.UserID, now, thresholdMin)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	sessionIDSet := make(map[int64]struct{})
	for _, c := range candidates {
		sessionIDSet[c.sessionID] = struct{}{}
	}
	sessIDs := make([]int64, 0, len(sessionIDSet))
	for sid := range sessionIDSet {
		sessIDs = append(sessIDs, sid)
	}
	presMap := make(map[int64]ports.SessionPresence)
	if rt.deps.Ephemeral != nil && len(sessIDs) > 0 {
		if loaded, pErr := rt.deps.Ephemeral.GetPresences(r.Context(), sessIDs); pErr == nil && loaded != nil {
			presMap = loaded
		}
	}
	sessSpaces := rt.loadSessionSpaces(r.Context(), actor.UserID, sessIDs)
	groups := groupSilentByThread(candidates)
	groupThreadIDs := make([]int64, 0, len(groups))
	for _, g := range groups {
		groupThreadIDs = append(groupThreadIDs, g.threadID)
	}
	threadContexts := rt.loadThreadContexts(r.Context(), actor.UserID, groupThreadIDs)

	for _, g := range groups {
		sessItems := make([]silentSessionJSON, 0, len(g.sessions))
		for _, c := range g.sessions {
			sessItems = append(sessItems, silentSessionItem(c, presMap, sessSpaces))
			totalSessions++
		}
		thread := silentThreadJSON{Sessions: sessItems, Subject: g.subject, ThreadID: g.threadID}
		thread.setSpaces(threadContexts[g.threadID].spaces)
		threadsOut = append(threadsOut, thread)
	}

	// The work/personal context filter: the other context's threads and sessions leave.
	threadsOut, totalSessions = filterSilentThreadsByContext(threadsOut, contextMode)
	WriteJSON(w, http.StatusOK, silentSessionsResponse{Sessions: totalSessions, Threads: threadsOut, ThresholdMin: thresholdMin})
}
