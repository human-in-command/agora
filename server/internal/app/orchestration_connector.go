package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"odea/server/internal/domain"
	"odea/server/internal/ports"
	"odea/shared/apiv3"
)

// ConnectorActionsResult is the outcome of one GET /api/v3/connector/actions poll.
type ConnectorActionsResult struct {
	Actions []domain.Action
	// ConfigVersion is the version of the polling machine's own configuration
	// (see ConnectorConfigView.Version); empty when it could not be read.
	ConfigVersion string
}

// WaitConnectorActions implements event-driven long-polling for GET
// /api/v3/connector/actions. knownConfig is the configuration version the
// connector last read: the poll ends as soon as the machine's version differs
// from it, without waiting for an action.
func (s *OrchestrationService) WaitConnectorActions(ctx context.Context, actor domain.Actor, knownConfig string, wait time.Duration) (ConnectorActionsResult, error) {
	if actor.Kind != domain.ActorMachine || actor.MachineID <= 0 {
		return ConnectorActionsResult{}, domain.Forbidden(
			apiv3.CodeConnectorOnly,
			"Only enrolled machine connectors may poll connector actions.",
			"Authenticate with a machine X-Odea-Token.",
		)
	}
	if wait < 0 {
		wait = 0
	}
	if wait > 55*time.Second {
		wait = 55 * time.Second
	}

	res, err := s.pollMachineActions(ctx, actor)
	if err != nil {
		return ConnectorActionsResult{}, err
	}
	if knownConfig == "" {
		// The connector holds no version to compare with: only a change made
		// during this poll wakes it, otherwise it would never wait.
		knownConfig = res.ConfigVersion
	}
	ready := func(r ConnectorActionsResult) bool {
		return len(r.Actions) > 0 || (r.ConfigVersion != "" && r.ConfigVersion != knownConfig)
	}
	if ready(res) || wait == 0 || s.bus == nil {
		return res, nil
	}

	sub, err := s.bus.Subscribe(ctx, actionChannel(actor.MachineID))
	if err != nil {
		return ConnectorActionsResult{}, fmt.Errorf("subscribe to machine action channel: %w", err)
	}
	defer func() { _ = sub.Close() }()

	// Re-check after subscribing to close the race window between initial claim and subscribe.
	res, err = s.pollMachineActions(ctx, actor)
	if err != nil || ready(res) {
		return res, err
	}

	timer := time.NewTimer(wait)
	defer timer.Stop()

	for {
		select {
		case <-ctx.Done():
			return res, nil
		case <-timer.C:
			return res, nil
		case _, ok := <-sub.Events():
			if !ok {
				return res, nil
			}
			res, err = s.pollMachineActions(ctx, actor)
			if err != nil || ready(res) {
				return res, err
			}
		}
	}
}

// pollMachineActions claims the machine's actions and reads its configuration
// version. Claimed actions are never lost to a failed version read: the version
// is then left empty and the next poll carries it.
func (s *OrchestrationService) pollMachineActions(ctx context.Context, actor domain.Actor) (ConnectorActionsResult, error) {
	actions, err := s.claimMachineActions(ctx, actor, 20)
	if err != nil {
		return ConnectorActionsResult{}, err
	}
	res := ConnectorActionsResult{Actions: actions}
	if choices, err := s.repo.ListInventoryChoicesByMachine(ctx, actor.MachineID); err == nil {
		res.ConfigVersion = connectorConfigVersion(choices)
	}
	return res, nil
}

// WaitConnectorEvents implements event-driven long-polling for POST /api/v3/connector/wait.
func (s *OrchestrationService) WaitConnectorEvents(ctx context.Context, actor domain.Actor, wait time.Duration) (ConnectorWaitResult, error) {
	if actor.Kind != domain.ActorMachine || actor.MachineID <= 0 {
		return ConnectorWaitResult{}, domain.Forbidden(
			apiv3.CodeConnectorOnly,
			"Only enrolled machine connectors may call /api/v3/connector/wait.",
			"Authenticate with a machine X-Odea-Token.",
		)
	}
	if wait < 0 {
		wait = 0
	}
	if wait > 55*time.Second {
		wait = 55 * time.Second
	}

	actions, err := s.claimMachineActions(ctx, actor, 20)
	if err != nil {
		return ConnectorWaitResult{}, err
	}
	if len(actions) > 0 || wait == 0 || s.bus == nil {
		return ConnectorWaitResult{
			Actions:    actions,
			Woken:      len(actions) > 0,
			ServerTime: s.clock.Now().UTC(),
		}, nil
	}

	sub, err := s.bus.Subscribe(ctx, actionChannel(actor.MachineID), connectorChannel(actor.MachineID))
	if err != nil {
		return ConnectorWaitResult{}, fmt.Errorf("subscribe to connector wait channels: %w", err)
	}
	defer func() { _ = sub.Close() }()

	actions, err = s.claimMachineActions(ctx, actor, 20)
	if err != nil {
		return ConnectorWaitResult{}, err
	}
	if len(actions) > 0 {
		return ConnectorWaitResult{
			Actions:    actions,
			Woken:      true,
			ServerTime: s.clock.Now().UTC(),
		}, nil
	}

	timer := time.NewTimer(wait)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return ConnectorWaitResult{Actions: []domain.Action{}, ServerTime: s.clock.Now().UTC()}, nil
	case <-timer.C:
		return ConnectorWaitResult{Actions: []domain.Action{}, ServerTime: s.clock.Now().UTC()}, nil
	case _, ok := <-sub.Events():
		if !ok {
			return ConnectorWaitResult{Actions: []domain.Action{}, ServerTime: s.clock.Now().UTC()}, nil
		}
		actions, err = s.claimMachineActions(ctx, actor, 20)
		if err != nil {
			return ConnectorWaitResult{}, err
		}
		return ConnectorWaitResult{
			Actions:    actions,
			Woken:      true,
			ServerTime: s.clock.Now().UTC(),
		}, nil
	}
}

// ReportActionResult records the outcome of a connector action.
func (s *OrchestrationService) ReportActionResult(ctx context.Context, actor domain.Actor, actionID int64, in ActionResultInput) (domain.Action, error) {
	if actor.Kind != domain.ActorMachine && !actor.CanAdmin() {
		return domain.Action{}, domain.Forbidden(
			apiv3.CodeConnectorOnly,
			"Only machine connectors or operators can report action results.",
			"Authenticate with a machine token.",
		)
	}
	state, err := normalizeActionResultState(in.State)
	if err != nil {
		return domain.Action{}, err
	}
	existing, err := s.loadReportableAction(ctx, actor, actionID)
	if err != nil {
		return domain.Action{}, err
	}
	payload, rawResult, err := buildActionResultPayload(in)
	if err != nil {
		return domain.Action{}, err
	}
	now := s.clock.Now().UTC()
	updated, postedFailures, err := s.completeActionResultTx(ctx, existing, state, rawResult, in, payload, now)
	if err != nil {
		return domain.Action{}, err
	}
	s.publishPostedActionFailures(ctx, updated, postedFailures, now)
	updated = s.attachSpawnedSessionByKeyAfterResult(ctx, actor, updated, payload)
	s.updateFreeAccountBackoffAfterAction(ctx, actor, updated, in, payload, now)
	return updated, nil
}

func normalizeActionResultState(raw string) (string, error) {
	state := strings.ToLower(strings.TrimSpace(raw))
	if state == "unsupported" {
		state = domain.ActionStateRejected
	}
	switch state {
	case domain.ActionStateDone, domain.ActionStateFailed, domain.ActionStateRejected, domain.ActionStateCancelled:
		return state, nil
	default:
		return "", domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Action result state must be one of done, failed, rejected, or cancelled.",
			"Set 'state' to done, failed, rejected, or cancelled.",
			apiv3.FieldProblem{Name: "state", Problem: "invalid terminal state"},
		)
	}
}

func (s *OrchestrationService) loadReportableAction(ctx context.Context, actor domain.Actor, actionID int64) (domain.Action, error) {
	existing, err := s.repo.GetActionByID(ctx, actionID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.Action{}, domain.NotFound(
				domain.CodeActionNotFound,
				fmt.Sprintf("Action %d was not found.", actionID),
				"Verify the action identifier.",
			)
		}
		return domain.Action{}, err
	}
	if actor.Kind == domain.ActorMachine && !actor.CanAdmin() {
		machID, _, ownErr := s.repo.GetActionOwnership(ctx, actionID)
		if ownErr != nil {
			return domain.Action{}, ownErr
		}
		if machID != actor.MachineID {
			return domain.Action{}, domain.Forbidden(
				apiv3.CodeForeignSession,
				"You cannot report a result for an action targeting another machine.",
				"Authenticate with the target machine token.",
			)
		}
	}
	return existing, nil
}

func buildActionResultPayload(in ActionResultInput) (map[string]any, []byte, error) {
	payload := make(map[string]any, len(in.Result)+2)
	for k, v := range in.Result {
		payload[k] = v
	}
	if detail := strings.TrimSpace(in.Detail); detail != "" {
		payload["detail"] = detail
	}
	if errText := strings.TrimSpace(in.Error); errText != "" {
		payload["error"] = errText
	}
	rawResult, err := json.Marshal(payload)
	if err != nil {
		return nil, nil, fmt.Errorf("marshal action result: %w", err)
	}
	return payload, rawResult, nil
}

type postedActionFailure struct {
	threadID int64
	msgID    int64
}

func (s *OrchestrationService) completeActionResultTx(ctx context.Context, existing domain.Action, state string, rawResult []byte, in ActionResultInput, payload map[string]any, now time.Time) (domain.Action, []postedActionFailure, error) {
	var updated domain.Action
	var postedFailures []postedActionFailure
	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		u, pf, txErr := s.completeActionResultInTx(txCtx, existing, state, rawResult, in, payload, now)
		updated = u
		postedFailures = pf
		return txErr
	})
	if err != nil {
		return domain.Action{}, nil, err
	}
	return updated, postedFailures, nil
}

func (s *OrchestrationService) completeActionResultInTx(txCtx context.Context, existing domain.Action, state string, rawResult []byte, in ActionResultInput, payload map[string]any, now time.Time) (domain.Action, []postedActionFailure, error) {
	termEndReason, err := s.validatedTerminateEndReason(existing, state)
	if err != nil {
		return domain.Action{}, nil, err
	}
	updated, txErr := s.repo.CompleteAction(txCtx, existing.ID, state, rawResult, now)
	if errors.Is(txErr, domain.ErrConflict) {
		return domain.Action{}, nil, domain.Conflict(
			domain.CodeActionAlreadyFinished,
			fmt.Sprintf("Action %d is already in terminal state %q.", existing.ID, existing.State),
			"Reload the action state; terminal actions cannot be completed twice.",
		)
	}
	if txErr != nil {
		return domain.Action{}, nil, txErr
	}
	if txErr = s.applyConfirmedSessionEffortInTx(txCtx, updated, now); txErr != nil {
		return domain.Action{}, nil, txErr
	}
	if txErr = s.closeTerminatedSessionInTx(txCtx, updated, termEndReason, now); txErr != nil {
		return domain.Action{}, nil, txErr
	}
	postedFailures, txErr := s.postSpawnFailureMessagesInTx(txCtx, updated, in, payload, now)
	if txErr != nil {
		return domain.Action{}, nil, txErr
	}
	return updated, postedFailures, nil
}

func (s *OrchestrationService) applyConfirmedSessionEffortInTx(txCtx context.Context, updated domain.Action, now time.Time) error {
	// The machine confirmed the new effort: only now is it the session's.
	if updated.Type != domain.ActionTypeSessionEffortSet || updated.State != domain.ActionStateDone ||
		updated.TargetSessionID == nil || s.sessions == nil {
		return nil
	}
	var p struct {
		Reasoning string `json:"reasoning"`
	}
	if json.Unmarshal(updated.Parameters, &p) != nil || p.Reasoning == "" {
		return nil
	}
	return s.sessions.UpdateSessionReasoning(txCtx, *updated.TargetSessionID, p.Reasoning, now)
}

func (s *OrchestrationService) postSpawnFailureMessagesInTx(txCtx context.Context, updated domain.Action, in ActionResultInput, payload map[string]any, now time.Time) ([]postedActionFailure, error) {
	// Echo spawn failures/rejections into the target and origin threads on
	// the first transition into a terminal failure state so callers and
	// humans see the failure live in context.
	if !isSpawnActionType(updated.Type) ||
		(updated.State != domain.ActionStateFailed && updated.State != domain.ActionStateRejected) {
		return nil, nil
	}
	targetTID, originTID := extractSpawnActionThreads(updated)
	notifyThreads := uniquePositiveThreadIDs(targetTID, originTID)
	if len(notifyThreads) == 0 {
		return nil, nil
	}
	reason := extractActionFailureReason(in, payload)
	content, evData := formatSpawnFailureMessage(updated, reason, extractActionReasonCode(payload))
	var postedFailures []postedActionFailure
	for _, tid := range notifyThreads {
		mid, pErr := s.repo.PostThreadSystemMessage(txCtx, tid, content, "launch_failed", evData, now)
		if pErr != nil {
			return nil, pErr
		}
		if mid > 0 {
			postedFailures = append(postedFailures, postedActionFailure{threadID: tid, msgID: mid})
		}
	}
	return postedFailures, nil
}

func (s *OrchestrationService) publishPostedActionFailures(ctx context.Context, updated domain.Action, postedFailures []postedActionFailure, now time.Time) {
	for _, pf := range postedFailures {
		wakeupPayload := map[string]any{
			"thread_id":  pf.threadID,
			"message_id": pf.msgID,
			"action_id":  updated.ID,
			"event":      "launch_failed",
			"state":      updated.State,
		}
		if s.messaging != nil {
			s.messaging.PublishThreadWakeup(ctx, pf.threadID, "message_created", wakeupPayload, now)
		} else if s.bus != nil {
			if raw, mErr := json.Marshal(wakeupPayload); mErr == nil {
				ch := fmt.Sprintf("thread_%d", pf.threadID)
				_ = s.bus.Publish(ctx, ch, ports.Event{
					Channel:    ch,
					Type:       "message_created",
					Payload:    raw,
					OccurredAt: now,
				})
			}
		}
	}
}

// attachSpawnedSessionByKeyAfterResult handles the race where the spawned
// session declared itself before actions/{id}/result arrived: auto-join it
// immediately by session_key.
func (s *OrchestrationService) attachSpawnedSessionByKeyAfterResult(ctx context.Context, actor domain.Actor, updated domain.Action, payload map[string]any) domain.Action {
	if !isSpawnActionType(updated.Type) || updated.State != domain.ActionStateDone || updated.TargetSessionID != nil {
		return updated
	}
	sessionKey, _ := payload["session_key"].(string)
	if strings.TrimSpace(sessionKey) == "" {
		return updated
	}
	targetMachineID := actor.MachineID
	if targetMachineID <= 0 {
		if mid, _, ownErr := s.repo.GetActionOwnership(ctx, updated.ID); ownErr == nil {
			targetMachineID = mid
		}
	}
	if targetMachineID <= 0 || s.sessions == nil {
		return updated
	}
	sess, findErr := s.sessions.FindActiveSessionByKey(ctx, targetMachineID, strings.TrimSpace(sessionKey))
	if findErr != nil {
		return updated
	}
	_ = s.attachSpawnedSession(ctx, updated, sess)
	if reloaded, getErr := s.repo.GetActionByID(ctx, updated.ID); getErr == nil {
		return reloaded
	}
	return updated
}

// validatedTerminateEndReason verifies before state transition that a
// completing terminate action carries a valid written end_reason so a bad
// action is refused without marking it done.
func (s *OrchestrationService) validatedTerminateEndReason(act domain.Action, state string) (apiv3.SessionEndReason, error) {
	if !isTerminateActionType(act.Type) || state != domain.ActionStateDone || s.sessions == nil {
		return "", nil
	}
	if terminateResultSessionID(act) <= 0 {
		return "", nil
	}
	return terminateActionEndReason(act)
}

// closeTerminatedSessionInTx marks the target session as ended inside the
// action-completion transaction when a terminate action finishes cleanly.
func (s *OrchestrationService) closeTerminatedSessionInTx(txCtx context.Context, updated domain.Action, endReason apiv3.SessionEndReason, now time.Time) error {
	if !endReason.IsWritten() || s.sessions == nil {
		return nil
	}
	targetSessionID := terminateResultSessionID(updated)
	if targetSessionID <= 0 {
		return nil
	}
	sess, sErr := s.sessions.GetSessionByID(txCtx, targetSessionID)
	if sErr != nil {
		if errors.Is(sErr, domain.ErrNotFound) {
			return nil
		}
		return sErr
	}
	if sess.EndedAt == nil {
		if _, cErr := s.sessions.CloseSession(txCtx, targetSessionID, endReason, now); cErr != nil {
			return cErr
		}
	}
	return nil
}

func terminateResultSessionID(updated domain.Action) int64 {
	if updated.TargetSessionID != nil && *updated.TargetSessionID > 0 {
		return *updated.TargetSessionID
	}
	if len(updated.Parameters) == 0 {
		return 0
	}
	var p struct {
		SessionID int64 `json:"session_id"`
	}
	if json.Unmarshal(updated.Parameters, &p) == nil && p.SessionID > 0 {
		return p.SessionID
	}
	return 0
}
