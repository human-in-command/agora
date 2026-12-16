package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

// TerminateSession queues a terminate action for an open session and wakes its machine connector.
func (s *OrchestrationService) TerminateSession(ctx context.Context, actor domain.Actor, sessionID int64, reason string) (domain.Action, error) {
	sess, err := s.loadTerminableSession(ctx, actor, sessionID)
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
	if s.isDeadSessionForTermination(ctx, sess, now) {
		return s.closeDeadSessionTermination(ctx, actor, sess, reason, now, termCtx)
	}
	created, err := s.queueTerminateAction(ctx, actor, sess, tool, reason, now, termCtx)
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

func (s *OrchestrationService) loadTerminableSession(ctx context.Context, actor domain.Actor, sessionID int64) (domain.SessionDetail, error) {
	if !actor.IsAuthenticated() || actor.Kind == domain.ActorGateway {
		return domain.SessionDetail{}, domain.Forbidden(
			apiv3.CodeAccessDenied,
			"External gateways cannot terminate sessions.",
			"Authenticate as a session, machine, or operator.",
		)
	}
	sess, err := s.sessions.GetSessionByID(ctx, sessionID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.SessionDetail{}, domain.NotFound(
				apiv3.CodeUnknownSession,
				fmt.Sprintf("Session %d was not found.", sessionID),
				"Verify the session identifier.",
			)
		}
		return domain.SessionDetail{}, err
	}
	if !actor.CanAdmin() && sess.OwnerUserID != actor.UserID {
		return domain.SessionDetail{}, domain.Forbidden(
			apiv3.CodeForeignSession,
			"You cannot terminate a session belonging to another owner.",
			"Target a session within your own workspace.",
		)
	}
	if sess.EndedAt != nil {
		return domain.SessionDetail{}, domain.Conflict(
			apiv3.CodeSessionEnded,
			fmt.Sprintf("Session %d has already ended.", sessionID),
			"No termination action is needed.",
		)
	}
	return sess, nil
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
func (s *OrchestrationService) closeDeadSessionTermination(ctx context.Context, actor domain.Actor, sess domain.SessionDetail, reason string, now time.Time, termCtx terminationContext) (domain.Action, error) {
	deadReason := "dead or non-wakeable process: closed in Odea only"
	agoraParams := map[string]any{
		"mode":       domain.TerminateModeAgoraOnly,
		"reason":     deadReason,
		"session_id": sess.ID,
	}
	if trimmed := strings.TrimSpace(reason); trimmed != "" {
		agoraParams["comment"] = trimmed
	}
	agoraParamsJSON, err := json.Marshal(agoraParams)
	if err != nil {
		return domain.Action{}, fmt.Errorf("marshal agora_seul terminate parameters: %w", err)
	}
	agoraResultJSON, err := json.Marshal(map[string]any{
		"status": "done",
		"mode":   domain.TerminateModeAgoraOnly,
		"detail": deadReason,
	})
	if err != nil {
		return domain.Action{}, fmt.Errorf("marshal agora_seul terminate result: %w", err)
	}
	var created domain.Action
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		c, txErr := s.closeDeadSessionInTx(txCtx, actor, sess, agoraParamsJSON, agoraResultJSON, now, termCtx)
		created = c
		return txErr
	})
	if err != nil {
		return domain.Action{}, err
	}
	return created, nil
}

func (s *OrchestrationService) closeDeadSessionInTx(txCtx context.Context, actor domain.Actor, sess domain.SessionDetail, agoraParamsJSON, agoraResultJSON []byte, now time.Time, termCtx terminationContext) (domain.Action, error) {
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
	if _, txErr = s.sessions.CloseSession(txCtx, sess.ID, "detached", now); txErr != nil {
		return domain.Action{}, txErr
	}
	if txErr = s.repo.RemoveSessionFromOpenThreads(txCtx, sess.ID); txErr != nil {
		return domain.Action{}, txErr
	}
	return created, nil
}

func (s *OrchestrationService) queueTerminateAction(ctx context.Context, actor domain.Actor, sess domain.SessionDetail, tool, reason string, now time.Time, termCtx terminationContext) (domain.Action, error) {
	paramsMap := buildTerminateActionParams(terminatePayloadInput{
		MachineID:  sess.MachineID,
		SessionID:  sess.ID,
		Tool:       tool,
		SessionKey: sess.SessionKey,
		Code:       sess.Code,
		PID:        sess.PID,
		CWD:        sess.CWD,
		Reason:     reason,
		SpawnAct:   termCtx.spawnAct,
	})
	paramsJSON, err := json.Marshal(paramsMap)
	if err != nil {
		return domain.Action{}, fmt.Errorf("marshal terminate parameters: %w", err)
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
