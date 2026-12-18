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

// TurnFailureInput is a connector's report of a turn it could not run for one
// of its sessions.
type TurnFailureInput struct {
	SessionKey string
	Cause      string
	Kind       string // apiv3.TurnFailureKind; "" from an older connector means "other"
	SignIn     bool   // the tool must be signed in again
	FirstTurn  bool   // the first turn of a spawn
	GaveUp     bool   // the connector will not try again
}

// TurnFailureResult says what Odea did with the report.
type TurnFailureResult struct {
	Said bool // a line was written in a thread
	Wait bool // the session had worked: report again if its wake-ups fail too
}

// ReportTurnFailure says why a session does not answer. A failed first turn
// fails the spawn, unless its session has already written in Odea: its threads
// get the same line as a spawn that never started. A session that can no longer be woken is said once, in the open thread where
// it was last needed, until it writes again.
func (s *OrchestrationService) ReportTurnFailure(ctx context.Context, actor domain.Actor, in TurnFailureInput) (TurnFailureResult, error) {
	if actor.Kind != domain.ActorMachine || actor.MachineID <= 0 {
		return TurnFailureResult{}, domain.Forbidden(
			apiv3.CodeConnectorOnly,
			"Only enrolled machine connectors may report failed turns.",
			"Authenticate with a machine X-Agora-Token.",
		)
	}
	key := strings.TrimSpace(in.SessionKey)
	if key == "" {
		return TurnFailureResult{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"A session key is required to report a failed turn.",
			"Provide 'session_key' in the request body.",
			apiv3.FieldProblem{Name: "session_key", Problem: "required"},
		)
	}
	cause := domain.TurnFailureCause(in.Cause)
	kind, err := apiv3.ParseTurnFailureKind(in.Kind)
	if err != nil {
		return TurnFailureResult{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Unknown turn failure kind.",
			"Send one of: other, model_gone, sign_in, quota, network.",
			apiv3.FieldProblem{Name: "kind", Problem: "unknown"},
		)
	}

	sess, err := s.sessions.FindActiveSessionByKey(ctx, actor.MachineID, key)
	known := err == nil
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return TurnFailureResult{}, err
	}

	firstTurn := in.FirstTurn
	if firstTurn && known {
		written, err := s.repo.SessionHasWritten(ctx, sess.ID)
		if err != nil {
			return TurnFailureResult{}, err
		}
		// A turn a usage limit cut is never waited on: the session has unfinished
		// work and the failure is its persistent state (below).
		if written && !in.SignIn && !in.GaveUp && kind != apiv3.TurnFailureQuota {
			return TurnFailureResult{Wait: true}, nil
		}
		firstTurn = !written
	}

	var act domain.Action
	spawned := false
	if firstTurn {
		if known {
			act, err = s.repo.FindSpawnActionForSession(ctx, sess.ID, actor.MachineID, key)
		} else {
			// The tool died before it declared its session.
			act, err = s.repo.FindUnattachedSpawnActionBySessionKey(ctx, actor.MachineID, key)
		}
		if err != nil && !errors.Is(err, domain.ErrNotFound) {
			return TurnFailureResult{}, err
		}
		spawned = err == nil
	}
	if !known && !spawned {
		return TurnFailureResult{}, domain.NotFound(
			apiv3.CodeUnknownSession,
			"No active session of this machine has this key.",
			"Nothing to do: the session has ended.",
		)
	}

	now := s.clock.Now().UTC()
	var (
		content, event string
		evData         []byte
		posted         = map[int64]int64{}
		retryAct       *domain.Action
		retryTermAct   *domain.Action
	)
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		clear(posted)
		// One fact, one place, set first: the failure is on the session
		// (author 'turn'), whatever else happens — even with no thread to
		// write in, even if the spawn action was already failed. Only a
		// report that carries a kind sets it: an older connector sends
		// none and keeps today's behaviour (never a success to clear it).
		if known && in.Kind != "" {
			stateCause := cause
			if kind == apiv3.TurnFailureModelGone {
				// the state carries what to do, before the cause
				stateCause = strings.TrimSpace(domain.ModelGoneHint) + " " + cause
			}
			if txErr := s.repo.SetTurnFailureBlockage(txCtx, sess.ID, stateCause, string(kind), now); txErr != nil {
				return txErr
			}
			// A session that worked and was cut by a limit is said by the relay,
			// which moves it or waits for it: no "can no longer be woken" here.
			if !firstTurn && kind == apiv3.TurnFailureQuota {
				return nil
			}
		}
		var threadIDs []int64
		if spawned {
			result, _ := json.Marshal(map[string]any{"detail": cause, "first_turn_failed": true})
			failed, txErr := s.repo.FailSpawnAction(txCtx, act.ID, result, now)
			if txErr != nil || !failed {
				return txErr
			}
			act.State = domain.ActionStateFailed
			event = "launch_failed"
			content, evData = formatSpawnFailureMessage(act, cause, "")
			var ev map[string]any
			_ = json.Unmarshal(evData, &ev)
			ev["sign_in"] = in.SignIn
			evData, _ = json.Marshal(ev)
			tool, _ := ev["tool"].(string)
			machine, _ := ev["machine"].(string)
			content, _ = formatSpawnFailureMessage(act, failureLine(cause, tool, machine, in.SignIn, kind), "")
			target, origin := extractSpawnActionThreads(act)
			threadIDs = uniquePositiveThreadIDs(target, origin)
			// #1007 chain: an Odea-chosen launch whose first turn failed with a
			// retryable kind is launched again on the next subscription, in this
			// same transaction, and the failed session ends with it.
			if domain.RetryableFirstTurnFailure(kind, domain.ChoiceOfParams(act.Parameters)) {
				retry, txErr := s.spawnChainRetry(txCtx, actor, act, kind, cause, now)
				if txErr != nil {
					return txErr
				}
				if retry != nil && known {
					// The connector is told to end the failed session (it would
					// otherwise keep a conversation that can wake up); the
					// server-side close takes the only reason CloseSession knows,
					// the real one is in the terminate action.
					termParams, _ := json.Marshal(buildTerminateActionParams(terminatePayloadInput{
						MachineID:  sess.MachineID,
						SessionID:  sess.ID,
						Tool:       sess.Adapter,
						SessionKey: sess.SessionKey,
						Code:       sess.Code,
						PID:        sess.PID,
						CWD:        sess.CWD,
						Reason:     "retried on another subscription (launch chain)",
						SpawnAct:   &act,
					}))
					termAct, txErr := s.repo.CreateAction(txCtx, domain.Action{
						Type:            domain.ActionTypeSessionTerminate,
						TargetSessionID: &sess.ID,
						RequesterKind:   "operator",
						RequesterHandle: "Odea",
						OriginThreadID:  act.OriginThreadID,
						ParentActionID:  &act.ID,
						Depth:           act.Depth + 1,
						State:           domain.ActionStateRequested,
						Parameters:      termParams,
						RequestedAt:     now,
					})
					if txErr != nil {
						return txErr
					}
					retryTermAct = &termAct
					if _, txErr = s.sessions.CloseSession(txCtx, sess.ID, "detached", now); txErr != nil {
						return txErr
					}
					if txErr = s.repo.RemoveSessionFromOpenThreads(txCtx, sess.ID); txErr != nil {
						return txErr
					}
				}
				retryAct = retry
			}
		} else {
			threadID, txErr := s.repo.ThreadForWakeFailure(txCtx, sess.ID)
			if txErr != nil {
				return txErr
			}
			label := sess.Handle() + "#" + sess.Code
			if role := strings.TrimSpace(sess.Role); role != "" {
				label = sess.Handle() + "#" + role
			}
			// An alert about a participant, like the one on exhausted credit.
			event = "invited"
			content = fmt.Sprintf("%s can no longer be woken, its messages wait: %s", label,
				failureLine(cause, sess.Adapter, sess.MachineName, in.SignIn, kind))
			evData, _ = json.Marshal(map[string]any{
				"by": "wake_failed", "par": "wake_failed", "session": label, "session_id": sess.ID, "tool": sess.Adapter, "machine": sess.MachineName,
				"reason": cause, "sign_in": in.SignIn,
			})
			threadIDs = uniquePositiveThreadIDs(threadID)
			if in.GaveUp {
				// The connector gave up: whoever launched the session is
				// told in the launch's origin thread too (once, and not twice
				// if it is the same thread).
				if sact, txErr := s.repo.FindSpawnActionForSession(txCtx, sess.ID, actor.MachineID, key); txErr == nil {
					_, origin := extractSpawnActionThreads(sact)
					threadIDs = uniquePositiveThreadIDs(append(threadIDs, origin)...)
				}
			}
		}
		// #1007 B: no launch_failed line while the chain goes on — the attempts
		// stay readable in the history, and the one failure line at the end
		// lists them with their causes.
		if spawned && retryAct != nil {
			threadIDs = nil
		} else if spawned && act.ParentActionID != nil {
			refusals := domain.AppendRefusal(domain.RefusalsOfParams(act.Parameters), providerOfAction(act), "", cause)
			if formatted := domain.FormatRefusalList(refusals); formatted != "" {
				content += "; " + formatted
				var ev map[string]any
				_ = json.Unmarshal(evData, &ev)
				// The sentence already gives this attempt's cause: the event's
				// refusals list only the attempts before it, so the interface
				// does not say the last one twice (#1007 B).
				ev["refusals"] = domain.RefusalsOfParams(act.Parameters)
				evData, _ = json.Marshal(ev)
			}
		}
		for _, tid := range threadIDs {
			mid, txErr := s.repo.PostThreadSystemMessage(txCtx, tid, content, event, evData, now)
			if txErr != nil {
				return txErr
			}
			if mid > 0 {
				posted[tid] = mid
			}
		}
		return nil
	})
	if err != nil {
		return TurnFailureResult{}, err
	}
	for tid, mid := range posted {
		s.messaging.PublishThreadWakeup(ctx, tid, "message_created", map[string]any{
			"thread_id": tid, "message_id": mid, "event": event,
		}, now)
	}
	if retryAct != nil {
		s.publishMachineWake(ctx, actor.MachineID, "action.requested", map[string]any{
			"action_id": retryAct.ID,
			"type":      retryAct.Type,
		})
	}
	if retryTermAct != nil {
		s.publishMachineWake(ctx, actor.MachineID, "action.requested", map[string]any{
			"action_id": retryTermAct.ID,
			"type":      retryTermAct.Type,
		})
	}
	// A failed turn sets the free account aside as a failed launch does: the
	// account is the one the session was spawned on.
	if !spawned && known {
		act, err = s.repo.FindSpawnActionForSession(ctx, sess.ID, actor.MachineID, key)
		if err != nil && !errors.Is(err, domain.ErrNotFound) {
			return TurnFailureResult{}, err
		}
		spawned = err == nil
	}
	if spawned && kind != apiv3.TurnFailureModelGone {
		// A withdrawn model is not a credit event: never "credit paused" for it.
		s.recordFreeAccountFailureBackoff(ctx, actor.UserID, actor.MachineID, act, cause, nil, now)
	}
	return TurnFailureResult{Said: len(posted) > 0}, nil
}

// failureLine: the cause line plus, for a withdrawn model, what to do.
func failureLine(cause, tool, machine string, signIn bool, kind apiv3.TurnFailureKind) string {
	line := domain.TurnFailureLine(cause, tool, machine, signIn)
	if kind == apiv3.TurnFailureModelGone {
		line += domain.ModelGoneHint
	}
	return line
}

// ReportTurnSuccess: a connector reports a turn that really succeeded. Only
// this clears a 'turn' failure state on the session; clearing nothing (unknown
// or ended session, no state, a 'delivery' state) is a no-op.
func (s *OrchestrationService) ReportTurnSuccess(ctx context.Context, actor domain.Actor, sessionKey string) error {
	if actor.Kind != domain.ActorMachine || actor.MachineID <= 0 {
		return domain.Forbidden(
			apiv3.CodeConnectorOnly,
			"Only enrolled machine connectors may report successful turns.",
			"Authenticate with a machine X-Agora-Token.",
		)
	}
	key := strings.TrimSpace(sessionKey)
	if key == "" {
		return domain.InvalidInput(
			apiv3.CodeInvalidField,
			"A session key is required to report a successful turn.",
			"Provide 'session_key' in the request body.",
			apiv3.FieldProblem{Name: "session_key", Problem: "required"},
		)
	}
	sess, err := s.sessions.FindActiveSessionByKey(ctx, actor.MachineID, key)
	if errors.Is(err, domain.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := s.repo.ClearTurnBlockage(ctx, sess.ID); err != nil {
		return err
	}
	// The first successful turn of a session on a free account ends its pause (and
	// the single trial it may hold).
	s.clearFreeAccountBackoffAfterTurn(ctx, sess)
	return nil
}
