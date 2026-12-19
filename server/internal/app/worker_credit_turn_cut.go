package app

// A session whose turn a usage limit cut (#1058): the persistent fact is the kind
// of its failed turn, kept on the session by the failure report. The relay moves it
// to the next subscription at once, or waits for a limit the tool says will lift
// within minutes and wakes it then — once. Rules live in domain/turn_cut.go.

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"odea/server/internal/domain"
	"odea/server/internal/ports"
	"odea/shared/apiv3"
)

// creditLineThreads are the threads a line about a blocked session goes to: the one
// where it works first, then the launch origin to inform whoever launched it.
// A wake-up only goes to the first, the only one where the session takes part.
func creditLineThreads(sess ports.WorkerCreditSession) []int64 {
	var out []int64
	if len(sess.WorkThreadIDs) > 0 {
		out = append(out, sess.WorkThreadIDs[0])
	}
	if o := sess.LaunchOriginThreadID; o != nil && *o > 0 && (len(out) == 0 || out[0] != *o) {
		out = append(out, *o)
	}
	return out
}

// creditAlertHeldThreads are the threads a pause alert goes to: the ones where a
// message is held and, when nothing is held (a suspension reaches sessions with
// nothing waiting), the ones of creditLineThreads.
func creditAlertHeldThreads(c creditBlockedSession, inputs *creditFailoverInputs) []int64 {
	if held := inputs.heldMessages[c.sess.SessionID].ThreadIDs; len(held) > 0 {
		return held
	}
	return creditLineThreads(c.sess)
}

// lineageTried lists the accounts the session's lineage left in the last day: no
// target for it. ok is false when they cannot be read — the session is then left
// for the next tick rather than risk going back.
func (s *WorkerService) lineageTried(ctx context.Context, sess ports.WorkerCreditSession, now time.Time) ([]domain.TriedAttempt, bool) {
	if !sess.CreditSwitchedLineage {
		return nil, true
	}
	left, err := s.repo.ListLineageLeftAccounts(ctx, sess.SessionID, now.Add(-domain.LineageLeftWindow))
	if err != nil {
		s.logger.Warn("credit failover: lineage accounts unreadable, the session is not switched",
			slog.Int64("session_id", sess.SessionID), slog.String("error", err.Error()))
		return nil, false
	}
	return domain.LeftAccountsTried(left, now), true
}

// applyTurnCut decides what happens to a session whose turn a limit cut. It reports
// whether it handled the session (waiting, held, woken); false means "move it", and
// the normal switch follows.
func (s *WorkerService) applyTurnCut(ctx context.Context, c creditBlockedSession, inputs *creditFailoverInputs, now time.Time) (bool, int, []pendingThreadEvent) {
	scopes := domain.ScopesForModel(c.tool, c.sess.Model, c.provider)
	windows := inputs.quotasByProv[c.provider]
	limitOn := domain.CreditExhausted(windows, scopes, now) != nil
	action, at := domain.DecideTurnCut(c.sess.TurnWaitUntil, limitOn, domain.TurnCutResetsAt(windows, scopes, now), now)
	label := fmt.Sprintf("%s@%s#%s", c.sess.AgentName, c.sess.MachineName, c.sess.Code)
	cutKey := c.sess.TurnCutAt.UTC().Format(time.RFC3339Nano)
	switch action {
	case domain.TurnCutHold:
		return true, 0, nil
	case domain.TurnCutWait:
		if err := s.repo.SetSessionTurnWait(ctx, c.sess.SessionID, at); err != nil {
			s.logger.Warn("credit failover: wait not recorded", slog.Int64("session_id", c.sess.SessionID), slog.String("error", err.Error()))
			return true, 0, nil
		}
		content := fmt.Sprintf("Usage limit reached for %s (%s): waiting until %s, then it resumes.", label, c.provider, at.UTC().Format("15:04 UTC"))
		return true, 1, s.postTurnCutLines(ctx, c, "turn_cut_wait", cutKey, content, creditLineThreads(c.sess), "message.created", now)
	case domain.TurnCutResume:
		threads := creditLineThreads(c.sess)
		if len(threads) == 0 || len(c.sess.WorkThreadIDs) == 0 {
			// Nowhere to reach it: the cut ends, the session stays as it is.
			_ = s.repo.ClearSessionTurnCut(ctx, c.sess.SessionID)
			return true, 0, nil
		}
		content := fmt.Sprintf("The usage limit of %s (%s) is lifted: resume the work your last turn left unfinished.", label, c.provider)
		events := s.postTurnCutLines(ctx, c, "turn_cut_resume", cutKey, content, c.sess.WorkThreadIDs[:1], "wake", now)
		if len(events) > 0 {
			if err := s.repo.ClearSessionTurnCut(ctx, c.sess.SessionID); err != nil {
				s.logger.Warn("credit failover: cut not cleared", slog.Int64("session_id", c.sess.SessionID), slog.String("error", err.Error()))
			}
		}
		return true, len(events), events
	}
	return false, 0, nil
}

// postTurnCutLines posts one system line per thread, once per cut and thread. The
// event "wake" is delivered to the session like a wake-up; any other is information.
func (s *WorkerService) postTurnCutLines(ctx context.Context, c creditBlockedSession, by, cutKey, content string, threads []int64, event string, now time.Time) []pendingThreadEvent {
	evData, _ := json.Marshal(map[string]any{"by": by, "session": fmt.Sprintf("%s@%s#%s", c.sess.AgentName, c.sess.MachineName, c.sess.Code), "provider": c.provider})
	msgEvent := event
	if event != "wake" {
		msgEvent = "invited"
	}
	var events []pendingThreadEvent
	for _, tid := range threads {
		if !s.claimCreditAlertSlot(ctx, c.sess.SessionID, tid, c.provider, by+":"+cutKey, now) {
			continue
		}
		var (
			msgID    int64
			inserted bool
		)
		err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
			var txErr error
			msgID, inserted, txErr = s.repo.InsertSystemMessage(txCtx, tid, content, msgEvent, evData, nil, nil, now)
			return txErr
		})
		if err != nil || !inserted {
			continue
		}
		payload := map[string]any{"thread_id": tid, "message_id": msgID, "session_id": c.sess.SessionID, "provider": c.provider}
		evType := "credit.exhausted"
		if event == "wake" {
			evType = "message.created"
			payload["event"] = "wake"
		}
		events = append(events, pendingThreadEvent{ThreadID: tid, EventType: evType, Payload: payload})
	}
	return events
}

// postMovedLinesTx says, in the threads of a session moved by the relay, where it
// went. It runs in the switch's transaction. Only a turn cut or a suspension is
// said: the other causes already have their alert.
func (s *WorkerService) postMovedLinesTx(txCtx context.Context, c creditBlockedSession, targetTool, targetModel string, now time.Time) error {
	if c.cause != domain.UnavailableCauseTurnCut && c.cause != domain.UnavailableCauseSuspended {
		return nil
	}
	label := fmt.Sprintf("%s@%s#%s", c.sess.AgentName, c.sess.MachineName, c.sess.Code)
	content := fmt.Sprintf("Moved %s from %s to %s/%s (%s).", label, c.provider, targetTool, targetModel, c.cause.Label())
	evData, _ := json.Marshal(map[string]any{"by": "credit_moved", "session": label, "provider": c.provider, "tool": targetTool, "model": targetModel})
	for _, tid := range creditLineThreads(c.sess) {
		if _, _, err := s.repo.InsertSystemMessage(txCtx, tid, strings.TrimSpace(content), "invited", evData, nil, nil, now); err != nil {
			return err
		}
	}
	return nil
}

// endDuplicateRelaunchSession ends a failed session whose work was launched again in
// the same thread (#1007): a terminate action on its machine, and a line in the
// origin thread saying why.
func (s *WorkerService) endDuplicateRelaunchSession(ctx context.Context, c creditBlockedSession, now time.Time) (*pendingMachineEvent, error) {
	sess := c.sess
	var parentActionID *int64
	var spawnActPtr *domain.Action
	if spawnAct, err := s.repo.FindSpawnActionForSession(ctx, sess.SessionID, sess.MachineID, sess.SessionKey); err == nil {
		id := spawnAct.ID
		parentActionID = &id
		cp := spawnAct
		spawnActPtr = &cp
	}
	label := fmt.Sprintf("%s@%s#%s", sess.AgentName, sess.MachineName, sess.Code)
	params, err := marshalTerminateActionParams(terminatePayloadInput{
		MachineID:  sess.MachineID,
		SessionID:  sess.SessionID,
		Tool:       c.tool,
		SessionKey: sess.SessionKey,
		Code:       sess.Code,
		CWD:        sess.CWD,
		Reason:     "the same work was launched again in the same thread",
		EndReason:  apiv3.SessionEndFailed,
		SpawnAct:   spawnActPtr,
	})
	if err != nil {
		return nil, err
	}
	var act domain.Action
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		var txErr error
		act, txErr = s.repo.CreateWorkerAction(txCtx, domain.Action{
			Type:            domain.ActionTypeSessionTerminate,
			TargetSessionID: &sess.SessionID,
			RequesterKind:   "operator",
			RequesterHandle: "Odea",
			OriginThreadID:  sess.LaunchOriginThreadID,
			ParentActionID:  parentActionID,
			Depth:           1,
			State:           domain.ActionStateRequested,
			Parameters:      params,
			RequestedAt:     now,
		})
		if txErr != nil {
			return txErr
		}
		if sess.LaunchOriginThreadID != nil {
			evData, _ := json.Marshal(map[string]any{
				"session": label,
				"action":  act.ID,
				"reason":  "relaunched_in_thread",
			})
			content := fmt.Sprintf("End requested for %s: the same work was launched again in thread #%d (action #%d).",
				label, *sess.LaunchOriginThreadID, act.ID)
			if _, _, txErr = s.repo.InsertSystemMessage(txCtx, *sess.LaunchOriginThreadID, content, "end_requested", evData, nil, nil, now); txErr != nil {
				return txErr
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &pendingMachineEvent{
		MachineID: sess.MachineID,
		EventType: "action.created",
		Payload: map[string]any{
			"action_id":  act.ID,
			"machine_id": sess.MachineID,
			"type":       act.Type,
		},
	}, nil
}
