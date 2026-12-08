package httpapi

import (
	"context"
	"sort"

	"agora/server/internal/domain"
)

// threadContext is what the work/personal context filter needs to know about a thread,
// derived at read time (nothing is stored): the projects its sessions worked in, the
// tags derived from them, and whether the human is awaited there.
type threadContext struct {
	tags     []string
	projects []string
	awaitsMe bool
	myWakeup bool
}

// loadThreadContexts derives, for each thread, the projects (repositories owned by the
// user) of every session that ever worked in it: the authors of its messages, the session
// that opened it and its current participants. Participants alone are not enough: a
// session that ends is removed from its threads, while its messages keep their author.
// A session's project is resolved like a thread participant's (`loadProjectIndex`: link,
// remote through host and key aliases, presences, agent repository name); a merged
// project counts as the project it was merged into. Foreign repositories (team threads)
// are ignored, so nothing leaks from another user's projects.
//
// It also reports whether the user's human is awaited in the thread (an open request or
// question addressed to them, the same rule as "For you") and whether the human set an
// active wake-up there: the interface never hides such a thread.
func (rt *Router) loadThreadContexts(ctx context.Context, userID int64, threadIDs []int64) map[int64]threadContext {
	out := make(map[int64]threadContext, len(threadIDs))
	if rt.deps.DB == nil || userID <= 0 || len(threadIDs) == 0 {
		return out
	}

	idx := rt.loadProjectIndex(ctx, userID)
	projects := make(map[int64]map[int64]domain.ProjectIndexRepo)
	if rows, err := rt.deps.DB.Query(ctx, `
		WITH src AS (
		    SELECT m.thread_id AS tid, m.author_session AS sid
		    FROM messages m
		    WHERE m.thread_id = ANY($1::bigint[]) AND m.author_session IS NOT NULL
		    UNION
		    SELECT t.id, t.created_session
		    FROM threads t
		    WHERE t.id = ANY($1::bigint[]) AND t.created_session IS NOT NULL
		    UNION
		    SELECT tp.thread_id, tp.session_id
		    FROM thread_participants tp
		    WHERE tp.thread_id = ANY($1::bigint[]) AND tp.session_id IS NOT NULL
		)
		SELECT DISTINCT src.tid, `+sessionProjectColumnsSQL+`
		FROM src
		JOIN sessions s ON s.id = src.sid
		`+sessionProjectJoinsSQL+`
	`, threadIDs); err == nil {
		defer rows.Close()
		for rows.Next() {
			var tid int64
			var sp sessionProjectRow
			if err := rows.Scan(append([]any{&tid}, sp.dest()...)...); err != nil {
				continue
			}
			p, ok := sp.resolve(userID, idx)
			if !ok {
				continue
			}
			if projects[tid] == nil {
				projects[tid] = make(map[int64]domain.ProjectIndexRepo)
			}
			projects[tid][p.ID] = p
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
		byRepo := projects[tid]
		tagLists := make([][]string, 0, len(byRepo))
		names := make([]string, 0, len(byRepo))
		for _, p := range byRepo {
			tagLists = append(tagLists, p.ContextTags)
			names = append(names, p.DisplayName)
		}
		sort.Strings(names)
		out[tid] = threadContext{
			tags:     domain.ThreadContextTags(tagLists),
			projects: names,
			awaitsMe: awaits[tid],
			myWakeup: wakeups[tid],
		}
	}
	return out
}

// threadContextJSON is the context part of a thread's list item and detail.
func threadContextJSON(c threadContext) map[string]any {
	tags := c.tags
	if tags == nil {
		tags = []string{}
	}
	projects := c.projects
	if projects == nil {
		projects = []string{}
	}
	return map[string]any{
		"context_tags":     tags,
		"context_projects": projects,
		"awaits_me":        c.awaitsMe,
		"my_wakeup":        c.myWakeup,
	}
}

// addOverviewContexts gives the Network view what the work/personal context filter needs:
// each session its project's `context_tags` (resolved by `loadProjectIndex`, the user's own
// projects only, a merged project counting as the one it was merged into; none otherwise), and each thread its
// context (`context_tags`, `context_projects`, `awaits_me`, `my_wakeup`).
func (rt *Router) addOverviewContexts(ctx context.Context, userID int64, sessions, threads []map[string]any) {
	sessionIDs := make([]int64, 0, len(sessions))
	for _, s := range sessions {
		if id, ok := s["session_id"].(int64); ok {
			sessionIDs = append(sessionIDs, id)
		}
	}
	tagsBySession := make(map[int64][]string, len(sessionIDs))
	if rt.deps.DB != nil && userID > 0 && len(sessionIDs) > 0 {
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
					tagsBySession[sid] = domain.ThreadContextTags([][]string{p.ContextTags})
				}
			}
		}
	}
	for _, s := range sessions {
		id, _ := s["session_id"].(int64)
		tags := tagsBySession[id]
		if tags == nil {
			tags = []string{}
		}
		s["context_tags"] = tags
	}

	threadIDs := make([]int64, 0, len(threads))
	for _, t := range threads {
		if id, ok := t["id"].(int64); ok {
			threadIDs = append(threadIDs, id)
		}
	}
	contexts := rt.loadThreadContexts(ctx, userID, threadIDs)
	for _, t := range threads {
		id, _ := t["id"].(int64)
		for k, v := range threadContextJSON(contexts[id]) {
			t[k] = v
		}
	}
}
