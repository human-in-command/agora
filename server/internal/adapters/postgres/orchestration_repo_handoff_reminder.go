package postgres

// OrchestrationRepo handoff-note reminder (#858): recording the initial
// signal breadcrumb, listing reminder candidates for the sweeper, and the
// atomic at-most-once reminder claim.

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"agora/server/internal/domain"
)

// RecordHandoffNoteSignal stores the id of the initial signal breadcrumb
// posted by RequestHandoff on the handoff row. It only fills an empty slot so
// a replayed notification can never move the acknowledgement baseline.
func (r *OrchestrationRepo) RecordHandoffNoteSignal(ctx context.Context, handoffID, breadcrumbID int64) error {
	q := QuerierFromContext(ctx, r.pool)
	if _, err := q.Exec(ctx, `
		UPDATE handoffs
		SET note_signal_bc_id = $2
		WHERE id = $1 AND note_signal_bc_id IS NULL
	`, handoffID, breadcrumbID); err != nil {
		return fmt.Errorf("record handoff %d note signal breadcrumb %d: %w", handoffID, breadcrumbID, err)
	}
	return nil
}

// ListHandoffNoteReminderCandidates returns every handoff still waiting for
// its note whose initial signal was acknowledged and that was not reminded
// yet. The caller re-evaluates the pure reminder rule per candidate.
func (r *OrchestrationRepo) ListHandoffNoteReminderCandidates(ctx context.Context) ([]domain.HandoffNoteReminderCandidate, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT id, session_id
		FROM handoffs
		WHERE state = 'handoff_note'
		  AND note_signal_bc_id IS NOT NULL
		  AND note_signal_acked_at IS NOT NULL
		  AND note_reminded_at IS NULL
		ORDER BY id ASC
	`)
	if err != nil {
		return nil, fmt.Errorf("list handoff note reminder candidates: %w", err)
	}
	defer rows.Close()

	out := make([]domain.HandoffNoteReminderCandidate, 0)
	for rows.Next() {
		var c domain.HandoffNoteReminderCandidate
		if err := rows.Scan(&c.HandoffID, &c.SessionID); err != nil {
			return nil, fmt.Errorf("scan handoff note reminder candidate: %w", err)
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate handoff note reminder candidates: %w", err)
	}
	return out, nil
}

// ClaimHandoffNoteReminder atomically stamps note_reminded_at and extends
// due_at to the grace deadline, but only while the handoff still waits for
// its note, its signal was acknowledged, and no reminder was claimed yet.
// It reports claimed=false when a concurrent caller (metrics, activity, or
// sweeper) won the race.
func (r *OrchestrationRepo) ClaimHandoffNoteReminder(ctx context.Context, handoffID int64, now, graceDueAt time.Time) (domain.Handoff, bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		out     domain.Handoff
		reqName *string
		note    *string
		endMode *string
		reason  *string
	)
	err := q.QueryRow(ctx, `
		UPDATE handoffs
		SET note_reminded_at = $2,
		    due_at = GREATEST(due_at, $3)
		WHERE id = $1
		  AND state = 'handoff_note'
		  AND note_signal_acked_at IS NOT NULL
		  AND note_reminded_at IS NULL
		RETURNING id, session_id, agent_id, state, requester_kind, requester_agent_id,
		          requester_session_id, requester_handle, requester_name, owner_user_id,
		          parameters, handoff_note, action_id, successor_session_id, end_mode,
		          end_action_id, reason, requested_at, due_at, deposited_at, done_at,
		          abandoned_at, seen_at, trigger_kind, trigger_context, trigger_threshold,
		          wait_ends_at, note_signal_bc_id, note_signal_acked_at, note_reminded_at
	`, handoffID, now, graceDueAt).Scan(
		&out.ID, &out.SessionID, &out.AgentID, &out.State, &out.RequesterKind, &out.RequesterAgentID,
		&out.RequesterSessionID, &out.RequesterHandle, &reqName, &out.OwnerUserID,
		&out.Parameters, &note, &out.ActionID, &out.SuccessorSessionID, &endMode,
		&out.EndActionID, &reason, &out.RequestedAt, &out.DueAt, &out.DepositedAt, &out.DoneAt,
		&out.AbandonedAt, &out.SeenAt, &out.TriggerKind, &out.TriggerContext, &out.TriggerThreshold,
		&out.WaitEndsAt, &out.NoteSignalBCID, &out.NoteSignalAckedAt, &out.NoteRemindedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Handoff{}, false, nil
		}
		return domain.Handoff{}, false, fmt.Errorf("claim handoff %d note reminder: %w", handoffID, err)
	}
	fillHandoffNullables(&out, reqName, note, endMode, reason)
	return out, true, nil
}
