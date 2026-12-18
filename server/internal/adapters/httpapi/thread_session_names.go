package httpapi

import (
	"context"
)

// sessionNames gives, by reference handle#code, the current name of the
// sessions the system lines of a thread designate: its own, else that of the
// session that took it over. Only a session of an owner present in the thread,
// whose agent and machine match the reference, gets a name.
func (rt *Router) sessionNames(ctx context.Context, threadID int64, refs map[string]string) map[string]string {
	if len(refs) == 0 || rt.deps.DB == nil {
		return nil
	}
	codes := make([]string, 0, len(refs))
	for _, code := range refs {
		codes = append(codes, code)
	}
	rows, err := rt.deps.DB.Query(ctx, `
		WITH RECURSIVE owners AS (
			SELECT owner_user_id AS user_id FROM threads WHERE id = $1 AND owner_user_id IS NOT NULL
			UNION
			SELECT COALESCE(a.user_id, m.owner_user_id)
			FROM thread_participants tp
			JOIN agents a ON a.id = tp.agent_id
			JOIN machines m ON m.id = a.machine_id
			WHERE tp.thread_id = $1
		), chain(ref, owner_id, session_id, depth) AS (
			SELECT a.name || '@' || m.name || '#' || s.code, m.owner_user_id, s.id, 0
			FROM sessions s
			JOIN agents a ON a.id = s.agent_id
			JOIN machines m ON m.id = a.machine_id
			WHERE s.code = ANY($2::text[])
			  AND m.owner_user_id IN (SELECT user_id FROM owners)
			UNION ALL
			SELECT c.ref, c.owner_id, h.successor_session_id, c.depth + 1
			FROM chain c
			JOIN sessions s ON s.id = c.session_id AND COALESCE(btrim(s.role), '') = ''
			JOIN handoffs h ON h.session_id = c.session_id
			 AND h.state = 'done' AND h.successor_session_id IS NOT NULL
			WHERE c.depth < 20
		)
		SELECT c.ref, btrim(s.role)
		FROM chain c
		JOIN sessions s ON s.id = c.session_id
		JOIN agents a ON a.id = s.agent_id
		JOIN machines m ON m.id = a.machine_id AND m.owner_user_id = c.owner_id
		WHERE COALESCE(btrim(s.role), '') <> ''
	`, threadID, codes)
	if err != nil {
		rt.deps.Logger.WarnContext(ctx, "session names of system lines", "error", err)
		return nil
	}
	defer rows.Close()
	names := map[string]string{}
	for rows.Next() {
		var ref, name string
		if rows.Scan(&ref, &name) == nil && refs[ref] != "" {
			names[ref] = name
		}
	}
	return names
}
