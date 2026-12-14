package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

// handoffEventData gathers what a handoff system line in a thread says: who
// asked, and what the successor runs on compared with the predecessor.
func (s *OrchestrationService) handoffEventData(ctx context.Context, h domain.Handoff, old domain.SessionDetail) map[string]any {
	requester := h.RequesterHandle
	if h.RequesterSessionID != nil && *h.RequesterSessionID != h.SessionID && s.sessions != nil {
		if rs, err := s.sessions.GetSessionByID(ctx, *h.RequesterSessionID); err == nil {
			requester = fmt.Sprintf("%s#%s", rs.Handle(), rs.Code)
		}
	}
	var before domain.HandoffSetup
	if old.ID > 0 {
		before.Tool = inferSessionTool(old.Adapter, old.AgentType)
	}
	if m, r, _, err := s.repo.GetSessionHandoffMetadata(ctx, h.SessionID); err == nil {
		before.Model, before.Effort = m, r
	}
	var params map[string]any
	_ = json.Unmarshal(h.Parameters, &params)
	text := func(key string) string { v, _ := params[key].(string); return strings.TrimSpace(v) }
	after := domain.HandoffSetup{Tool: text("tool"), Model: text("model"), Effort: text("reasoning")}
	creditSwitch, _ := params[domain.HandoffParamCreditSwitch].(bool)
	return domain.HandoffEventData(h, requester, before, after, creditSwitch)
}

func handoffPredecessorLabel(sess domain.SessionDetail) string {
	if role := strings.TrimSpace(sess.Role); role != "" {
		return fmt.Sprintf("%s#%s", sess.Handle(), role)
	}
	return fmt.Sprintf("%s#%s", sess.Handle(), sess.Code)
}

func (s *OrchestrationService) postHandoffNoteDepositedLinesTx(
	txCtx context.Context,
	h domain.Handoff,
	sess domain.SessionDetail,
	hibernated bool,
	now time.Time,
) ([]domain.HandoffTransferredThread, error) {
	predLabel := handoffPredecessorLabel(sess)
	evData := s.handoffEventData(txCtx, h, sess)
	evData["stage"] = domain.HandoffLineStageNoteDeposited
	evData["predecessor"] = predLabel
	if hibernated {
		evData["hibernated"] = true
	}
	raw, _ := json.Marshal(evData)
	content := domain.HandoffNoteDepositedContent(predLabel, hibernated)
	return s.repo.PostHandoffStageLines(txCtx, sess.ID, content, raw, now)
}

func (s *OrchestrationService) postHandoffLaunchRequestedLinesTx(
	txCtx context.Context,
	h domain.Handoff,
	sess domain.SessionDetail,
	launchActionID int64,
	now time.Time,
) ([]domain.HandoffTransferredThread, error) {
	predLabel := handoffPredecessorLabel(sess)
	evData := s.handoffEventData(txCtx, h, sess)
	evData["stage"] = domain.HandoffLineStageLaunchRequested
	evData["predecessor"] = predLabel
	if launchActionID > 0 {
		evData["action_id"] = launchActionID
	}
	raw, _ := json.Marshal(evData)
	content := domain.HandoffLaunchRequestedContent(predLabel)
	return s.repo.PostHandoffStageLines(txCtx, sess.ID, content, raw, now)
}

func (s *OrchestrationService) postHandoffDepositAndLaunchLinesTx(
	txCtx context.Context,
	h domain.Handoff,
	sess domain.SessionDetail,
	launchActionID int64,
	now time.Time,
) ([]domain.HandoffTransferredThread, error) {
	depLines, err := s.postHandoffNoteDepositedLinesTx(txCtx, h, sess, false, now)
	if err != nil {
		return nil, err
	}
	launchLines, err := s.postHandoffLaunchRequestedLinesTx(txCtx, h, sess, launchActionID, now)
	if err != nil {
		return nil, err
	}
	return append(depLines, launchLines...), nil
}

func (s *OrchestrationService) publishHandoffStageLines(
	ctx context.Context,
	handoffID int64,
	lines []domain.HandoffTransferredThread,
	now time.Time,
) {
	if s.bus == nil || len(lines) == 0 {
		return
	}
	for _, tr := range lines {
		if tr.ThreadID <= 0 || tr.MessageID <= 0 {
			continue
		}
		payload := map[string]any{
			"thread_id":  tr.ThreadID,
			"message_id": tr.MessageID,
			"handoff_id": handoffID,
			"event":      "invited",
		}
		if raw, err := json.Marshal(payload); err == nil {
			thCh := fmt.Sprintf("thread_%d", tr.ThreadID)
			_ = s.bus.Publish(ctx, thCh, ports.Event{
				Channel:    thCh,
				Type:       "message_created",
				Payload:    raw,
				OccurredAt: now,
			})
		}
	}
}

func (s *OrchestrationService) isSessionInTurn(ctx context.Context, sessionID int64) bool {
	pm := s.GetSessionPresences(ctx, []int64{sessionID})
	if p, ok := pm[sessionID]; ok && p.InTurn != nil {
		return *p.InTurn
	}
	return false
}
