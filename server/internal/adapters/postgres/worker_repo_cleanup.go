package postgres

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"agora/server/internal/ports"
)

// Cleanup repository: expired invitations and availabilities, old records
// and unattached attachments.

// --- 12. Sweeper: Pending Invitations ---
func (r *WorkerRepo) ListDuePendingInvitations(ctx context.Context, now time.Time) ([]ports.WorkerPendingInvitation, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT pi.id, pi.thread_id, pi.agent_id,
		       a.name || '@' || m.name,
		       pi.invited_by_kind, pi.invited_by_label,
		       t.state, pi.created_at, pi.expires_at
		FROM pending_invitations pi
		JOIN agents a ON a.id = pi.agent_id
		JOIN machines m ON m.id = a.machine_id
		JOIN threads t ON t.id = pi.thread_id
		WHERE pi.state = 'pending' AND pi.expires_at <= $1
		ORDER BY pi.expires_at ASC, pi.id ASC
	`, now)
	if err != nil {
		return nil, fmt.Errorf("list due pending invitations: %w", err)
	}
	defer rows.Close()

	var out []ports.WorkerPendingInvitation
	for rows.Next() {
		var inv ports.WorkerPendingInvitation
		if err := rows.Scan(
			&inv.ID, &inv.ThreadID, &inv.AgentID, &inv.AgentHandle,
			&inv.InvitedByKind, &inv.InvitedByLabel,
			&inv.ThreadState, &inv.CreatedAt, &inv.ExpiresAt,
		); err != nil {
			return nil, fmt.Errorf("scan pending invitation: %w", err)
		}
		out = append(out, inv)
	}
	return out, rows.Err()
}

func (r *WorkerRepo) ExpirePendingInvitation(ctx context.Context, id int64, now time.Time) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	tag, err := q.Exec(ctx, `
		UPDATE pending_invitations
		SET state = 'expired', resolved_at = $1
		WHERE id = $2 AND state = 'pending'
	`, now, id)
	if err != nil {
		return false, fmt.Errorf("expire pending invitation %d: %w", id, err)
	}
	return tag.RowsAffected() > 0, nil
}

// --- 13. Sweeper: Availabilities ---
func (r *WorkerRepo) ListExpiredAvailabilities(ctx context.Context, now time.Time) ([]ports.WorkerExpiredAvailability, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT av.id, av.agent_id, a.name, av.team_id, tm.name,
		       av.granted_by, u.display_name, av.expires_at
		FROM availabilities av
		JOIN agents a ON a.id = av.agent_id
		JOIN teams tm ON tm.id = av.team_id
		JOIN users u ON u.id = av.granted_by
		WHERE av.revoked_at IS NULL
		  AND av.expires_at IS NOT NULL
		  AND av.expires_at <= $1
		ORDER BY av.expires_at ASC, av.id ASC
	`, now)
	if err != nil {
		return nil, fmt.Errorf("list expired availabilities: %w", err)
	}
	defer rows.Close()

	var out []ports.WorkerExpiredAvailability
	for rows.Next() {
		var av ports.WorkerExpiredAvailability
		if err := rows.Scan(
			&av.ID, &av.AgentID, &av.AgentName, &av.TeamID, &av.TeamName,
			&av.GrantedBy, &av.OwnerName, &av.ExpiresAt,
		); err != nil {
			return nil, fmt.Errorf("scan expired availability: %w", err)
		}
		out = append(out, av)
	}
	return out, rows.Err()
}

func (r *WorkerRepo) ExpireAvailability(ctx context.Context, av ports.WorkerExpiredAvailability, now time.Time) ([]int64, bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	tag, err := q.Exec(ctx, `
		UPDATE availabilities
		SET revoked_at = $1, revoked_by = $2
		WHERE id = $3 AND revoked_at IS NULL
	`, now, av.GrantedBy, av.ID)
	if err != nil {
		return nil, false, fmt.Errorf("revoke expired availability %d: %w", av.ID, err)
	}
	if tag.RowsAffected() == 0 {
		return nil, false, nil
	}

	// Release active team announcement takes held by this agent.
	if _, err := q.Exec(ctx, `
		UPDATE announcement_takes at
		SET released_at = $1, released_reason = 'revoked'
		FROM announcements an
		WHERE an.message_id = at.message_id
		  AND an.team_id = $2
		  AND at.agent_id = $3
		  AND at.released_at IS NULL
	`, now, av.TeamID, av.AgentID); err != nil {
		return nil, false, fmt.Errorf("release announcement takes for availability %d: %w", av.ID, err)
	}

	details, _ := json.Marshal(map[string]any{
		"agent_id":   av.AgentID,
		"team_id":    av.TeamID,
		"expires_at": av.ExpiresAt.UTC().Format(time.RFC3339),
	})
	if _, err := q.Exec(ctx, `
		INSERT INTO audit_log (at, actor_kind, action, object_type, object_id, details)
		VALUES ($1, 'system', 'availability.expire', 'availability', $2, $3)
	`, now, av.ID, details); err != nil {
		return nil, false, fmt.Errorf("audit expired availability %d: %w", av.ID, err)
	}

	// Remove the agent from all threads of this team and lift any mandate held.
	rows, err := q.Query(ctx, `
		DELETE FROM thread_participants tp
		USING threads t
		WHERE tp.thread_id = t.id
		  AND t.team_id = $1
		  AND tp.agent_id = $2
		RETURNING tp.thread_id
	`, av.TeamID, av.AgentID)
	if err != nil {
		return nil, false, fmt.Errorf("remove expired availability %d from team threads: %w", av.ID, err)
	}
	seen := make(map[int64]struct{})
	var tids []int64
	for rows.Next() {
		var tid int64
		if err := rows.Scan(&tid); err != nil {
			rows.Close()
			return nil, false, fmt.Errorf("scan team thread id: %w", err)
		}
		if _, ok := seen[tid]; !ok {
			seen[tid] = struct{}{}
			tids = append(tids, tid)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, false, err
	}

	if _, err := q.Exec(ctx, `
		UPDATE threads
		SET mandate_mode = 'floating',
		    mandate_holder = NULL,
		    mandate_since = NULL,
		    mandate_session = NULL
		WHERE team_id = $1 AND mandate_holder = $2
	`, av.TeamID, av.AgentID); err != nil {
		return nil, false, fmt.Errorf("lift mandate for expired availability %d: %w", av.ID, err)
	}

	evData, _ := json.Marshal(map[string]any{
		"by":      "availability",
		"removed": av.AgentName,
		"team":    av.TeamName,
		"owner":   av.OwnerName,
	})
	content := fmt.Sprintf("%s is no longer available to team %s (availability expired).", av.AgentName, av.TeamName)
	for _, tid := range tids {
		if _, _, err := r.InsertSystemMessage(ctx, tid, content, "removed", evData, nil, nil, now); err != nil {
			return nil, false, err
		}
	}
	return tids, true, nil
}

// --- 14. Sweeper: Retention Purges ---
func (r *WorkerRepo) PurgeOldRecords(
	ctx context.Context,
	activityCutoff, authCutoff time.Time,
	maxRowsPerTable int,
) (ports.WorkerPurgeCounts, error) {
	q := QuerierFromContext(ctx, r.pool)
	var counts ports.WorkerPurgeCounts

	tag, err := q.Exec(ctx, `DELETE FROM activity_minutes WHERE minute < $1`, activityCutoff)
	if err != nil {
		return counts, fmt.Errorf("purge activity_minutes: %w", err)
	}
	counts.ActivityMinutes = tag.RowsAffected()

	tag, err = q.Exec(ctx, `DELETE FROM auth_refusals WHERE last_at < $1`, authCutoff)
	if err != nil {
		return counts, fmt.Errorf("purge auth_refusals by age: %w", err)
	}
	counts.AuthRefusals = tag.RowsAffected()

	if maxRowsPerTable > 0 {
		tag, err = q.Exec(ctx, `
			DELETE FROM auth_refusals
			WHERE (reason, subject, source_ip) IN (
				SELECT reason, subject, source_ip
				FROM auth_refusals
				ORDER BY last_at DESC
				OFFSET $1
			)
		`, maxRowsPerTable)
		if err != nil {
			return counts, fmt.Errorf("purge auth_refusals by cap: %w", err)
		}
		counts.AuthRefusals += tag.RowsAffected()
	}

	tag, err = q.Exec(ctx, `
		DELETE FROM ui_logins
		WHERE at < $1
		  AND NOT (new_ip = TRUE AND seen_at IS NULL)
	`, authCutoff)
	if err != nil {
		return counts, fmt.Errorf("purge ui_logins by age: %w", err)
	}
	counts.UILogins = tag.RowsAffected()

	if maxRowsPerTable > 0 {
		tag, err = q.Exec(ctx, `
			DELETE FROM ui_logins
			WHERE id IN (
				SELECT id
				FROM ui_logins
				WHERE NOT (new_ip = TRUE AND seen_at IS NULL)
				ORDER BY at DESC, id DESC
				OFFSET $1
			)
		`, maxRowsPerTable)
		if err != nil {
			return counts, fmt.Errorf("purge ui_logins by cap: %w", err)
		}
		counts.UILogins += tag.RowsAffected()
	}

	tag, err = q.Exec(ctx, `DELETE FROM conduct_events WHERE at < $1`, authCutoff)
	if err != nil {
		return counts, fmt.Errorf("purge conduct_events by age: %w", err)
	}
	counts.ConductEvents = tag.RowsAffected()

	if maxRowsPerTable > 0 {
		tag, err = q.Exec(ctx, `
			DELETE FROM conduct_events
			WHERE id IN (
				SELECT id
				FROM conduct_events
				ORDER BY at DESC, id DESC
				OFFSET $1
			)
		`, maxRowsPerTable)
		if err != nil {
			return counts, fmt.Errorf("purge conduct_events by cap: %w", err)
		}
		counts.ConductEvents += tag.RowsAffected()
	}

	tag, err = q.Exec(ctx, `DELETE FROM write_refusals WHERE at < $1`, authCutoff)
	if err != nil {
		return counts, fmt.Errorf("purge write_refusals by age: %w", err)
	}
	counts.WriteRefusals = tag.RowsAffected()

	if maxRowsPerTable > 0 {
		tag, err = q.Exec(ctx, `
			DELETE FROM write_refusals
			WHERE id IN (
				SELECT id
				FROM write_refusals
				ORDER BY at DESC, id DESC
				OFFSET $1
			)
		`, maxRowsPerTable)
		if err != nil {
			return counts, fmt.Errorf("purge write_refusals by cap: %w", err)
		}
		counts.WriteRefusals += tag.RowsAffected()
	}

	tag, err = q.Exec(ctx, `DELETE FROM command_usage WHERE day < $1::date`, authCutoff.UTC())
	if err != nil {
		return counts, fmt.Errorf("purge command_usage by age: %w", err)
	}
	counts.CommandUsage = tag.RowsAffected()

	return counts, nil
}

// ArchiveUnattachedAttachments archives attachments uploaded without a carrier
// message that remain unattached to any message or block after olderThan.
// Rows and underlying objects are never deleted.
func (r *WorkerRepo) ArchiveUnattachedAttachments(ctx context.Context, olderThan, now time.Time) (int64, error) {
	q := QuerierFromContext(ctx, r.pool)
	tag, err := q.Exec(ctx, `
		UPDATE attachments att
		SET archived_at = $1, archived_by = 'sweeper'
		WHERE att.message_id IS NULL
		  AND att.archived_at IS NULL
		  AND att.created_at <= $2
		  AND NOT EXISTS (SELECT 1 FROM message_files mf WHERE mf.attachment_id = att.id)
		  AND NOT EXISTS (SELECT 1 FROM blocks b WHERE b.attachment_id = att.id)
		  AND NOT EXISTS (SELECT 1 FROM block_versions bv WHERE bv.attachment_id = att.id)
	`, now, olderThan)
	if err != nil {
		return 0, fmt.Errorf("archive unattached attachments: %w", err)
	}
	return tag.RowsAffected(), nil
}
