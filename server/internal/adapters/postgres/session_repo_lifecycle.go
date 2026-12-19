package postgres

// Session lifecycle: pending invitation acceptance and session close
// with ended-session thread cleanup.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"odea/server/internal/domain"
	"odea/shared/apiv3"
)

func (r *SessionRepo) AcceptPendingInvitations(ctx context.Context, agentID, sessionID int64, now time.Time) (int, error) {
	q := QuerierFromContext(ctx, r.pool)
	type pendingRow struct {
		id             int64
		threadID       int64
		ownerUserID    *int64
		teamID         *int64
		invitedBy      *int64
		invitedByKind  string
		invitedByLabel string
		includeHistory bool
		readsFrom      int64
		createdAt      time.Time
	}
	rows, err := q.Query(ctx, `
		SELECT pi.id, pi.thread_id, t.owner_user_id, t.team_id,
		       pi.invited_by, pi.invited_by_kind, pi.invited_by_label,
		       pi.include_history, pi.reads_from, pi.created_at
		FROM pending_invitations pi
		JOIN threads t ON t.id = pi.thread_id
		WHERE pi.agent_id = $1
		  AND pi.state = 'pending'
		  AND pi.expires_at > $2
		  AND t.state = 'open'
		ORDER BY pi.id ASC
	`, agentID, now)
	if err != nil {
		return 0, fmt.Errorf("list pending invitations for agent %d: %w", agentID, err)
	}
	var pending []pendingRow
	for rows.Next() {
		var p pendingRow
		if err := rows.Scan(
			&p.id, &p.threadID, &p.ownerUserID, &p.teamID,
			&p.invitedBy, &p.invitedByKind, &p.invitedByLabel,
			&p.includeHistory, &p.readsFrom, &p.createdAt,
		); err != nil {
			rows.Close()
			return 0, fmt.Errorf("scan pending invitation: %w", err)
		}
		pending = append(pending, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	if len(pending) == 0 {
		return 0, nil
	}

	sess, err := r.GetSessionByID(ctx, sessionID)
	if err != nil {
		return 0, err
	}
	inviteRef := sess.Handle() + "#" + sess.Code

	accepted := 0
	for _, p := range pending {
		if _, err := q.Exec(ctx, `
			INSERT INTO thread_participants (thread_id, agent_id, session_id, role, joined_at, added_by, reads_from)
			VALUES ($1, $2, $3, 'member', $4, $5, $6)
			ON CONFLICT DO NOTHING
		`, p.threadID, agentID, sessionID, now, p.invitedBy, p.readsFrom); err != nil {
			return accepted, fmt.Errorf("add participant from pending invitation %d: %w", p.id, err)
		}

		historyNote := ""
		if !p.includeHistory {
			historyNote = " (without history)"
		}
		sinceStr := p.createdAt.UTC().Format("2006-01-02 15:04")
		content := fmt.Sprintf("%s joined: invitation from %s pending since %s%s", inviteRef, p.invitedByLabel, sinceStr, historyNote)
		evRaw, _ := json.Marshal(map[string]any{
			"invite":  inviteRef,
			"by":      p.invitedByLabel,
			"by_kind": p.invitedByKind,
			"pending": "accepted",
			"since":   sinceStr,
			"history": p.includeHistory,
		})
		var sysMsgID int64
		if err := q.QueryRow(ctx, `
			INSERT INTO messages (
				thread_id, owner_user_id, team_id, kind,
				caused_by_agent, caused_by_session, content, event, event_data, created_at
			)
			VALUES ($1, $2, $3, 'system', $4, $5, $6, 'invited', $7, $8)
			RETURNING id
		`, p.threadID, p.ownerUserID, p.teamID, agentID, sessionID, content, evRaw, now).Scan(&sysMsgID); err != nil {
			return accepted, fmt.Errorf("emit pending invitation accepted message for thread %d: %w", p.threadID, err)
		}

		if _, err := q.Exec(ctx, `
			UPDATE pending_invitations
			SET state = 'accepted', resolved_at = $2, session_id = $3, message_id = $4
			WHERE id = $1
		`, p.id, now, sessionID, sysMsgID); err != nil {
			return accepted, fmt.Errorf("mark pending invitation %d accepted: %w", p.id, err)
		}
		if _, err := q.Exec(ctx, `
			UPDATE threads
			SET last_message_id = $2, last_activity_at = GREATEST(last_activity_at, $3)
			WHERE id = $1
		`, p.threadID, sysMsgID, now); err != nil {
			return accepted, fmt.Errorf("update thread %d activity on pending invitation: %w", p.threadID, err)
		}
		accepted++
	}
	return accepted, nil
}

func (r *SessionRepo) CloseSession(ctx context.Context, sessionID int64, reason apiv3.SessionEndReason, now time.Time) (domain.SessionDetail, error) {
	if !reason.IsWritten() {
		return domain.SessionDetail{}, fmt.Errorf("close session %d: invalid end reason %q", sessionID, reason)
	}
	q := QuerierFromContext(ctx, r.pool)
	tag, err := q.Exec(ctx, `
		UPDATE sessions
		SET ended_at = COALESCE(ended_at, $2),
		    end_reason = COALESCE(end_reason, $3),
		    deliverer = NULL,
		    deliverer_at = NULL,
		    last_seen_at = $2
		WHERE id = $1
	`, sessionID, now, string(reason))
	if err != nil {
		return domain.SessionDetail{}, fmt.Errorf("close session %d: %w", sessionID, err)
	}
	if tag.RowsAffected() == 0 {
		return domain.SessionDetail{}, domain.ErrNotFound
	}
	_, _ = q.Exec(ctx, `DELETE FROM session_deliverers WHERE session_id = $1`, sessionID)
	_, _ = q.Exec(ctx, `DELETE FROM turn_waits WHERE session_id = $1`, sessionID)
	// Resolve pending join requests for this session without deleting the
	// historical rows so ended sessions never remain actionable in For You.
	if _, err := q.Exec(ctx, `
		UPDATE entry_requests
		SET resolved_at = COALESCE(resolved_at, $2)
		WHERE session_id = $1
		  AND resolved_at IS NULL
	`, sessionID, now); err != nil {
		return domain.SessionDetail{}, fmt.Errorf("resolve entry requests for session %d: %w", sessionID, err)
	}
	if err := r.cleanupEndedSessionThreads(ctx, sessionID, reason, now); err != nil {
		return domain.SessionDetail{}, err
	}
	// Silently cancel pending handoff_note handoffs without notifying the
	// operator (seen_at is set so "For You" never claims a closed session
	// "remains in place"). Never touch hibernated or launch-state handoffs.
	if _, err := q.Exec(ctx, `
		UPDATE handoffs
		SET state = 'abandoned',
		    due_at = NULL,
		    abandoned_at = COALESCE(abandoned_at, $2),
		    seen_at = COALESCE(seen_at, $2),
		    reason = COALESCE(NULLIF(reason, ''), 'session ended')
		WHERE session_id = $1
		  AND state = 'handoff_note'
		  AND successor_session_id IS NULL
	`, sessionID, now); err != nil {
		return domain.SessionDetail{}, fmt.Errorf("abandon handoff_note handoffs for session %d: %w", sessionID, err)
	}
	return r.GetSessionByID(ctx, sessionID)
}

func (r *SessionRepo) FindOpenTerminateAction(ctx context.Context, sessionID int64) (*domain.Action, error) {
	q := QuerierFromContext(ctx, r.pool)
	var out domain.Action
	err := q.QueryRow(ctx, `
		SELECT id, type, target_session_id, target_installation_id, target_tool_account_id,
		       requester_kind, requester_agent_id, requester_session_id, requester_handle,
		       origin_thread_id, parent_action_id, depth, state, parameters, result,
		       requested_at, finished_at
		FROM actions
		WHERE type IN ('odea/session.terminate', 'terminate')
		  AND state IN ('requested', 'in_progress')
		  AND (
		      target_session_id = $1
		      OR (parameters ? 'session_id' AND (parameters->>'session_id') ~ '^[0-9]+$' AND (parameters->>'session_id')::bigint = $1)
		  )
		ORDER BY id DESC
		LIMIT 1
	`, sessionID).Scan(
		&out.ID, &out.Type, &out.TargetSessionID, &out.TargetInstallationID, &out.TargetToolAccountID,
		&out.RequesterKind, &out.RequesterAgentID, &out.RequesterSessionID, &out.RequesterHandle,
		&out.OriginThreadID, &out.ParentActionID, &out.Depth, &out.State, &out.Parameters, &out.Result,
		&out.RequestedAt, &out.FinishedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("find open terminate action for session %d: %w", sessionID, err)
	}
	return &out, nil
}

func (r *SessionRepo) ReplaceHibernatedEndReason(ctx context.Context, sessionID int64, reason apiv3.SessionEndReason) error {
	if !reason.IsWritten() {
		return fmt.Errorf("replace hibernated end reason for session %d: invalid end reason %q", sessionID, reason)
	}
	q := QuerierFromContext(ctx, r.pool)
	if _, err := q.Exec(ctx, `
		UPDATE sessions
		SET end_reason = $2
		WHERE id = $1 AND end_reason = $3
	`, sessionID, string(reason), string(apiv3.SessionEndHibernated)); err != nil {
		return fmt.Errorf("replace hibernated end reason for session %d: %w", sessionID, err)
	}
	return nil
}

func (r *SessionRepo) cleanupEndedSessionThreads(ctx context.Context, sessionID int64, endReason apiv3.SessionEndReason, now time.Time) error {
	q := QuerierFromContext(ctx, r.pool)
	hibernated, err := hasHibernatedHandoff(ctx, q, sessionID)
	if err != nil {
		return err
	}
	if hibernated {
		// Keep open threads, creator role, and mandates intact while the
		// session sleeps in a hibernated handoff awaiting wake-up.
		return nil
	}
	sess, err := r.GetSessionByID(ctx, sessionID)
	if err != nil {
		return err
	}
	sessLabel := endedSessionLabel(sess)
	threads, err := listEndedSessionThreads(ctx, q, sessionID)
	if err != nil {
		return err
	}
	for _, th := range threads {
		if err := cleanupEndedSessionThread(ctx, q, th, sess, sessLabel, sessionID, endReason, now); err != nil {
			return err
		}
	}
	return nil
}

// cleanupEndedSessionThread removes the ended session from one thread,
// transferring creator/mandate coverage and notifying remaining peers.
func cleanupEndedSessionThread(ctx context.Context, q Querier, th endedSessionThreadRow, sess domain.SessionDetail, sessLabel string, sessionID int64, endReason apiv3.SessionEndReason, now time.Time) error {
	remaining, err := listRemainingThreadParticipants(ctx, q, th.id, sessionID)
	if err != nil {
		return err
	}
	// Never orphan a thread by removing its last participant.
	if len(remaining) == 0 {
		return nil
	}
	coversCreator := (th.createdSession != nil && *th.createdSession == sessionID) ||
		(th.createdSession == nil && th.createdBy == sess.AgentID)
	coversMandate := th.mandateSession != nil && *th.mandateSession == sessionID
	successorLabel := ""
	if coversCreator {
		successorLabel, err = transferEndedSessionCreator(ctx, q, th, remaining)
		if err != nil {
			return err
		}
	}
	if coversMandate {
		if err := liftEndedSessionMandate(ctx, q, th.id); err != nil {
			return err
		}
	}
	if err := removeEndedSessionParticipant(ctx, q, th.id, sessionID); err != nil {
		return err
	}
	if th.state != domain.ThreadStateOpen {
		return nil
	}
	if err := emitSessionRemovedMessage(ctx, q, th, sessLabel, endReason, successorLabel, coversMandate, now); err != nil {
		return err
	}
	return notifySoleRemainingParticipant(ctx, q, th, remaining, now)
}

// endedSessionThreadRow is a thread an ended session participated in.
type endedSessionThreadRow struct {
	id             int64
	subject        string
	state          string
	ownerUserID    *int64
	teamID         *int64
	createdBy      int64
	createdSession *int64
	mandateHolder  *int64
	mandateSession *int64
}

// endedSessionParticipantRow is a thread participant other than the ended
// session itself.
type endedSessionParticipantRow struct {
	id             int64
	agentID        int64
	sessionID      *int64
	agentName      string
	agentType      string
	machineName    string
	sessionCode    string
	sessionRole    string
	sessionEndedAt *time.Time
}

// hasHibernatedHandoff reports whether the session has a hibernated handoff.
func hasHibernatedHandoff(ctx context.Context, q Querier, sessionID int64) (bool, error) {
	var hibernated bool
	if err := q.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM handoffs
			WHERE session_id = $1 AND state = 'hibernated'
		)
	`, sessionID).Scan(&hibernated); err != nil {
		return false, fmt.Errorf("check hibernated handoff for session %d: %w", sessionID, err)
	}
	return hibernated, nil
}

// endedSessionLabel labels an ended session by handle and role (or code).
func endedSessionLabel(sess domain.SessionDetail) string {
	if strings.TrimSpace(sess.Role) != "" {
		return sess.Handle() + "#" + strings.TrimSpace(sess.Role)
	}
	return sess.Handle() + "#" + sess.Code
}

// listEndedSessionThreads lists the non-archived threads the ended session
// participated in, locked for update.
func listEndedSessionThreads(ctx context.Context, q Querier, sessionID int64) ([]endedSessionThreadRow, error) {
	tRows, err := q.Query(ctx, `
		SELECT t.id, COALESCE(t.subject, ''), t.state, t.owner_user_id, t.team_id,
		       t.created_by, t.created_session, t.mandate_holder, t.mandate_session
		FROM threads t
		WHERE t.state <> 'archived'
		  AND EXISTS (
		      SELECT 1 FROM thread_participants tp
		      WHERE tp.thread_id = t.id AND tp.session_id = $1
		  )
		ORDER BY t.id ASC
		FOR UPDATE
	`, sessionID)
	if err != nil {
		return nil, fmt.Errorf("list threads for ended session %d: %w", sessionID, err)
	}
	var threads []endedSessionThreadRow
	for tRows.Next() {
		var tr endedSessionThreadRow
		if err := tRows.Scan(
			&tr.id, &tr.subject, &tr.state, &tr.ownerUserID, &tr.teamID,
			&tr.createdBy, &tr.createdSession, &tr.mandateHolder, &tr.mandateSession,
		); err != nil {
			tRows.Close()
			return nil, fmt.Errorf("scan thread for ended session %d: %w", sessionID, err)
		}
		threads = append(threads, tr)
	}
	tRows.Close()
	if err := tRows.Err(); err != nil {
		return nil, err
	}
	return threads, nil
}

// listRemainingThreadParticipants lists a thread's participants except the
// ended session, in join order.
func listRemainingThreadParticipants(ctx context.Context, q Querier, threadID, endedSessionID int64) ([]endedSessionParticipantRow, error) {
	pRows, err := q.Query(ctx, `
		SELECT tp.id, tp.agent_id, tp.session_id,
		       a.name, a.agent_type, m.name,
		       COALESCE(s.code, ''), COALESCE(s.role, ''), s.ended_at
		FROM thread_participants tp
		JOIN agents a ON a.id = tp.agent_id
		JOIN machines m ON m.id = a.machine_id
		LEFT JOIN sessions s ON s.id = tp.session_id
		WHERE tp.thread_id = $1
		ORDER BY tp.joined_at ASC, tp.id ASC
	`, threadID)
	if err != nil {
		return nil, fmt.Errorf("list participants for thread %d during session close: %w", threadID, err)
	}
	var remaining []endedSessionParticipantRow
	for pRows.Next() {
		var pr endedSessionParticipantRow
		if err := pRows.Scan(
			&pr.id, &pr.agentID, &pr.sessionID,
			&pr.agentName, &pr.agentType, &pr.machineName,
			&pr.sessionCode, &pr.sessionRole, &pr.sessionEndedAt,
		); err != nil {
			pRows.Close()
			return nil, fmt.Errorf("scan participant for thread %d during session close: %w", threadID, err)
		}
		if pr.sessionID != nil && *pr.sessionID == endedSessionID {
			continue
		}
		remaining = append(remaining, pr)
	}
	pRows.Close()
	if err := pRows.Err(); err != nil {
		return nil, err
	}
	return remaining, nil
}

// transferEndedSessionCreator passes the creator role to the earliest
// remaining participant and returns its label for the removal message.
func transferEndedSessionCreator(ctx context.Context, q Querier, th endedSessionThreadRow, remaining []endedSessionParticipantRow) (string, error) {
	succ := remaining[0]
	if _, err := q.Exec(ctx, `
		UPDATE threads
		SET created_by = $2, created_session = $3
		WHERE id = $1
	`, th.id, succ.agentID, succ.sessionID); err != nil {
		return "", fmt.Errorf("transfer creator on thread %d: %w", th.id, err)
	}
	if _, err := q.Exec(ctx, `
		UPDATE thread_participants
		SET role = 'creator'
		WHERE id = $1
	`, succ.id); err != nil {
		return "", fmt.Errorf("promote successor participant %d on thread %d: %w", succ.id, th.id, err)
	}
	return endedSessionSuccessorLabel(succ), nil
}

// endedSessionSuccessorLabel labels the participant inheriting the creator role.
func endedSessionSuccessorLabel(succ endedSessionParticipantRow) string {
	if strings.EqualFold(succ.agentType, "human") || strings.EqualFold(succ.agentType, "humain") {
		return succ.agentName + "@agora"
	}
	label := succ.agentName + "@" + succ.machineName
	if strings.TrimSpace(succ.sessionRole) != "" {
		label += "#" + strings.TrimSpace(succ.sessionRole)
	} else if succ.sessionCode != "" {
		label += "#" + succ.sessionCode
	}
	return label
}

// liftEndedSessionMandate floats a mandate held by the ended session.
func liftEndedSessionMandate(ctx context.Context, q Querier, threadID int64) error {
	if _, err := q.Exec(ctx, `
		UPDATE threads
		SET mandate_mode = 'floating',
		    mandate_holder = NULL,
		    mandate_since = NULL,
		    mandate_session = NULL
		WHERE id = $1
	`, threadID); err != nil {
		return fmt.Errorf("lift mandate on thread %d: %w", threadID, err)
	}
	return nil
}

// removeEndedSessionParticipant deletes the ended session's participant row.
func removeEndedSessionParticipant(ctx context.Context, q Querier, threadID, sessionID int64) error {
	if _, err := q.Exec(ctx, `
		DELETE FROM thread_participants
		WHERE thread_id = $1 AND session_id = $2
	`, threadID, sessionID); err != nil {
		return fmt.Errorf("remove session %d from thread %d: %w", sessionID, threadID, err)
	}
	return nil
}

// formatSessionRemovedMessage builds the stored system message line and event
// payload for an ended session leaving an open thread. The text carries no
// parenthesised code; the screen translates event_data.end_reason.
func formatSessionRemovedMessage(sessLabel string, endReason apiv3.SessionEndReason, successorLabel string, coversMandate bool) (string, map[string]any) {
	line := fmt.Sprintf("%s left the thread: session ended", sessLabel)
	if successorLabel != "" {
		line += fmt.Sprintf("; creator role passes to %s", successorLabel)
	}
	if coversMandate {
		line += "; held the mandate, which is lifted"
	}
	evData := map[string]any{
		"by":             "system",
		"removed":        sessLabel,
		"end_reason":     string(endReason),
		"mandate_lifted": coversMandate,
	}
	if successorLabel != "" {
		evData["creator"] = successorLabel
	}
	return line, evData
}

// emitSessionRemovedMessage posts the system removal message on an open
// thread and refreshes its last-activity pointers.
func emitSessionRemovedMessage(ctx context.Context, q Querier, th endedSessionThreadRow, sessLabel string, endReason apiv3.SessionEndReason, successorLabel string, coversMandate bool, now time.Time) error {
	line, evData := formatSessionRemovedMessage(sessLabel, endReason, successorLabel, coversMandate)
	evRaw, _ := json.Marshal(evData)
	var sysMsgID int64
	if err := q.QueryRow(ctx, `
		INSERT INTO messages (
			thread_id, owner_user_id, team_id, kind,
			content, event, event_data, created_at
		)
		VALUES ($1, $2, $3, 'system', $4, 'removed', $5, $6)
		RETURNING id
	`, th.id, th.ownerUserID, th.teamID, line, evRaw, now).Scan(&sysMsgID); err != nil {
		return fmt.Errorf("emit removed message on thread %d: %w", th.id, err)
	}
	if _, err := q.Exec(ctx, `
		UPDATE threads
		SET last_message_id = $2, last_activity_at = GREATEST(last_activity_at, $3)
		WHERE id = $1
	`, th.id, sysMsgID, now); err != nil {
		return fmt.Errorf("update thread %d activity on session close: %w", th.id, err)
	}
	return nil
}

// notifySoleRemainingParticipant drops a signal breadcrumb for the sole
// remaining participant when the ended session was its last peer.
func notifySoleRemainingParticipant(ctx context.Context, q Querier, th endedSessionThreadRow, remaining []endedSessionParticipantRow, now time.Time) error {
	soleParts := make([]domain.SoleThreadParticipant, 0, len(remaining))
	for _, rem := range remaining {
		soleParts = append(soleParts, domain.SoleThreadParticipant{
			AgentID:        rem.agentID,
			AgentType:      rem.agentType,
			SessionID:      rem.sessionID,
			SessionEndedAt: rem.sessionEndedAt,
		})
	}
	sole := domain.RemainingAloneParticipant(soleParts)
	if sole == nil {
		return nil
	}
	soleLine := domain.SoleThreadLine(th.id, th.subject)
	if _, err := q.Exec(ctx, `
		INSERT INTO breadcrumbs (to_agent, to_session, thread_id, kind, line, created_at)
		VALUES ($1, $2, $3, 'signal', $4, $5)
	`, sole.AgentID, sole.SessionID, th.id, soleLine, now); err != nil {
		return fmt.Errorf("insert sole-thread breadcrumb on thread %d: %w", th.id, err)
	}
	return nil
}
