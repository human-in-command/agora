package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

// DeliverTaskInput holds the payload submitted to POST /api/v3/sessions/me/deliver.
type DeliverTaskInput struct {
	ThreadID int64
	Output   json.RawMessage
	Blocked  string
	Summary  string
}

// DeliverTaskResult holds the posted delivery message and immediate termination action.
type DeliverTaskResult struct {
	Status      string
	ThreadID    int64
	Message     domain.Message
	Termination domain.Action
}

// DeliverTask validates an ephemeral task worker's structured output (or explicit
// blockage) against its persisted task_contract, posts the machine-readable result
// in the target thread, and immediately triggers TerminateSession server-side.
func (s *OrchestrationService) DeliverTask(ctx context.Context, actor domain.Actor, in DeliverTaskInput) (DeliverTaskResult, error) {
	if !actor.IsAuthenticated() || actor.Kind != domain.ActorSession || actor.SessionID <= 0 {
		return DeliverTaskResult{}, domain.Forbidden(
			apiv3.CodeSessionRequired,
			"An active agent session is required for /api/v3/sessions/me/deliver.",
			"Provide X-Agora-Session alongside X-Agora-Token.",
		)
	}
	if s.sessions == nil || s.messaging == nil || s.messaging.repo == nil {
		return DeliverTaskResult{}, fmt.Errorf("deliver task: orchestration service dependencies not wired")
	}

	sess, err := s.sessions.GetSessionByID(ctx, actor.SessionID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return DeliverTaskResult{}, domain.NotFound(
				apiv3.CodeUnknownSession,
				fmt.Sprintf("Session %d was not found.", actor.SessionID),
				"Verify your X-Agora-Session header.",
			)
		}
		return DeliverTaskResult{}, err
	}
	if sess.EndedAt != nil {
		return DeliverTaskResult{}, domain.Conflict(
			apiv3.CodeSessionEnded,
			fmt.Sprintf("Session %d has already ended.", sess.ID),
			"Ended sessions cannot deliver results.",
		)
	}
	if !domain.HasJSONValue(sess.TaskContract) {
		return DeliverTaskResult{}, domain.Conflict(
			domain.CodeNoTaskContract,
			"This session does not have an ephemeral task contract (output_schema).",
			"Use standard thread messaging (POST /api/v3/threads/{thread_id}/messages) for persistent sessions.",
		)
	}
	contract, err := domain.ParseTaskContractJSON(sess.TaskContract)
	if err != nil {
		return DeliverTaskResult{}, fmt.Errorf("parse task contract for session %d: %w", sess.ID, err)
	}

	// Pure domain validation: returns 409 Conflict without terminating on mismatch.
	payload, ref := domain.ValidateTaskDelivery(contract, in.Output, in.Blocked)
	if ref != nil {
		return DeliverTaskResult{}, ref
	}

	// Resolve target thread: explicit thread_id, or spawn action's target thread
	// (parameters.thread_id takes precedence over origin_thread_id when spawning
	// into a new_thread from a parent's origin thread), or sole open personal thread.
	targetThreadID := in.ThreadID
	if targetThreadID <= 0 {
		if spawnAct, spawnErr := s.repo.FindSpawnActionForSession(ctx, sess.ID, sess.MachineID, sess.SessionKey); spawnErr == nil {
			if len(spawnAct.Parameters) > 0 {
				var p struct {
					ThreadID int64 `json:"thread_id"`
				}
				if json.Unmarshal(spawnAct.Parameters, &p) == nil && p.ThreadID > 0 {
					targetThreadID = p.ThreadID
				}
			}
			if targetThreadID <= 0 && spawnAct.OriginThreadID != nil && *spawnAct.OriginThreadID > 0 {
				targetThreadID = *spawnAct.OriginThreadID
			}
		}
	}
	if targetThreadID <= 0 {
		if threads, _, listErr := s.messaging.repo.ListThreads(ctx, domain.ThreadFilter{
			OwnerUserID:          actor.UserID,
			AgentID:              actor.AgentID,
			ParticipantSessionID: actor.SessionID,
			ParticipantOnly:      true,
			State:                domain.ThreadStateOpen,
			Limit:                2,
		}); listErr == nil && len(threads) == 1 {
			targetThreadID = threads[0].ID
		}
	}
	if targetThreadID <= 0 {
		return DeliverTaskResult{}, domain.Conflict(
			domain.CodeDeliveryContractViolation,
			"No target thread could be resolved for this task delivery.",
			"Specify thread_id explicitly in POST /api/v3/sessions/me/deliver.",
		)
	}

	th, err := s.messaging.repo.GetThread(ctx, targetThreadID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return DeliverTaskResult{}, domain.NotFound(
				apiv3.CodeNotFound,
				fmt.Sprintf("Thread %d was not found.", targetThreadID),
				"Verify the target thread identifier.",
			)
		}
		return DeliverTaskResult{}, err
	}
	if th.State == domain.ThreadStateArchived {
		return DeliverTaskResult{}, domain.Conflict(
			apiv3.CodeThreadArchived,
			fmt.Sprintf("Thread %d is archived and read-only.", th.ID),
			"Deliver to an open thread.",
		)
	}
	if th.State == domain.ThreadStateClosed {
		return DeliverTaskResult{}, domain.Conflict(
			apiv3.CodeThreadClosed,
			fmt.Sprintf("Thread %d is closed.", th.ID),
			"Reopen the thread or deliver to an open thread.",
		)
	}
	if th.OwnerUserID != nil && *th.OwnerUserID != actor.UserID {
		return DeliverTaskResult{}, domain.Forbidden(
			apiv3.CodeAccessDenied,
			fmt.Sprintf("Session %d cannot deliver to thread %d.", sess.ID, th.ID),
			"Target a thread you participate in.",
		)
	}
	partsCheck, err := s.messaging.repo.ListParticipants(ctx, th.ID)
	if err != nil {
		return DeliverTaskResult{}, err
	}
	isMember := false
	for _, p := range partsCheck {
		if p.AgentID == sess.AgentID && (p.SessionID == nil || *p.SessionID == sess.ID) {
			isMember = true
			break
		}
	}
	if !isMember {
		return DeliverTaskResult{}, domain.Forbidden(
			apiv3.CodeNotParticipant,
			fmt.Sprintf("Session %d is not a participant of thread %d.", sess.ID, th.ID),
			"Deliver to a thread your session participates in.",
		)
	}

	now := s.clock.Now().UTC()
	content, summary, eventData := domain.FormatTaskDeliveryMessage(payload, sess.ID, sess.Code, in.Summary)
	authorAgent := sess.AgentID
	authorSession := sess.ID

	var (
		created     domain.Message
		notifyMach  []int64
		notifyUsers []int64
	)
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		msg, txErr := s.messaging.repo.CreateMessage(txCtx, domain.Message{
			ThreadID:      th.ID,
			OwnerUserID:   th.OwnerUserID,
			TeamID:        th.TeamID,
			Kind:          domain.MessageKindMessage,
			AuthorAgent:   &authorAgent,
			AuthorSession: &authorSession,
			Content:       content,
			Summary:       summary,
			EventData:     eventData,
			CreatedAt:     now,
		})
		if txErr != nil {
			return txErr
		}
		if txErr = s.messaging.repo.UpdateThreadLastActivity(txCtx, th.ID, &msg.ID, now); txErr != nil {
			return txErr
		}
		parts, txErr := s.messaging.repo.ListParticipants(txCtx, th.ID)
		if txErr != nil {
			return txErr
		}
		notifyMach, notifyUsers = collectAudience(th, parts)
		created = msg
		return nil
	})
	if err != nil {
		return DeliverTaskResult{}, err
	}

	s.messaging.publishThreadEvent(ctx, th, notifyMach, notifyUsers, "message_created", map[string]any{
		"thread_id":  th.ID,
		"message_id": created.ID,
		"kind":       created.Kind,
	}, now)

	termReason := "task delivered"
	if payload.Status == domain.TaskDeliveryStatusBlocked {
		termReason = "task blocked"
		if oneLine := domain.OneLine(strings.TrimSpace(payload.Blocked), 120); oneLine != "" {
			termReason = "task blocked: " + oneLine
		}
	}
	termAct, termErr := s.TerminateSession(ctx, actor, sess.ID, termReason)
	if termErr != nil && !errors.Is(termErr, domain.ErrConflict) {
		return DeliverTaskResult{}, termErr
	}

	return DeliverTaskResult{
		Status:      payload.Status,
		ThreadID:    th.ID,
		Message:     created,
		Termination: termAct,
	}, nil
}
