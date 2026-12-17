package httpapi

import (
	"context"
	"fmt"
	"net/http"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/shared/apiv3"
)

func (rt *Router) teamContexts() ports.TeamContextRepository {
	if rt.deps.TeamContexts != nil {
		return rt.deps.TeamContexts
	}
	if rt.deps.UI != nil {
		return rt.deps.UI.TeamContexts()
	}
	return nil
}

func (rt *Router) loadTeamContextTagsByIDs(ctx context.Context, teamIDs []int64) (map[int64][]string, error) {
	if len(teamIDs) == 0 {
		return map[int64][]string{}, nil
	}
	tc := rt.teamContexts()
	if tc == nil {
		return map[int64][]string{}, nil
	}
	return tc.TeamContextTagsByIDs(ctx, teamIDs)
}

// threadContext is what the space filter needs to know about a thread,
// derived at read time (nothing is stored): the projects its sessions worked in, the
// spaces derived from them, and whether the human is awaited there.
type threadContext struct {
	spaces   domain.SpaceSet
	projects []string
	awaitsMe bool
	myWakeup bool
}

// loadThreadContexts derives, for each thread, the projects (repositories owned by the
// user) of its sessions: active agent participants (`thread_participants` whose session has
// not ended) decide alone whenever the thread has any, even when none of them resolves to
// one of the user's projects (the thread then stays untagged); historical sessions (message
// authors, opening session, ended participants) decide only when the thread has no active
// agent participant (e.g. closed threads). See `domain.DeriveThreadContext`. A team's own
// context tags (`teams.context_tags`) play no part: only projects tag a thread.
// A session's project is resolved like a thread participant's (`loadProjectIndex`: link,
// remote through host and key aliases, presences, agent repository name); a merged
// project counts as the project it was merged into. Foreign repositories (team threads)
// are ignored, so nothing leaks from another user's projects.
//
// It also reports whether the user's human is awaited in the thread (an open request or
// question addressed to them, the same rule as "For you") and whether the human set an
// active wake-up there: the interface never hides such a thread.
func (rt *Router) loadThreadContexts(ctx context.Context, userID int64, threadIDs []int64) map[int64]threadContext {
	if rt.deps.DB == nil || userID <= 0 || len(threadIDs) == 0 {
		return make(map[int64]threadContext)
	}
	return rt.loadThreadContextsWith(ctx, userID, threadIDs, rt.loadProjectIndex(ctx, userID))
}

// loadThreadContextsWith is loadThreadContexts with a project index the caller already built
// for this request.
func (rt *Router) loadThreadContextsWith(ctx context.Context, userID int64, threadIDs []int64, idx *domain.ProjectIndex) map[int64]threadContext {
	out := make(map[int64]threadContext, len(threadIDs))
	if rt.deps.DB == nil || userID <= 0 || len(threadIDs) == 0 {
		return out
	}

	currentProjects := make(map[int64][]domain.ProjectIndexRepo)
	historyProjects := make(map[int64][]domain.ProjectIndexRepo)
	hasCurrent := make(map[int64]bool)
	if rows, err := rt.deps.DB.Query(ctx, `
		WITH src AS (
		    SELECT tp.thread_id AS tid, tp.session_id AS sid, (s.ended_at IS NULL) AS is_current
		    FROM thread_participants tp
		    JOIN sessions s ON s.id = tp.session_id
		    WHERE tp.thread_id = ANY($1::bigint[]) AND tp.session_id IS NOT NULL
		    UNION ALL
		    SELECT m.thread_id AS tid, m.author_session AS sid, FALSE AS is_current
		    FROM messages m
		    WHERE m.thread_id = ANY($1::bigint[]) AND m.author_session IS NOT NULL
		    UNION ALL
		    SELECT t.id AS tid, t.created_session AS sid, FALSE AS is_current
		    FROM threads t
		    WHERE t.id = ANY($1::bigint[]) AND t.created_session IS NOT NULL
		),
		dedup AS (
		    SELECT tid, sid, bool_or(is_current) AS is_current
		    FROM src
		    GROUP BY tid, sid
		)
		SELECT dedup.tid, dedup.is_current, spa.agent_type IN ('human', 'humain'), `+sessionProjectColumnsSQL+`
		FROM dedup
		JOIN sessions s ON s.id = dedup.sid
		`+sessionProjectJoinsSQL+`
	`, threadIDs); err == nil {
		defer rows.Close()
		for rows.Next() {
			var tid int64
			var isCurrent, isHuman bool
			var sp sessionProjectRow
			if err := rows.Scan(append([]any{&tid, &isCurrent, &isHuman}, sp.dest()...)...); err != nil {
				continue
			}
			if isCurrent && !isHuman {
				hasCurrent[tid] = true
			}
			p, ok := sp.resolve(userID, idx)
			if !ok {
				continue
			}
			if isCurrent {
				currentProjects[tid] = append(currentProjects[tid], p)
			}
			historyProjects[tid] = append(historyProjects[tid], p)
		}
	}

	awaits := make(map[int64]bool)
	if rows, err := rt.deps.DB.Query(ctx, `
		SELECT DISTINCT m.thread_id
		FROM messages m
		JOIN threads t ON t.id = m.thread_id
		JOIN request_statuses rs ON rs.message_id = m.id
		JOIN agents ta ON ta.id = rs.agent_id
		WHERE m.thread_id = ANY($1::bigint[])
		  AND m.kind = 'request'
		  AND m.deleted_at IS NULL
		  AND m.withdrawn_at IS NULL
		  AND t.state = 'open'
		  AND rs.done_at IS NULL
		  AND ta.agent_type IN ('human', 'humain')
		  AND (ta.user_id = $2 OR (t.owner_user_id = $2 AND ta.user_id IS NULL))
	`, threadIDs, userID); err == nil {
		defer rows.Close()
		for rows.Next() {
			var tid int64
			if err := rows.Scan(&tid); err == nil {
				awaits[tid] = true
			}
		}
	}

	wakeups := make(map[int64]bool)
	if rows, err := rt.deps.DB.Query(ctx, `
		SELECT DISTINCT w.thread_id
		FROM wakeups w
		JOIN agents a ON a.id = w.set_by_agent
		WHERE w.thread_id = ANY($1::bigint[])
		  AND w.state = 'active'
		  AND a.agent_type IN ('human', 'humain')
		  AND a.user_id = $2
	`, threadIDs, userID); err == nil {
		defer rows.Close()
		for rows.Next() {
			var tid int64
			if err := rows.Scan(&tid); err == nil {
				wakeups[tid] = true
			}
		}
	}

	for _, tid := range threadIDs {
		spaces, names := domain.DeriveThreadContext(currentProjects[tid], historyProjects[tid], hasCurrent[tid])
		out[tid] = threadContext{
			spaces:   spaces,
			projects: names,
			awaitsMe: awaits[tid],
			myWakeup: wakeups[tid],
		}
	}
	return out
}

// contextModeParam reads the `context` query parameter of a list request: empty
// or `all` means no filter; otherwise it must be a well-formed space key owned
// by the authenticated user. Malformed or unknown keys return 422 invalid_field.
func (rt *Router) contextModeParam(r *http.Request) (string, error) {
	raw := r.URL.Query().Get("context")
	mode, ok := domain.ParseSpaceMode(raw)
	if !ok {
		return "", domain.InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("Unknown context filter %q.", raw),
			"Use context=all or a valid space key from GET /api/v3/ui/spaces.",
			apiv3.FieldProblem{Name: "context", Problem: "must be 'all' or a valid space key"},
		)
	}
	if mode == domain.SpaceKeyAll {
		return domain.SpaceKeyAll, nil
	}
	actor, _ := ActorFromContext(r.Context())
	if rt.deps.DB != nil && actor.UserID > 0 {
		var exists bool
		if err := rt.deps.DB.QueryRow(r.Context(), `
			SELECT EXISTS(SELECT 1 FROM spaces WHERE owner_user_id = $1 AND key = $2)
		`, actor.UserID, mode).Scan(&exists); err != nil {
			return "", fmt.Errorf("check space %q: %w", mode, err)
		}
		if !exists {
			return "", domain.InvalidInput(
				apiv3.CodeInvalidField,
				fmt.Sprintf("Unknown space %q.", mode),
				"Use context=all or a space key returned by GET /api/v3/ui/spaces.",
				apiv3.FieldProblem{Name: "context", Problem: "unknown space key"},
			)
		}
	}
	return mode, nil
}

// threadContextJSON is the context part of a thread's list item and detail.
func threadContextJSON(c threadContext) map[string]any {
	projects := c.projects
	if projects == nil {
		projects = []string{}
	}
	return map[string]any{
		"spaces":           nonNilStrings(c.spaces.Keys),
		"all_spaces":       c.spaces.AllSpaces,
		"context_projects": projects,
		"awaits_me":        c.awaitsMe,
		"my_wakeup":        c.myWakeup,
	}
}

// nonNilContextTags returns a non-nil slice so JSON always serializes `[]` rather than `null`.
func nonNilContextTags(tags []string) []string {
	if tags == nil {
		return []string{}
	}
	return tags
}

// addOverviewContexts gives the Network view what the work/personal context filter needs:
// each own session its project's `context_tags` (resolved by `loadProjectIndex`, the user's own
// projects only, a merged project counting as the one it was merged into; none otherwise), each
// foreign session its context derived from the threads it takes part in (a team's own tags play
// no part), and each thread its context (`context_tags`, `context_projects`, `awaits_me`,
// `my_wakeup`).
func (rt *Router) addOverviewContexts(ctx context.Context, userID int64, sessions []uiOverviewSession, threads []uiOverviewThread) {
	contexts, threadIDsByCode := rt.addOverviewThreadContexts(ctx, userID, threads)
	rt.addOverviewSessionContexts(ctx, userID, sessions, contexts, threadIDsByCode)
}

// addOverviewThreadContexts derives each thread's context and indexes the threads by the
// codes of their session lines and members.
func (rt *Router) addOverviewThreadContexts(ctx context.Context, userID int64, threads []uiOverviewThread) (map[int64]threadContext, map[string][]int64) {
	threadIDs := make([]int64, 0, len(threads))
	for _, t := range threads {
		threadIDs = append(threadIDs, t.ID)
	}
	contexts := rt.loadThreadContexts(ctx, userID, threadIDs)
	threadIDsByCode := make(map[string][]int64)
	for i := range threads {
		t := &threads[i]
		setThreadContextFields(t, contexts[t.ID])
		if t.ID <= 0 {
			continue
		}
		for _, p := range t.Sessions {
			if p.Code != "" {
				threadIDsByCode[p.Code] = append(threadIDsByCode[p.Code], t.ID)
			}
		}
		for _, code := range t.Members {
			if code != "" {
				threadIDsByCode[code] = append(threadIDsByCode[code], t.ID)
			}
		}
	}
	return contexts, threadIDsByCode
}

// addOverviewSessionContexts attaches each session's derived `spaces`: the user's own project
// for their own sessions, the union of the threads' contexts for a foreign session.
func (rt *Router) addOverviewSessionContexts(ctx context.Context, userID int64, sessions []uiOverviewSession, contexts map[int64]threadContext, threadIDsByCode map[string][]int64) {
	sessionIDs := make([]int64, 0, len(sessions))
	for _, s := range sessions {
		sessionIDs = append(sessionIDs, s.SessionID)
	}
	spacesBySession := rt.loadOverviewSessionSpaces(ctx, userID, sessionIDs)
	for i := range sessions {
		s := &sessions[i]
		if !s.IsMine {
			setOverviewSessionSpaces(s, domain.ForeignSessionSpaceSet(overviewSessionAffiliations(s, contexts, threadIDsByCode)))
			continue
		}
		setOverviewSessionSpaces(s, spacesBySession[s.SessionID])
	}
}

// loadOverviewSessionSpaces resolves each session's own project space set.
func (rt *Router) loadOverviewSessionSpaces(ctx context.Context, userID int64, sessionIDs []int64) map[int64]domain.SpaceSet {
	spacesBySession := make(map[int64]domain.SpaceSet, len(sessionIDs))
	if rt.deps.DB == nil || userID <= 0 || len(sessionIDs) == 0 {
		return spacesBySession
	}
	idx := rt.loadProjectIndex(ctx, userID)
	if rows, err := rt.deps.DB.Query(ctx, `
		SELECT s.id, `+sessionProjectColumnsSQL+`
		FROM sessions s
		`+sessionProjectJoinsSQL+`
		WHERE s.id = ANY($1::bigint[])
	`, sessionIDs); err == nil {
		defer rows.Close()
		for rows.Next() {
			var sid int64
			var sp sessionProjectRow
			if err := rows.Scan(append([]any{&sid}, sp.dest()...)...); err != nil {
				continue
			}
			if p, ok := sp.resolve(userID, idx); ok {
				spacesBySession[sid] = domain.SpaceSet{
					Keys:      domain.UnionSpaceKeys([][]string{p.Spaces}),
					AllSpaces: p.AllSpaces,
				}
			}
		}
	}
	return spacesBySession
}

// overviewSessionAffiliations lists the contexts of the threads a foreign session takes
// part in (its own thread lines, its code, its handoff codes).
func overviewSessionAffiliations(s *uiOverviewSession, contexts map[int64]threadContext, threadIDsByCode map[string][]int64) []domain.SpaceSet {
	var affiliations []domain.SpaceSet
	seenTh := make(map[int64]struct{})
	addThread := func(tid int64) {
		if tid <= 0 {
			return
		}
		if _, dup := seenTh[tid]; dup {
			return
		}
		seenTh[tid] = struct{}{}
		affiliations = append(affiliations, contexts[tid].spaces)
	}
	for _, tr := range s.Threads {
		addThread(tr.ThreadID)
	}
	if s.Code != "" {
		for _, tid := range threadIDsByCode[s.Code] {
			addThread(tid)
		}
	}
	for _, hc := range s.HandoffCodes {
		for _, tid := range threadIDsByCode[hc] {
			addThread(tid)
		}
	}
	return affiliations
}

// setThreadContextFields is the typed twin of the threadContextJSON merge: the
// same five keys, with the same non-nil defaults.
func setThreadContextFields(t *uiOverviewThread, c threadContext) {
	projects := c.projects
	if projects == nil {
		projects = []string{}
	}
	t.Spaces = nonNilStrings(c.spaces.Keys)
	t.AllSpaces = c.spaces.AllSpaces
	t.ContextProjects = projects
	t.AwaitsMe = c.awaitsMe
	t.MyWakeup = c.myWakeup
}

// setOverviewSessionSpaces is the typed twin of setItemSpaces for overview sessions.
func setOverviewSessionSpaces(s *uiOverviewSession, set domain.SpaceSet) {
	s.Spaces = nonNilStrings(set.Keys)
	s.AllSpaces = set.AllSpaces
}
