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

// TerminateLaunchAction stops a pending or completed launch action by its action ID.
func (s *OrchestrationService) TerminateLaunchAction(ctx context.Context, actor domain.Actor, actionID int64, reason string) (domain.Action, *int64, error) {
	act, ownerMachID, err := s.loadTerminableLaunchAction(ctx, actor, actionID)
	if err != nil {
		return domain.Action{}, nil, err
	}
	if termAct, sid, handled, err := s.terminateLaunchedSessionIfDeclared(ctx, actor, act, reason); handled {
		return termAct, &sid, err
	}
	if err := s.checkLaunchTerminationLauncher(ctx, actor, act, ownerMachID); err != nil {
		return domain.Action{}, nil, err
	}
	machineID, paramsJSON := launchTerminationParams(act, ownerMachID, reason)
	now := s.clock.Now().UTC()
	created, err := s.queueLaunchTerminationAction(ctx, actor, act, paramsJSON, now)
	if err != nil {
		return domain.Action{}, nil, err
	}
	if machineID > 0 {
		s.publishMachineWake(ctx, machineID, "action.requested", map[string]any{
			"action_id":        created.ID,
			"type":             created.Type,
			"launch_action_id": act.ID,
		})
	}
	return created, nil, nil
}

func (s *OrchestrationService) loadTerminableLaunchAction(ctx context.Context, actor domain.Actor, actionID int64) (domain.Action, int64, error) {
	if !actor.IsAuthenticated() || actor.Kind == domain.ActorGateway {
		return domain.Action{}, 0, domain.Forbidden(
			apiv3.CodeAccessDenied,
			"External gateways cannot terminate launch actions.",
			"Authenticate as a session, machine, or operator.",
		)
	}
	act, err := s.repo.GetActionByID(ctx, actionID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.Action{}, 0, domain.NotFound(
				domain.CodeActionNotFound,
				fmt.Sprintf("Launch action %d was not found.", actionID),
				"Verify the action identifier.",
			)
		}
		return domain.Action{}, 0, err
	}
	if act.Type != domain.ActionTypeSessionSpawn && act.Type != "launch" {
		return domain.Action{}, 0, domain.NotFound(
			domain.CodeActionNotFound,
			fmt.Sprintf("Action %d is not a launch action.", actionID),
			"Provide the identifier of a launch action.",
		)
	}
	ownerMachID, ownerUserID, ownErr := s.repo.GetActionOwnership(ctx, actionID)
	if ownErr != nil {
		return domain.Action{}, 0, ownErr
	}
	if !actor.CanAdmin() && ownerUserID != actor.UserID {
		return domain.Action{}, 0, domain.Forbidden(
			apiv3.CodeForeignSession,
			"You cannot terminate a launch action belonging to another owner.",
			"Target an action within your own workspace.",
		)
	}
	return act, ownerMachID, nil
}

// terminateLaunchedSessionIfDeclared terminates the launched session when it
// already declared itself: the active session currently holding its handoff
// lineage (or the original session if it is still active or nothing remains
// active in the lineage).
func (s *OrchestrationService) terminateLaunchedSessionIfDeclared(ctx context.Context, actor domain.Actor, act domain.Action, reason string) (domain.Action, int64, bool, error) {
	if len(act.Result) == 0 {
		return domain.Action{}, 0, false, nil
	}
	var resMap map[string]any
	if json.Unmarshal(act.Result, &resMap) != nil {
		return domain.Action{}, 0, false, nil
	}
	rawSID, ok := resMap["session_id"]
	if !ok {
		return domain.Action{}, 0, false, nil
	}
	f, ok := rawSID.(float64)
	if !ok || int64(f) <= 0 {
		return domain.Action{}, 0, false, nil
	}
	sid := s.resolveActiveLineageTarget(ctx, int64(f))
	termAct, err := s.TerminateSession(ctx, actor, sid, reason)
	return termAct, sid, true, err
}

func (s *OrchestrationService) checkLaunchTerminationLauncher(ctx context.Context, actor domain.Actor, act domain.Action, ownerMachID int64) error {
	// Enforce termination hierarchy even before the launched session declares itself:
	// operators and the target machine may always cancel; agent sessions may only cancel
	// launches initiated by themselves (or by a session in their handoff lineage).
	var lineage []int64
	if actor.Kind == domain.ActorSession && actor.SessionID > 0 {
		if lin, linErr := s.repo.GetSessionLineage(ctx, actor.SessionID); linErr == nil {
			lineage = lin
		}
	}
	var launchRequesters []int64
	if act.RequesterSessionID != nil && *act.RequesterSessionID > 0 {
		launchRequesters = []int64{*act.RequesterSessionID}
	}
	if !domain.CanTerminateSession(actor, 0, ownerMachID, lineage, launchRequesters) {
		return domain.Forbidden(
			domain.CodeNotLauncher,
			fmt.Sprintf("Launch action %d can only be terminated by its owner/operator or by the session that initiated it.", act.ID),
			"Ask the spawning session in the thread, or the human operator.",
		)
	}
	return nil
}

func launchTerminationParams(act domain.Action, machineID int64, reason string) (int64, []byte) {
	machineID, toolName := launchTerminationMachineTool(act, machineID)
	termParams := map[string]any{
		"mode":             "launch",
		"launch":           act.ID,
		"launch_action_id": act.ID,
		"machine_id":       machineID,
		"tool":             toolName,
		"reason":           strings.TrimSpace(reason),
		"without_session":  true,
	}
	addLaunchTerminationResultParams(termParams, act)
	paramsJSON, _ := json.Marshal(termParams)
	return machineID, paramsJSON
}

func launchTerminationMachineTool(act domain.Action, machineID int64) (int64, string) {
	if len(act.Parameters) == 0 {
		return machineID, ""
	}
	var pMap map[string]any
	if json.Unmarshal(act.Parameters, &pMap) != nil {
		return machineID, ""
	}
	if machineID <= 0 {
		if rawMID, ok := pMap["machine_id"]; ok {
			if f, ok := rawMID.(float64); ok {
				machineID = int64(f)
			}
		}
	}
	toolName := ""
	if rawTool, ok := pMap["tool"].(string); ok {
		toolName = strings.TrimSpace(rawTool)
	}
	return machineID, toolName
}

func addLaunchTerminationResultParams(termParams map[string]any, act domain.Action) {
	if len(act.Result) == 0 {
		return
	}
	var resMap map[string]any
	if json.Unmarshal(act.Result, &resMap) != nil {
		return
	}
	if job, _ := resMap["job"].(string); strings.TrimSpace(job) != "" {
		termParams["job"] = strings.TrimSpace(job)
	}
	if sk, _ := resMap["session_key"].(string); strings.TrimSpace(sk) != "" {
		termParams["session_key"] = strings.TrimSpace(sk)
	}
}

func (s *OrchestrationService) queueLaunchTerminationAction(ctx context.Context, actor domain.Actor, act domain.Action, paramsJSON []byte, now time.Time) (domain.Action, error) {
	var reqAgentID, reqSessionID *int64
	if actor.AgentID > 0 {
		aid := actor.AgentID
		reqAgentID = &aid
	}
	if actor.SessionID > 0 {
		sid := actor.SessionID
		reqSessionID = &sid
	}
	handle := actor.Handle()
	if handle == "" {
		handle = "operator"
	}
	var created domain.Action
	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		c, txErr := s.createLaunchTerminationActionInTx(txCtx, actor, act, paramsJSON, now, reqAgentID, reqSessionID, handle)
		created = c
		return txErr
	})
	if err != nil {
		return domain.Action{}, err
	}
	return created, nil
}

func (s *OrchestrationService) createLaunchTerminationActionInTx(txCtx context.Context, actor domain.Actor, act domain.Action, paramsJSON []byte, now time.Time, reqAgentID, reqSessionID *int64, handle string) (domain.Action, error) {
	parentID := act.ID
	return s.repo.CreateAction(txCtx, domain.Action{
		Type:                 domain.ActionTypeSessionTerminate,
		TargetInstallationID: act.TargetInstallationID,
		TargetToolAccountID:  act.TargetToolAccountID,
		RequesterKind:        requesterKindOf(actor),
		RequesterAgentID:     reqAgentID,
		RequesterSessionID:   reqSessionID,
		RequesterHandle:      handle,
		OriginThreadID:       act.OriginThreadID,
		ParentActionID:       &parentID,
		Depth:                act.Depth + 1,
		State:                domain.ActionStateRequested,
		Parameters:           paramsJSON,
		RequestedAt:          now,
	})
}

// resolveActiveLineageTarget resolves an already-ended session spawned by a
// launch action to the active successor currently holding its handoff lineage.
func (s *OrchestrationService) resolveActiveLineageTarget(ctx context.Context, originSID int64) int64 {
	if s.sessions == nil || originSID <= 0 {
		return originSID
	}
	sess, err := s.sessions.GetSessionByID(ctx, originSID)
	if err != nil || sess.EndedAt == nil {
		return originSID
	}
	lineage, err := s.repo.GetSessionLineage(ctx, originSID)
	if err != nil || len(lineage) == 0 {
		return originSID
	}
	members := make([]domain.SessionLineageMember, 0, len(lineage))
	for _, id := range lineage {
		if id <= 0 {
			continue
		}
		if id == originSID {
			members = append(members, domain.SessionLineageMember{ID: id, EndedAt: sess.EndedAt})
			continue
		}
		mSess, mErr := s.sessions.GetSessionByID(ctx, id)
		if mErr != nil {
			continue
		}
		members = append(members, domain.SessionLineageMember{ID: mSess.ID, EndedAt: mSess.EndedAt})
	}
	if activeID, found := domain.ResolveActiveLineageSession(originSID, members); found {
		return activeID
	}
	return originSID
}

// SetSessionEffort dispatches an effort action to the session's connector. The
// session keeps its effort until the connector confirms the change
// (ReportActionResult).
func (s *OrchestrationService) SetSessionEffort(ctx context.Context, actor domain.Actor, sessionID int64, reasoning string) (domain.Action, error) {
	if !actor.IsAuthenticated() || actor.Kind == domain.ActorGateway {
		return domain.Action{}, domain.Forbidden(
			apiv3.CodeAccessDenied,
			"Authentication is required to change session effort.",
			"Authenticate as the owning session or operator.",
		)
	}
	if actor.Kind == domain.ActorSession && actor.SessionID != sessionID {
		return domain.Action{}, domain.Forbidden(
			apiv3.CodeForeignSession,
			"A session may only change its own reasoning effort.",
			"Target your own session identifier.",
		)
	}
	level := strings.TrimSpace(reasoning)
	if level == "" || len(level) > 40 {
		return domain.Action{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Reasoning level must be between 1 and 40 characters.",
			"Provide a valid reasoning level (e.g., low, medium, high, xhigh).",
			apiv3.FieldProblem{Name: "reasoning", Problem: "must be between 1 and 40 characters"},
		)
	}

	sess, err := s.sessions.GetSessionByID(ctx, sessionID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.Action{}, domain.NotFound(
				apiv3.CodeUnknownSession,
				fmt.Sprintf("Session %d was not found.", sessionID),
				"Verify the session identifier.",
			)
		}
		return domain.Action{}, err
	}
	if !actor.CanAdmin() && sess.OwnerUserID != actor.UserID {
		return domain.Action{}, domain.Forbidden(
			apiv3.CodeForeignSession,
			"Session belongs to another owner.",
			"Target a session within your own workspace.",
		)
	}
	if ref := domain.CheckSessionScope(actor, sess.MachineID); ref != nil {
		return domain.Action{}, ref
	}
	if sess.EndedAt != nil {
		return domain.Action{}, domain.Conflict(
			apiv3.CodeSessionEnded,
			fmt.Sprintf("Session %d has already ended.", sessionID),
			"Ended sessions cannot change reasoning effort.",
		)
	}

	now := s.clock.Now().UTC()
	paramsJSON, _ := json.Marshal(map[string]any{
		"machine_id":  sess.MachineID,
		"session_id":  sess.ID,
		"tool":        inferSessionTool(sess.Adapter, sess.AgentType),
		"session_key": sess.SessionKey,
		"reasoning":   level,
	})
	var reqAgentID, reqSessionID *int64
	if actor.AgentID > 0 {
		aid := actor.AgentID
		reqAgentID = &aid
	}
	if actor.SessionID > 0 {
		sid := actor.SessionID
		reqSessionID = &sid
	}
	handle := actor.Handle()
	if handle == "" {
		handle = sess.Handle()
	}

	var created domain.Action
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		sid := sess.ID
		var txErr error
		created, txErr = s.repo.CreateAction(txCtx, domain.Action{
			Type:               domain.ActionTypeSessionEffortSet,
			TargetSessionID:    &sid,
			RequesterKind:      requesterKindOf(actor),
			RequesterAgentID:   reqAgentID,
			RequesterSessionID: reqSessionID,
			RequesterHandle:    handle,
			Depth:              1,
			State:              domain.ActionStateRequested,
			Parameters:         paramsJSON,
			RequestedAt:        now,
		})
		return txErr
	})
	if err != nil {
		return domain.Action{}, err
	}
	s.publishMachineWake(ctx, sess.MachineID, "action.requested", map[string]any{
		"action_id":  created.ID,
		"type":       created.Type,
		"session_id": sess.ID,
		"reasoning":  level,
	})
	return created, nil
}

// parsePositiveInt64Value converts a JSON-decoded numeric value to a positive int64.
func parsePositiveInt64Value(raw any) int64 {
	switch v := raw.(type) {
	case float64:
		if v > 0 && v == float64(int64(v)) {
			return int64(v)
		}
	case int64:
		if v > 0 {
			return v
		}
	case int:
		if v > 0 {
			return int64(v)
		}
	case json.Number:
		if n, err := v.Int64(); err == nil && n > 0 {
			return n
		}
	}
	return 0
}

// applyDeliverySecret replaces the masked thread text of a secret message with
// the decrypted, instruction-prefixed text for the recipient session. When the
// clear text no longer exists, the thread text says so.
func (s *OrchestrationService) applyDeliverySecret(it *domain.DeliveryItem) {
	sec := it.Secret
	it.Secret = nil
	if sec == nil {
		return
	}
	if !sec.HasPlaintext {
		it.Content += domain.SecretErasedSuffix
		return
	}
	if s.secretKeys == nil {
		return
	}
	plain, err := domain.OpenSecret(*s.secretKeys, secretAAD(it.ThreadID), sec.Envelope)
	if err != nil {
		return
	}
	human := it.AuthorName
	if human == "" {
		human = it.AuthorHandle
	}
	it.Content = domain.SecretDeliveredBody(human, sec.Note, string(plain))
}

func permissionNotFound(requestID string) error {
	return domain.NotFound(
		apiv3.CodeNotFound,
		fmt.Sprintf("Permission request %q was not found.", requestID),
		"Verify the permission request identifier.",
	)
}
