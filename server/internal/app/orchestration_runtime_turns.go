package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/shared/apiv3"
)

// ConnectorAckInput represents one session cursor acknowledgement.
type ConnectorAckInput struct {
	SessionID int64
	UpTo      string
}

// ConnectorAckResult reports whether one cursor acknowledgement was accepted.
type ConnectorAckResult struct {
	SessionID int64
	Taken     bool
	Cursor    string
	Code      string
	Cause     string
}

// AckConnectorDelivery monotonically advances delivery cursors and thread receipts in PostgreSQL.
func (s *OrchestrationService) AckConnectorDelivery(
	ctx context.Context,
	actor domain.Actor,
	acks []ConnectorAckInput,
) ([]ConnectorAckResult, error) {
	if actor.Kind != domain.ActorMachine || actor.MachineID <= 0 {
		return nil, domain.Forbidden(
			apiv3.CodeConnectorOnly,
			"Only enrolled machine connectors may submit delivery acknowledgements.",
			"Authenticate with a machine X-Agora-Token.",
		)
	}
	now := s.clock.Now().UTC()
	results, parsed, sessionIDs := parseConnectorAcks(acks)
	if len(sessionIDs) > 0 {
		valid, err := s.validateParsedAcks(ctx, actor, parsed, sessionIDs, results)
		if err != nil {
			return nil, err
		}
		if len(valid) > 0 {
			if err := s.advanceValidAcksTx(ctx, valid, results, now); err != nil {
				return nil, err
			}
		}
	}
	s.publishReceiptUpdated(ctx, actor, results, now)
	return results, nil
}

type parsedConnectorAck struct {
	idx       int
	sessionID int64
	msgCur    int64
	bcCur     int64
	wakeMode  string
}

// parseConnectorAcks deduplicates valid acks by session_id (largest
// (msgCur, bcCur) wins), while still reporting malformed cursor entries individually.
func parseConnectorAcks(acks []ConnectorAckInput) ([]ConnectorAckResult, []parsedConnectorAck, []int64) {
	results := make([]ConnectorAckResult, 0, len(acks))
	parsed := make([]parsedConnectorAck, 0, len(acks))
	validIdxBySession := make(map[int64]int, len(acks))
	sessionIDs := make([]int64, 0, len(acks))
	for _, a := range acks {
		msgCur, bcCur, ok := ParseDeliveryCursor(a.UpTo)
		if !ok {
			results = append(results, ConnectorAckResult{
				SessionID: a.SessionID,
				Taken:     false,
				Code:      "invalid_cursor",
				Cause:     "Cursor must match '<message_id>.<breadcrumb_id>'.",
			})
			continue
		}
		if pIdx, exists := validIdxBySession[a.SessionID]; exists {
			prev := parsed[pIdx]
			if msgCur > prev.msgCur || (msgCur == prev.msgCur && bcCur > prev.bcCur) {
				parsed[pIdx].msgCur = msgCur
				parsed[pIdx].bcCur = bcCur
			}
			continue
		}
		resIdx := len(results)
		results = append(results, ConnectorAckResult{SessionID: a.SessionID})
		validIdxBySession[a.SessionID] = len(parsed)
		parsed = append(parsed, parsedConnectorAck{
			idx:       resIdx,
			sessionID: a.SessionID,
			msgCur:    msgCur,
			bcCur:     bcCur,
		})
		sessionIDs = append(sessionIDs, a.SessionID)
	}
	return results, parsed, sessionIDs
}

func (s *OrchestrationService) validateParsedAcks(ctx context.Context, actor domain.Actor, parsed []parsedConnectorAck, sessionIDs []int64, results []ConnectorAckResult) ([]parsedConnectorAck, error) {
	states, err := s.repo.GetDeliverySessionStates(ctx, sessionIDs)
	if err != nil {
		return nil, err
	}
	maxMsgID, maxBCID, bErr := s.repo.GetMaxDeliveryIDs(ctx)
	if bErr != nil {
		return nil, bErr
	}
	valid := make([]parsedConnectorAck, 0, len(parsed))
	for _, p := range parsed {
		st, ok := states[p.sessionID]
		if !ok {
			results[p.idx] = ConnectorAckResult{
				SessionID: p.sessionID,
				Taken:     false,
				Code:      "unknown",
				Cause:     "Session was not found.",
			}
			continue
		}
		if st.MachineID != actor.MachineID {
			results[p.idx] = ConnectorAckResult{
				SessionID: p.sessionID,
				Taken:     false,
				Code:      "unknown",
				Cause:     "Session belongs to another machine.",
			}
			continue
		}
		if st.EndedAt != nil {
			results[p.idx] = ConnectorAckResult{
				SessionID: p.sessionID,
				Taken:     false,
				Code:      "session_ended",
				Cause:     "Session has already ended.",
			}
			continue
		}
		if p.msgCur > maxMsgID || p.bcCur > maxBCID {
			results[p.idx] = ConnectorAckResult{
				SessionID: p.sessionID,
				Taken:     false,
				Code:      "future_cursor",
				Cause:     "Cursor exceeds existing message or breadcrumb IDs.",
			}
			continue
		}
		p.wakeMode = st.WakeMode
		valid = append(valid, p)
	}
	return valid, nil
}

func (s *OrchestrationService) advanceValidAcksTx(ctx context.Context, valid []parsedConnectorAck, results []ConnectorAckResult, now time.Time) error {
	// Acquire session row locks in deterministic ascending session_id
	// order within a single transaction to avoid deadlocks and cut
	// transaction overhead for batched acknowledgements.
	sort.SliceStable(valid, func(i, j int) bool {
		return valid[i].sessionID < valid[j].sessionID
	})
	return s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		for _, p := range valid {
			if err := s.advanceParsedAckInTx(txCtx, p, results, now); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *OrchestrationService) advanceParsedAckInTx(txCtx context.Context, p parsedConnectorAck, results []ConnectorAckResult, now time.Time) error {
	newMsg, newBC, txErr := s.repo.AdvanceDeliveryCursor(txCtx, p.sessionID, p.msgCur, p.bcCur, p.wakeMode, now)
	if txErr != nil {
		return txErr
	}
	if p.msgCur > 0 {
		if _, txErr := s.repo.MarkSecretsReceivedUpTo(txCtx, p.sessionID, p.msgCur, now); txErr != nil {
			return txErr
		}
	}
	results[p.idx] = ConnectorAckResult{
		SessionID: p.sessionID,
		Taken:     true,
		Cursor:    fmt.Sprintf("%d.%d", newMsg, newBC),
	}
	return nil
}

func (s *OrchestrationService) publishReceiptUpdated(ctx context.Context, actor domain.Actor, results []ConnectorAckResult, now time.Time) {
	if s.bus == nil {
		return
	}
	anyTaken := false
	for _, res := range results {
		if res.Taken {
			anyTaken = true
			break
		}
	}
	if !anyTaken {
		return
	}
	raw, _ := json.Marshal(map[string]any{
		"machine_id": actor.MachineID,
	})
	ev := ports.Event{
		Type:       "receipt.updated",
		Payload:    raw,
		OccurredAt: now,
	}
	if actor.UserID > 0 {
		ch := fmt.Sprintf("user_%d", actor.UserID)
		ev.Channel = ch
		_ = s.bus.Publish(ctx, ch, ev)
	}
}

// AnnounceTurnWait records held messages while a session is busy and posts a silent waiting_turn line.
func (s *OrchestrationService) AnnounceTurnWait(
	ctx context.Context,
	actor domain.Actor,
	sessionID int64,
	messageIDs []int64,
	since time.Time,
) (int64, error) {
	sess, err := s.loadAnnounceTurnSession(ctx, actor, sessionID, messageIDs)
	if err != nil {
		return 0, err
	}
	th, open, err := s.resolveAnnounceThread(ctx, sess, messageIDs)
	if err != nil {
		return 0, err
	}
	if !open {
		// Closed or archived thread: return 0 without writing a notice.
		return 0, nil
	}
	now := s.clock.Now().UTC()
	if since.IsZero() {
		since = now
	}
	return s.recordAnnounceTurnWait(ctx, sess, th, messageIDs, since, now)
}

func (s *OrchestrationService) loadAnnounceTurnSession(ctx context.Context, actor domain.Actor, sessionID int64, messageIDs []int64) (domain.SessionDetail, error) {
	if actor.Kind != domain.ActorMachine || actor.MachineID <= 0 {
		return domain.SessionDetail{}, domain.Forbidden(
			apiv3.CodeConnectorOnly,
			"Only enrolled machine connectors may announce pending turn waits.",
			"Authenticate with a machine X-Agora-Token.",
		)
	}
	if len(messageIDs) == 0 {
		return domain.SessionDetail{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"At least one message_id is required.",
			"Provide one or more message IDs.",
			apiv3.FieldProblem{Name: "message_ids", Problem: "must not be empty"},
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
	if sess.MachineID != actor.MachineID {
		return domain.SessionDetail{}, domain.Forbidden(
			apiv3.CodeForeignSession,
			"Session belongs to another machine.",
			"Use the token of the owning machine.",
		)
	}
	if sess.EndedAt != nil {
		return domain.SessionDetail{}, domain.Conflict(
			apiv3.CodeSessionEnded,
			fmt.Sprintf("Session %d has already ended.", sessionID),
			"Ended sessions cannot record turn waits.",
		)
	}
	if s.messaging == nil {
		return domain.SessionDetail{}, fmt.Errorf("messaging service not configured")
	}
	return sess, nil
}

func (s *OrchestrationService) resolveAnnounceThread(ctx context.Context, sess domain.SessionDetail, messageIDs []int64) (domain.Thread, bool, error) {
	var threadID int64
	for _, mid := range messageIDs {
		msg, err := s.messaging.repo.GetMessage(ctx, mid)
		if err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				return domain.Thread{}, false, domain.NotFound(
					apiv3.CodeNotFound,
					fmt.Sprintf("Message %d was not found.", mid),
					"Verify the message identifier.",
				)
			}
			return domain.Thread{}, false, err
		}
		if threadID == 0 {
			threadID = msg.ThreadID
		} else if msg.ThreadID != threadID {
			return domain.Thread{}, false, domain.InvalidInput(
				apiv3.CodeInvalidField,
				"All pending messages must belong to the same thread.",
				"Group message_ids by thread.",
				apiv3.FieldProblem{Name: "message_ids", Problem: "must belong to a single thread"},
			)
		}
	}
	th, err := s.messaging.repo.GetThread(ctx, threadID)
	if err != nil {
		return domain.Thread{}, false, err
	}
	if err := s.announceSessionParticipates(ctx, sess, threadID); err != nil {
		return domain.Thread{}, false, err
	}
	return th, th.State == domain.ThreadStateOpen, nil
}

func (s *OrchestrationService) announceSessionParticipates(ctx context.Context, sess domain.SessionDetail, threadID int64) error {
	// Verify that the session (or its agent) participates in the target thread.
	sid := sess.ID
	_, hasSessPart, err := s.messaging.repo.FindParticipant(ctx, threadID, sess.AgentID, &sid)
	if err != nil {
		return err
	}
	hasAgentPart := false
	if !hasSessPart {
		_, hasAgentPart, err = s.messaging.repo.FindParticipant(ctx, threadID, sess.AgentID, nil)
		if err != nil {
			return err
		}
	}
	if !hasSessPart && !hasAgentPart {
		return domain.Forbidden(
			apiv3.CodeNotParticipant,
			fmt.Sprintf("Session %d is not a participant of thread %d.", sess.ID, threadID),
			"Only announce turn waits for threads in which the session participates.",
		)
	}
	return nil
}

func (s *OrchestrationService) recordAnnounceTurnWait(ctx context.Context, sess domain.SessionDetail, th domain.Thread, messageIDs []int64, since, now time.Time) (int64, error) {
	var lineID int64
	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		id, txErr := s.createAnnounceTurnWaitInTx(txCtx, sess, th, messageIDs, since, now)
		lineID = id
		return txErr
	})
	if err != nil {
		return 0, err
	}
	return lineID, nil
}

func (s *OrchestrationService) createAnnounceTurnWaitInTx(txCtx context.Context, sess domain.SessionDetail, th domain.Thread, messageIDs []int64, since, now time.Time) (int64, error) {
	sid := sess.ID
	aid := sess.AgentID
	eventData, _ := json.Marshal(map[string]any{
		"session_id":  sess.ID,
		"message_ids": messageIDs,
		"since":       since.UTC().Format(time.RFC3339),
	})
	lineText := fmt.Sprintf("⏳ %s (%s) is busy with a turn — %d message(s) waiting for delivery.", sess.Handle(), sess.Code, len(messageIDs))
	createdMsg, err := s.messaging.repo.CreateMessage(txCtx, domain.Message{
		ThreadID:        th.ID,
		OwnerUserID:     th.OwnerUserID,
		TeamID:          th.TeamID,
		Kind:            domain.MessageKindSystem,
		CausedByAgent:   &aid,
		CausedBySession: &sid,
		Content:         lineText,
		Event:           "waiting_turn",
		EventData:       eventData,
		CreatedAt:       now,
	})
	if err != nil {
		return 0, err
	}
	if _, err = s.repo.CreateTurnWait(txCtx, sess.ID, th.ID, createdMsg.ID, messageIDs, since.UTC(), now); err != nil {
		return 0, err
	}
	return createdMsg.ID, nil
}

// MarkTurnWaitDelivered marks a turn-wait notice delivered and adds a checkmark reaction from the session.
func (s *OrchestrationService) MarkTurnWaitDelivered(ctx context.Context, actor domain.Actor, sessionID, lineID int64) (bool, error) {
	if actor.Kind != domain.ActorMachine || actor.MachineID <= 0 {
		return false, domain.Forbidden(
			apiv3.CodeConnectorOnly,
			"Only enrolled machine connectors may mark turn waits delivered.",
			"Authenticate with a machine X-Agora-Token.",
		)
	}
	sess, err := s.sessions.GetSessionByID(ctx, sessionID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return false, domain.NotFound(
				apiv3.CodeUnknownSession,
				fmt.Sprintf("Session %d was not found.", sessionID),
				"Verify the session identifier.",
			)
		}
		return false, err
	}
	if sess.MachineID != actor.MachineID {
		return false, domain.Forbidden(
			apiv3.CodeForeignSession,
			"Session belongs to another machine.",
			"Use the token of the owning machine.",
		)
	}
	tw, err := s.repo.GetTurnWait(ctx, sessionID, lineID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return false, domain.NotFound(
				apiv3.CodeNotFound,
				fmt.Sprintf("Turn wait line %d was not found for session %d.", lineID, sessionID),
				"Verify the line identifier.",
			)
		}
		return false, err
	}

	now := s.clock.Now().UTC()
	var placed bool
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		marked, err := s.repo.MarkTurnWaitDelivered(txCtx, sessionID, lineID, now)
		if err != nil {
			return err
		}
		if s.messaging != nil {
			sid := sess.ID
			_, added, err := s.messaging.repo.AddReaction(txCtx, domain.Reaction{
				MessageID: lineID,
				ThreadID:  tw.ThreadID,
				AgentID:   sess.AgentID,
				SessionID: &sid,
				Emoji:     "✅",
				CreatedAt: now,
			})
			if err != nil {
				return err
			}
			placed = marked || added
		} else {
			placed = marked
		}
		return nil
	})
	if err != nil {
		return false, err
	}
	return placed, nil
}

// ServedWelcomeInput holds the payload for PUT /api/v3/connector/sessions/{session_id}/welcome.
type ServedWelcomeInput struct {
	Tool          string
	Source        string
	Body          string
	Characters    int
	Bytes         int
	MaxCharacters int
	MaxBytes      int
	Short         bool
}

// SaveServedWelcome persists the rendered welcome sheet delivered to a session.
func (s *OrchestrationService) SaveServedWelcome(ctx context.Context, actor domain.Actor, sessionID int64, in ServedWelcomeInput) (domain.ServedWelcome, error) {
	if actor.Kind != domain.ActorMachine || actor.MachineID <= 0 {
		return domain.ServedWelcome{}, domain.Forbidden(
			apiv3.CodeConnectorOnly,
			"Only enrolled machine connectors may save served welcomes.",
			"Authenticate with a machine X-Agora-Token.",
		)
	}
	sess, err := s.sessions.GetSessionByID(ctx, sessionID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.ServedWelcome{}, domain.NotFound(
				apiv3.CodeUnknownSession,
				fmt.Sprintf("Session %d was not found.", sessionID),
				"Verify the session identifier.",
			)
		}
		return domain.ServedWelcome{}, err
	}
	if sess.MachineID != actor.MachineID {
		return domain.ServedWelcome{}, domain.Forbidden(
			apiv3.CodeForeignSession,
			"Session belongs to another machine.",
			"Use the token of the owning machine.",
		)
	}
	tool := strings.TrimSpace(in.Tool)
	if tool == "" {
		tool = sess.AgentType
	}
	source := strings.TrimSpace(in.Source)
	if source == "" {
		source = "startup"
	}
	in.Body = domain.TruncateRunes(in.Body, 64000)
	now := s.clock.Now().UTC()
	var saved domain.ServedWelcome
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		var txErr error
		saved, txErr = s.repo.UpsertServedWelcome(txCtx, domain.ServedWelcome{
			SessionID:     sessionID,
			Tool:          tool,
			Source:        source,
			Body:          in.Body,
			Characters:    max(0, in.Characters),
			Bytes:         max(0, in.Bytes),
			MaxCharacters: max(0, in.MaxCharacters),
			MaxBytes:      max(0, in.MaxBytes),
			IsShort:       in.Short,
			ServedAt:      now,
		})
		return txErr
	})
	return saved, err
}
