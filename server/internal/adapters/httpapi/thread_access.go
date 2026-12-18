package httpapi

import (
	"fmt"
	"strings"
	"time"
)

func normalizeAccessV3(access string) string {
	switch strings.ToLower(strings.TrimSpace(access)) {
	case "", "libre", "free", "open":
		return "free"
	default:
		return access
	}
}

func computeThreadTier(lastActivity time.Time, now time.Time) string {
	age := now.Sub(lastActivity)
	if age <= 10*time.Minute {
		return "fresh"
	}
	if age <= 60*time.Minute {
		return "warm"
	}
	return "cold"
}

// userSeesThreadSQL returns a SQL predicate enforcing personal ownership,
// team_visibility='participants', human participant membership, and Rule 12
// (machine owner visibility only for admitted liaison participations).
func userSeesThreadSQL(alias, userParam string) string {
	return fmt.Sprintf(`(
		(%[1]s.scope = 'personal' AND %[1]s.owner_user_id = %[2]s)
		OR (
			%[1]s.scope = 'team'
			AND %[1]s.team_id IS NOT NULL
			AND (
				(COALESCE(%[1]s.team_visibility, 'team') = 'team' AND EXISTS (
					SELECT 1
					FROM team_members tm
					JOIN teams team ON team.id = tm.team_id
					LEFT JOIN memberships mb ON mb.organization_id = team.organization_id AND mb.user_id = tm.user_id
					WHERE tm.team_id = %[1]s.team_id
					  AND tm.user_id = %[2]s
					  AND COALESCE(mb.role, 'member') <> 'guest'
				))
				OR EXISTS (
					SELECT 1
					FROM thread_participants tp
					JOIN agents pa ON pa.id = tp.agent_id
					JOIN team_members tm ON tm.team_id = %[1]s.team_id AND tm.user_id = %[2]s
					WHERE tp.thread_id = %[1]s.id
					  AND pa.agent_type IN ('human', 'humain')
					  AND pa.user_id = %[2]s
				)
				OR EXISTS (
					SELECT 1
					FROM thread_participants tp
					JOIN agents pa ON pa.id = tp.agent_id
					JOIN machines pm ON pm.id = pa.machine_id
					JOIN availabilities av ON av.agent_id = pa.id
					                       AND av.team_id = %[1]s.team_id
					                       AND av.liaison_session_id = tp.session_id
					                       AND av.revoked_at IS NULL
					                       AND (av.expires_at IS NULL OR av.expires_at > now())
					JOIN team_members tm ON tm.team_id = %[1]s.team_id AND tm.user_id = pm.owner_user_id
					JOIN teams team ON team.id = tm.team_id
					LEFT JOIN memberships mb ON mb.organization_id = team.organization_id AND mb.user_id = tm.user_id
					WHERE tp.thread_id = %[1]s.id
					  AND pa.agent_type NOT IN ('human', 'humain')
					  AND pm.owner_user_id = %[2]s
					  AND tp.session_id IS NOT NULL
					  AND COALESCE(mb.role, 'member') <> 'guest'
				)
			)
		)
	)`, alias, userParam)
}
