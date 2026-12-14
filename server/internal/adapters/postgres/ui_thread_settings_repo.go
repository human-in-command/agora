package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

var _ ports.UIThreadSettingsRepository = (*UIRepo)(nil)

// uiUserSeesThreadSQL mirrors httpapi.userSeesThreadSQL for UI thread-settings
// mutations that join against visible threads.
func uiUserSeesThreadSQL(alias, userParam string) string {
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

func (r *UIRepo) PinThread(ctx context.Context, userID, threadID int64, now time.Time) (bool, error) {
	var existed bool
	_ = r.q(ctx).QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM thread_pins WHERE user_id = $1 AND thread_id = $2 AND kind = 'pin')`, userID, threadID).Scan(&existed)
	_, err := r.q(ctx).Exec(ctx, `
		INSERT INTO thread_pins (user_id, thread_id, kind, note, pinned_at)
		VALUES ($1, $2, 'pin', NULL, $3)
		ON CONFLICT (user_id, thread_id) DO UPDATE SET kind = 'pin', note = NULL
	`, userID, threadID, now)
	if err != nil {
		return false, fmt.Errorf("pin thread %d: %w", threadID, err)
	}
	return existed, nil
}

func (r *UIRepo) SetThreadPinMark(ctx context.Context, userID, threadID int64, kind string, note *string, now time.Time) (time.Time, error) {
	var pinnedAt time.Time
	err := r.q(ctx).QueryRow(ctx, `
		INSERT INTO thread_pins (user_id, thread_id, kind, note, pinned_at)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (user_id, thread_id) DO UPDATE
		SET kind = EXCLUDED.kind,
		    note = EXCLUDED.note,
		    pinned_at = CASE WHEN thread_pins.kind = EXCLUDED.kind THEN thread_pins.pinned_at ELSE EXCLUDED.pinned_at END
		RETURNING pinned_at
	`, userID, threadID, kind, note, now).Scan(&pinnedAt)
	if err != nil {
		return time.Time{}, fmt.Errorf("set thread pin %d: %w", threadID, err)
	}
	return pinnedAt, nil
}

func (r *UIRepo) UnpinThread(ctx context.Context, userID, threadID int64) error {
	if _, err := r.q(ctx).Exec(ctx, `DELETE FROM thread_pins WHERE user_id = $1 AND thread_id = $2`, userID, threadID); err != nil {
		return fmt.Errorf("unpin thread %d: %w", threadID, err)
	}
	return nil
}

func (r *UIRepo) UpdateThreadAccess(ctx context.Context, threadID int64, access string) error {
	if _, err := r.q(ctx).Exec(ctx, `UPDATE threads SET access = $1 WHERE id = $2`, access, threadID); err != nil {
		return fmt.Errorf("update thread access %d: %w", threadID, err)
	}
	return nil
}

func (r *UIRepo) IsAgentThreadParticipant(ctx context.Context, threadID, agentID int64) (bool, error) {
	var isParticipant bool
	if err := r.q(ctx).QueryRow(ctx, `
		SELECT EXISTS(SELECT 1 FROM thread_participants WHERE thread_id = $1 AND agent_id = $2)
	`, threadID, agentID).Scan(&isParticipant); err != nil {
		return false, fmt.Errorf("check thread %d participation: %w", threadID, err)
	}
	return isParticipant, nil
}

func (r *UIRepo) OpenThreadToTeam(ctx context.Context, threadID int64) error {
	if _, err := r.q(ctx).Exec(ctx, `UPDATE threads SET team_visibility = 'team' WHERE id = $1`, threadID); err != nil {
		return fmt.Errorf("open thread %d to team: %w", threadID, err)
	}
	return nil
}

func (r *UIRepo) SetRepoColorSlot(ctx context.Context, ownerUserID int64, repo string, slot int, setBy string, now time.Time) error {
	_, err := r.q(ctx).Exec(ctx, `
		INSERT INTO repo_colors (owner_user_id, repo, slot, color, set_by, set_at)
		VALUES ($1, $2, $3, NULL, $4, $5)
		ON CONFLICT (owner_user_id, repo) DO UPDATE
		SET slot = EXCLUDED.slot,
		    color = NULL,
		    set_by = EXCLUDED.set_by,
		    set_at = EXCLUDED.set_at
	`, ownerUserID, repo, slot, setBy, now)
	if err != nil {
		return fmt.Errorf("persist network color for %q: %w", repo, err)
	}
	return nil
}

func (r *UIRepo) fallbackRepoColorSlot(ctx context.Context, ownerUserID int64, paletteSize int) int {
	usage := make([]int, paletteSize)
	rows, qErr := r.q(ctx).Query(ctx, `
		SELECT slot FROM repo_colors WHERE owner_user_id = $1
	`, ownerUserID)
	if qErr == nil {
		defer rows.Close()
		for rows.Next() {
			var s int
			if rows.Scan(&s) == nil && s >= 0 {
				usage[s%paletteSize]++
			}
		}
		_ = rows.Err()
	}
	fallbackSlot := 0
	for i := 1; i < paletteSize; i++ {
		if usage[i] < usage[fallbackSlot] {
			fallbackSlot = i
		}
	}
	return fallbackSlot
}

func (r *UIRepo) SetRepoCustomColor(ctx context.Context, ownerUserID int64, repo, hexColor, setBy string, now time.Time, paletteSize int) error {
	fallbackSlot := r.fallbackRepoColorSlot(ctx, ownerUserID, paletteSize)
	_, err := r.q(ctx).Exec(ctx, `
		INSERT INTO repo_colors (owner_user_id, repo, slot, color, set_by, set_at)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (owner_user_id, repo) DO UPDATE
		SET color = EXCLUDED.color,
		    set_by = EXCLUDED.set_by,
		    set_at = EXCLUDED.set_at
	`, ownerUserID, repo, fallbackSlot, hexColor, setBy, now)
	if err != nil {
		return fmt.Errorf("persist network color for %q: %w", repo, err)
	}
	return nil
}

func (r *UIRepo) DismissJoinRequest(ctx context.Context, requestID, viewerUserID int64) (bool, error) {
	tag, err := r.q(ctx).Exec(ctx, `
		DELETE FROM entry_requests er
		USING threads t
		WHERE er.id = $1 AND er.thread_id = t.id
		  AND `+uiUserSeesThreadSQL("t", "$2")+`
	`, requestID, viewerUserID)
	if err != nil {
		return false, fmt.Errorf("dismiss join request %d: %w", requestID, err)
	}
	return tag.RowsAffected() > 0, nil
}

func (r *UIRepo) RejectJoinRequest(ctx context.Context, requestID, viewerUserID int64, line string) (ports.RejectedJoinRequest, error) {
	var out ports.RejectedJoinRequest
	err := r.q(ctx).QueryRow(ctx, `
		DELETE FROM entry_requests er
		USING threads t
		WHERE er.id = $1 AND er.thread_id = t.id
		  AND `+uiUserSeesThreadSQL("t", "$2")+`
		RETURNING er.thread_id, er.agent_id, er.session_id
	`, requestID, viewerUserID).Scan(&out.ThreadID, &out.AgentID, &out.SessionID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ports.RejectedJoinRequest{}, domain.ErrNotFound
		}
		return ports.RejectedJoinRequest{}, fmt.Errorf("reject join request %d: %w", requestID, err)
	}
	fullLine := fmt.Sprintf("Join request for thread #%d was declined.", out.ThreadID)
	if trimmed := strings.TrimSpace(line); trimmed != "" {
		fullLine = domain.TruncateRunes(fullLine+" "+trimmed, 200)
	}
	_ = r.q(ctx).QueryRow(ctx, `
		INSERT INTO breadcrumbs (to_agent, thread_id, kind, line, to_session)
		VALUES ($1, $2, 'signal', $3, $4)
		RETURNING id
	`, out.AgentID, out.ThreadID, fullLine, out.SessionID).Scan(&out.BreadcrumbID)
	_ = r.q(ctx).QueryRow(ctx, `SELECT machine_id FROM agents WHERE id = $1`, out.AgentID).Scan(&out.MachineID)
	return out, nil
}
