package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"odea/server/internal/domain"
	"odea/shared/apiv3"
)

// TerminateSession queues a terminate action for an open session and wakes its machine connector.
func (s *OrchestrationService) TerminateSession(ctx context.Context, actor domain.Actor, sessionID int64, reason string) (domain.Action, error) {
	return s.terminateSessionWithReason(ctx, actor, sessionID, reason, apiv3.SessionEndStopRequested)
}

func (s *OrchestrationService) terminateSessionWithReason(ctx context.Context, actor domain.Actor, sessionID int64, reason string, endReason apiv3.SessionEndReason) (domain.Action, error) {
	if !endReason.IsWritten() {
		return domain.Action{}, fmt.Errorf("terminate session %d: invalid end_reason %q", sessionID, endReason)
	}
	sess, sleeping, err := s.loadTerminableSession(ctx, actor, sessionID)
	if err != nil {
		return domain.Action{}, err
	}
	now := s.clock.Now().UTC()
	tool := inferSessionTool(sess.Adapter, sess.AgentType)
	termCtx := s.terminationContextFor(ctx, actor, sess)
	actorLineage, launchRequesterIDs := s.terminationLineageRequesters(ctx, actor, sess, termCtx.spawnAct)
	if err := checkTerminationLauncher(actor, sess, actorLineage, launchRequesterIDs); err != nil {
		return domain.Action{}, err
	}
	// A sleeping session is ended, but its sleep is what has to be cancelled: the
	// dead-session path would close the row and leave the hibernated handoff behind,
	// so its threads would never be left (#1000). A wake-up that claimed the row
	// first wins: the gesture is refused with session_waking.
	if sleeping {
		created, moved, endErr := s.endSleepingSession(ctx, sleepingEndInput{
			SessionID:          sess.ID,
			Reason:             reason,
			CancelReason:       sleepCancelReason(termCtx.handle, reason),
			RequesterKind:      requesterKindOf(actor),
			RequesterAgentID:   termCtx.reqAgentID,
			RequesterSessionID: termCtx.reqSessionID,
			RequesterHandle:    termCtx.handle,
			OriginThreadID:     termCtx.originThreadID,
			ParentActionID:     termCtx.parentActionID,
		}, now)
		if endErr != nil {
			return domain.Action{}, endErr
		}
		if !moved {
			return domain.Action{}, domain.Conflict(
				apiv3.CodeSessionWaking,
				fmt.Sprintf("Session %d is waking up.", sess.ID),
				"Nothing to end: a wake-up already took this session. Retry once it is running.",
			)
		}
		return created, nil
	}
	if s.isDeadSessionForTermination(ctx, sess, now) {
		return s.closeDeadSessionTermination(ctx, actor, sess, reason, endReason, now, termCtx)
	}
	created, err := s.queueTerminateAction(ctx, actor, sess, tool, reason, endReason, now, termCtx)
	if err != nil {
		return domain.Action{}, err
	}
	s.publishMachineWake(ctx, sess.MachineID, "action.requested", map[string]any{
		"action_id":  created.ID,
		"type":       created.Type,
		"session_id": sess.ID,
	})
	return created, nil
}

// loadTerminableSession reads the session a caller wants to end, and says whether
// it is only asleep. A session that went to sleep in a warm hibernation is stored
// as ended, but nothing runs for it: ending it cancels the sleep (#1000).
func (s *OrchestrationService) loadTerminableSession(ctx context.Context, actor domain.Actor, sessionID int64) (domain.SessionDetail, bool, error) {
	if !actor.IsAuthenticated() || actor.Kind == domain.ActorGateway {
		return domain.SessionDetail{}, false, domain.Forbidden(
			apiv3.CodeAccessDenied,
			"External gateways cannot terminate sessions.",
			"Authenticate as a session, machine, or operator.",
		)
	}
	sess, err := s.sessions.GetSessionByID(ctx, sessionID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.SessionDetail{}, false, domain.NotFound(
				apiv3.CodeUnknownSession,
				fmt.Sprintf("Session %d was not found.", sessionID),
				"Verify the session identifier.",
			)
		}
		return domain.SessionDetail{}, false, err
	}
	if !actor.CanAdmin() && sess.OwnerUserID != actor.UserID {
		return domain.SessionDetail{}, false, domain.Forbidden(
			apiv3.CodeForeignSession,
			"You cannot terminate a session belonging to another owner.",
			"Target a session within your own workspace.",
		)
	}
	if sess.EndedAt != nil {
		hibernated, hErr := s.repo.HibernatedHandoffExists(ctx, sessionID)
		if hErr != nil {
			return domain.SessionDetail{}, false, hErr
		}
		if !domain.SessionIsSleeping(sess.EndedAt, hibernated) {
			return domain.SessionDetail{}, false, domain.Conflict(
				apiv3.CodeSessionEnded,
				fmt.Sprintf("Session %d has already ended.", sessionID),
				"No termination action is needed.",
			)
		}
		return sess, true, nil
	}
	return sess, false, nil
}

type terminationContext struct {
	spawnAct       *domain.Action
	parentActionID *int64
	originThreadID *int64
	reqAgentID     *int64
	reqSessionID   *int64
	handle         string
}

func (s *OrchestrationService) terminationContextFor(ctx context.Context, actor domain.Actor, sess domain.SessionDetail) terminationContext {
	var termCtx terminationContext
	if spawnAct, spawnErr := s.repo.FindSpawnActionForSession(ctx, sess.ID, sess.MachineID, sess.SessionKey); spawnErr == nil {
		pid := spawnAct.ID
		termCtx.parentActionID = &pid
		termCtx.originThreadID = spawnAct.OriginThreadID
		spawnCopy := spawnAct
		termCtx.spawnAct = &spawnCopy
	}
	if actor.AgentID > 0 {
		aid := actor.AgentID
		termCtx.reqAgentID = &aid
	}
	if actor.SessionID > 0 {
		sid := actor.SessionID
		termCtx.reqSessionID = &sid
	}
	termCtx.handle = actor.Handle()
	if termCtx.handle == "" {
		termCtx.handle = sess.MachineName
	}
	return termCtx
}

// terminationLineageRequesters enforces the data behind termination
// authorization (kinds_end / not_launcher): operators and the session's
// machine are allowed; agent sessions may only terminate themselves (or
// their lineage) or sessions whose handoff lineage was spawned by their lineage.
func (s *OrchestrationService) terminationLineageRequesters(ctx context.Context, actor domain.Actor, sess domain.SessionDetail, spawnActPtr *domain.Action) ([]int64, []int64) {
	var actorLineage []int64
	var launchRequesterSessionIDs []int64
	if spawnActPtr != nil && spawnActPtr.RequesterSessionID != nil && *spawnActPtr.RequesterSessionID > 0 {
		launchRequesterSessionIDs = append(launchRequesterSessionIDs, *spawnActPtr.RequesterSessionID)
	}
	if actor.Kind != domain.ActorSession || actor.SessionID <= 0 {
		return actorLineage, launchRequesterSessionIDs
	}
	if lin, linErr := s.repo.GetSessionLineage(ctx, actor.SessionID); linErr == nil {
		actorLineage = lin
	}
	if targetLineage, tLinErr := s.repo.GetSessionLineage(ctx, sess.ID); tLinErr == nil {
		launchRequesterSessionIDs = append(launchRequesterSessionIDs, s.lineageLaunchRequesterIDs(ctx, targetLineage, sess.ID)...)
	}
	return actorLineage, launchRequesterSessionIDs
}

func (s *OrchestrationService) lineageLaunchRequesterIDs(ctx context.Context, targetLineage []int64, targetSessionID int64) []int64 {
	var ids []int64
	for _, linSID := range targetLineage {
		if linSID <= 0 || linSID == targetSessionID {
			continue
		}
		var linMachID int64
		var linKey string
		if s.sessions != nil {
			if ancSess, ancErr := s.sessions.GetSessionByID(ctx, linSID); ancErr == nil {
				linMachID = ancSess.MachineID
				linKey = ancSess.SessionKey
			}
		}
		if ancSpawn, ancErr := s.repo.FindSpawnActionForSession(ctx, linSID, linMachID, linKey); ancErr == nil {
			if ancSpawn.RequesterSessionID != nil && *ancSpawn.RequesterSessionID > 0 {
				ids = append(ids, *ancSpawn.RequesterSessionID)
			}
		}
	}
	return ids
}

func checkTerminationLauncher(actor domain.Actor, sess domain.SessionDetail, actorLineage, launchRequesterSessionIDs []int64) error {
	if !domain.CanTerminateSession(actor, sess.ID, sess.MachineID, actorLineage, launchRequesterSessionIDs) {
		return domain.Forbidden(
			domain.CodeNotLauncher,
			fmt.Sprintf("Session %d can only be terminated by its owner/operator, by the session that spawned it, or by itself.", sess.ID),
			"Ask the spawning session in the thread, or the human operator.",
		)
	}
	return nil
}

func (s *OrchestrationService) isDeadSessionForTermination(ctx context.Context, sess domain.SessionDetail, now time.Time) bool {
	termState := domain.SessionTerminationState{
		LastSeenAt: sess.LastSeenAt,
		EndedAt:    sess.EndedAt,
	}
	if dbState, stErr := s.repo.GetSessionTerminationState(ctx, sess.ID); stErr == nil {
		termState = dbState
	}
	presenceLastSeen, pulseState := s.terminationPresence(ctx, sess.ID)
	return domain.IsSessionProcessDead(termState, presenceLastSeen, pulseState, now, domain.DeadSessionInactiveAfter)
}

func (s *OrchestrationService) terminationPresence(ctx context.Context, sessionID int64) (*time.Time, string) {
	if s.ephemeral == nil {
		return nil, ""
	}
	p, pErr := s.ephemeral.GetPresence(ctx, sessionID)
	if pErr != nil || p == nil {
		return nil, ""
	}
	var presenceLastSeen *time.Time
	if p.LastPulseAt != nil {
		t := *p.LastPulseAt
		presenceLastSeen = &t
	} else if !p.LastSeenAt.IsZero() {
		t := p.LastSeenAt
		presenceLastSeen = &t
	}
	return presenceLastSeen, p.PulseState
}

// closeDeadSessionTermination applies the dead-session termination mode
// (agora_seul): if the underlying process is dead and non-wakeable, close
// immediately in Odea without dispatching a host action.
func (s *OrchestrationService) closeDeadSessionTermination(ctx context.Context, actor domain.Actor, sess domain.SessionDetail, reason string, endReason apiv3.SessionEndReason, now time.Time, termCtx terminationContext) (domain.Action, error) {
	deadReason := "dead or non-wakeable process: closed in Odea only"
	agoraParamsJSON, agoraResultJSON, err := agoraOnlyTerminatePayloads(deadReason, sess.ID, reason, endReason)
	if err != nil {
		return domain.Action{}, err
	}
	var created domain.Action
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		c, txErr := s.closeDeadSessionInTx(txCtx, actor, sess, endReason, agoraParamsJSON, agoraResultJSON, now, termCtx)
		created = c
		return txErr
	})
	if err != nil {
		return domain.Action{}, err
	}
	return created, nil
}

func (s *OrchestrationService) closeDeadSessionInTx(txCtx context.Context, actor domain.Actor, sess domain.SessionDetail, endReason apiv3.SessionEndReason, agoraParamsJSON, agoraResultJSON []byte, now time.Time, termCtx terminationContext) (domain.Action, error) {
	sid := sess.ID
	finishedAt := now
	created, txErr := s.repo.CreateAction(txCtx, domain.Action{
		Type:               domain.ActionTypeSessionTerminate,
		TargetSessionID:    &sid,
		RequesterKind:      requesterKindOf(actor),
		RequesterAgentID:   termCtx.reqAgentID,
		RequesterSessionID: termCtx.reqSessionID,
		RequesterHandle:    termCtx.handle,
		OriginThreadID:     termCtx.originThreadID,
		ParentActionID:     termCtx.parentActionID,
		Depth:              1,
		State:              domain.ActionStateDone,
		Parameters:         agoraParamsJSON,
		Result:             agoraResultJSON,
		RequestedAt:        now,
		FinishedAt:         &finishedAt,
	})
	if txErr != nil {
		return domain.Action{}, txErr
	}
	if _, txErr = s.sessions.CloseSession(txCtx, sess.ID, endReason, now); txErr != nil {
		return domain.Action{}, txErr
	}
	if txErr = s.repo.RemoveSessionFromOpenThreads(txCtx, sess.ID); txErr != nil {
		return domain.Action{}, txErr
	}
	return created, nil
}

// agoraOnlyTerminatePayloads builds the parameters and the result of a terminate
// gesture that stays in Odea because there is no process to ask.
func agoraOnlyTerminatePayloads(detail string, sessionID int64, comment string, endReason apiv3.SessionEndReason) ([]byte, []byte, error) {
	if !endReason.IsWritten() {
		return nil, nil, fmt.Errorf("agora_seul terminate payload: invalid end_reason %q", endReason)
	}
	agoraParams := map[string]any{
		"mode":       domain.TerminateModeAgoraOnly,
		"reason":     detail,
		"session_id": sessionID,
		"end_reason": string(endReason),
	}
	if trimmed := strings.TrimSpace(comment); trimmed != "" {
		agoraParams["comment"] = trimmed
	}
	agoraParamsJSON, err := json.Marshal(agoraParams)
	if err != nil {
		return nil, nil, fmt.Errorf("marshal agora_seul terminate parameters: %w", err)
	}
	agoraResultJSON, err := json.Marshal(map[string]any{
		"status": "done",
		"mode":   domain.TerminateModeAgoraOnly,
		"detail": detail,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("marshal agora_seul terminate result: %w", err)
	}
	return agoraParamsJSON, agoraResultJSON, nil
}

// sleepingEndInput is what a sleeping-session end gesture carries: the session
// it closes, the gesture's reason, and the requester the done action records.
type sleepingEndInput struct {
	SessionID          int64
	Reason             string
	CancelReason       string
	RequesterKind      string
	RequesterAgentID   *int64
	RequesterSessionID *int64
	RequesterHandle    string
	OriginThreadID     *int64
	ParentActionID     *int64
}

// sleepCancelReason is the reason kept on the abandoned handoff: who cancelled
// the sleep, and why.
func sleepCancelReason(handle, reason string) string {
	cancelReason := strings.TrimSpace(reason)
	if handle != "" {
		if cancelReason == "" {
			cancelReason = fmt.Sprintf("sleep cancelled by %s", handle)
		} else {
			cancelReason = fmt.Sprintf("sleep cancelled by %s: %s", handle, cancelReason)
		}
	}
	if cancelReason == "" {
		cancelReason = "sleep cancelled"
	}
	return cancelReason
}

// endSleepingSession ends a session that went to sleep in a warm hibernation. No
// process runs, so nothing is asked of a host and the answer carries the existing
// agora_only mode. The sleep is cancelled and the session closed in one
// transaction: the handoff becomes abandoned — who asked and why, its note kept
// readable, seen_at set so it is never reported as left in place — and only then
// does the session leave its threads, which the close does for an ordinary
// session but skips while a hibernated handoff remains. moved is false when a
// wake-up claimed the row first: the wake-up wins, and nothing was moved.
func (s *OrchestrationService) endSleepingSession(ctx context.Context, in sleepingEndInput, now time.Time) (domain.Action, bool, error) {
	detail := "sleeping session: sleep cancelled, ended in Odea only"
	paramsJSON, resultJSON, err := agoraOnlyTerminatePayloads(detail, in.SessionID, in.Reason, apiv3.SessionEndStopRequested)
	if err != nil {
		return domain.Action{}, false, err
	}
	sid := in.SessionID
	finishedAt := now
	var created domain.Action
	var moved bool
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		var aErr error
		moved, aErr = s.repo.AbandonHibernatedHandoff(txCtx, in.SessionID, in.CancelReason, now)
		if aErr != nil {
			return aErr
		}
		if !moved {
			return nil
		}
		c, txErr := s.repo.CreateAction(txCtx, domain.Action{
			Type:               domain.ActionTypeSessionTerminate,
			TargetSessionID:    &sid,
			RequesterKind:      in.RequesterKind,
			RequesterAgentID:   in.RequesterAgentID,
			RequesterSessionID: in.RequesterSessionID,
			RequesterHandle:    in.RequesterHandle,
			OriginThreadID:     in.OriginThreadID,
			ParentActionID:     in.ParentActionID,
			Depth:              1,
			State:              domain.ActionStateDone,
			Parameters:         paramsJSON,
			Result:             resultJSON,
			RequestedAt:        now,
			FinishedAt:         &finishedAt,
		})
		if txErr != nil {
			return txErr
		}
		if txErr = s.sessions.ReplaceHibernatedEndReason(txCtx, in.SessionID, apiv3.SessionEndStopRequested); txErr != nil {
			return txErr
		}
		if _, txErr = s.sessions.CloseSession(txCtx, in.SessionID, apiv3.SessionEndStopRequested, now); txErr != nil {
			return txErr
		}
		if txErr = s.repo.RemoveSessionFromOpenThreads(txCtx, in.SessionID); txErr != nil {
			return txErr
		}
		created = c
		return nil
	})
	if err != nil {
		return domain.Action{}, false, err
	}
	return created, moved, nil
}

// EndSleepingSession ends a session that went to sleep in a warm hibernation on
// behalf of the end-without-thread loop: the same gesture as the screen's end —
// the sleep is abandoned with the reason, the session is closed in Odea only —
// but without an actor: the loop asks as Odea. It reports false when the session
// is gone or a wake-up claimed the handoff first: the wake-up wins, and there is
// nothing left to end.
func (s *OrchestrationService) EndSleepingSession(ctx context.Context, sessionID int64, reason string, now time.Time) (bool, error) {
	sess, err := s.sessions.GetSessionByID(ctx, sessionID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return false, nil
		}
		return false, err
	}
	var parentActionID, originThreadID *int64
	if spawnAct, spawnErr := s.repo.FindSpawnActionForSession(ctx, sess.ID, sess.MachineID, sess.SessionKey); spawnErr == nil {
		parentActionID = &spawnAct.ID
		originThreadID = spawnAct.OriginThreadID
	}
	const handle = "Odea"
	_, moved, err := s.endSleepingSession(ctx, sleepingEndInput{
		SessionID:       sess.ID,
		Reason:          reason,
		CancelReason:    sleepCancelReason(handle, reason),
		RequesterKind:   "operator",
		RequesterHandle: handle,
		OriginThreadID:  originThreadID,
		ParentActionID:  parentActionID,
	}, now)
	if err != nil {
		return false, err
	}
	return moved, nil
}

func (s *OrchestrationService) queueTerminateAction(ctx context.Context, actor domain.Actor, sess domain.SessionDetail, tool, reason string, endReason apiv3.SessionEndReason, now time.Time, termCtx terminationContext) (domain.Action, error) {
	paramsJSON, err := marshalTerminateActionParams(terminatePayloadInput{
		MachineID:  sess.MachineID,
		SessionID:  sess.ID,
		Tool:       tool,
		SessionKey: sess.SessionKey,
		Code:       sess.Code,
		PID:        sess.PID,
		CWD:        sess.CWD,
		Reason:     reason,
		EndReason:  endReason,
		SpawnAct:   termCtx.spawnAct,
	})
	if err != nil {
		return domain.Action{}, err
	}
	var created domain.Action
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		c, txErr := s.queueTerminateActionInTx(txCtx, actor, sess, paramsJSON, now, termCtx)
		created = c
		return txErr
	})
	if err != nil {
		return domain.Action{}, err
	}
	return created, nil
}

func (s *OrchestrationService) queueTerminateActionInTx(txCtx context.Context, actor domain.Actor, sess domain.SessionDetail, paramsJSON []byte, now time.Time, termCtx terminationContext) (domain.Action, error) {
	sid := sess.ID
	created, txErr := s.repo.CreateAction(txCtx, domain.Action{
		Type:               domain.ActionTypeSessionTerminate,
		TargetSessionID:    &sid,
		RequesterKind:      requesterKindOf(actor),
		RequesterAgentID:   termCtx.reqAgentID,
		RequesterSessionID: termCtx.reqSessionID,
		RequesterHandle:    termCtx.handle,
		OriginThreadID:     termCtx.originThreadID,
		ParentActionID:     termCtx.parentActionID,
		Depth:              1,
		State:              domain.ActionStateRequested,
		Parameters:         paramsJSON,
		RequestedAt:        now,
	})
	if txErr != nil {
		return domain.Action{}, txErr
	}
	// Silently cancel any pending non-hibernated handoff_note handoffs so
	// the sweeper never emits a "remains in place" alert while the host
	// connector is terminating the session. Hibernated handoffs are left
	// untouched.
	if _, txErr = s.repo.SilentlyCancelPendingHandoffNotes(txCtx, sess.ID, "session terminated", now); txErr != nil {
		return domain.Action{}, txErr
	}
	return created, nil
}

// ListUIHandoffs returns the handoffs of the actor, platform administrator included.
func (s *OrchestrationService) ListUIHandoffs(ctx context.Context, actor domain.Actor, includeSeen bool, limit int) ([]domain.Handoff, error) {
	if actor.Kind != domain.ActorOperator && !actor.CanAdmin() {
		return nil, domain.Forbidden(
			apiv3.CodeUIOnly,
			"Handoff overview is reserved for human operators.",
			"Authenticate through the web interface.",
		)
	}
	return s.repo.ListHandoffsByOwner(ctx, actor.UserID, includeSeen, limit)
}

// MarkHandoffSeen marks a handoff as acknowledged in the UI.
func (s *OrchestrationService) MarkHandoffSeen(ctx context.Context, actor domain.Actor, handoffID int64) (domain.Handoff, error) {
	if actor.Kind != domain.ActorOperator && !actor.CanAdmin() {
		return domain.Handoff{}, domain.Forbidden(
			apiv3.CodeUIOnly,
			"Marking handoffs seen is reserved for human operators.",
			"Authenticate through the web interface.",
		)
	}
	h, err := s.repo.MarkHandoffSeen(ctx, handoffID, actor.UserID, s.clock.Now().UTC())
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.Handoff{}, domain.NotFound(
				apiv3.CodeNoHandoff,
				fmt.Sprintf("Handoff %d was not found.", handoffID),
				"Verify the handoff identifier.",
			)
		}
		return domain.Handoff{}, err
	}
	return h, nil
}
