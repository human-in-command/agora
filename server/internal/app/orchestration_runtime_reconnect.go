package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/shared/apiv3"
)

const reconnectCodeTTL = 15 * time.Minute

func reconnectCodeKey(streamID string) string {
	return "reconnect:code:" + streamID
}

func (s *OrchestrationService) setReconnectCode(ctx context.Context, streamID, code string) {
	if s.ephemeral != nil {
		if err := s.ephemeral.SetKV(ctx, reconnectCodeKey(streamID), []byte(code), reconnectCodeTTL); err == nil {
			return
		}
	}
	s.reconnectCodeMu.Lock()
	defer s.reconnectCodeMu.Unlock()
	if s.reconnectCodes == nil {
		s.reconnectCodes = make(map[string]string)
	}
	s.reconnectCodes[streamID] = code
}

func (s *OrchestrationService) takeReconnectCode(ctx context.Context, streamID string) (string, bool) {
	if s.ephemeral != nil {
		if raw, ok, err := s.ephemeral.GetAndDeleteKV(ctx, reconnectCodeKey(streamID)); err == nil && ok {
			return string(raw), true
		}
	}
	s.reconnectCodeMu.Lock()
	defer s.reconnectCodeMu.Unlock()
	if s.reconnectCodes == nil {
		return "", false
	}
	code, ok := s.reconnectCodes[streamID]
	if ok {
		delete(s.reconnectCodes, streamID)
	}
	return code, ok
}

func (s *OrchestrationService) clearReconnectCode(ctx context.Context, streamID string) {
	if s.ephemeral != nil {
		_, _, _ = s.ephemeral.GetAndDeleteKV(ctx, reconnectCodeKey(streamID))
	}
	s.reconnectCodeMu.Lock()
	defer s.reconnectCodeMu.Unlock()
	if s.reconnectCodes != nil {
		delete(s.reconnectCodes, streamID)
	}
}

// PublishReconnectWake notifies a machine's connector waiting on /connector/reconnect.
func (s *OrchestrationService) PublishReconnectWake(ctx context.Context, machineID int64, eventType, streamID, step, tool string) {
	if s.bus == nil || machineID <= 0 {
		return
	}
	payload := map[string]any{"id": streamID, "step": step}
	if tool != "" {
		payload["tool"] = tool
	}
	raw, _ := json.Marshal(payload)
	_ = s.bus.Publish(ctx, reconnectChannel(machineID), ports.Event{
		Type:       eventType,
		Payload:    raw,
		OccurredAt: s.clock.Now().UTC(),
	})
}

// deliverReconnectFlow prepares a reconnect stream for the connector. When the
// flow is at step "code", it atomically pops the ephemeral in-memory OAuth code,
// attaches it to the returned flow, and transitions the persisted step to
// "verification" so the code is never stored in DB or delivered twice.
func (s *OrchestrationService) deliverReconnectFlow(ctx context.Context, machineID int64, flow *domain.ReconnectStream) (*domain.ReconnectStream, error) {
	if flow == nil {
		return nil, nil
	}
	if flow.Step != "code" {
		return flow, nil
	}
	if ctx.Err() != nil {
		return nil, nil
	}
	code, ok := s.takeReconnectCode(ctx, flow.ID)
	out := *flow
	if ok {
		out.Code = code
	}
	now := s.clock.Now().UTC()
	awaitingFalse := false
	_ = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		_, txErr := s.repo.UpdateReconnectStreamStep(
			txCtx, flow.ID, machineID,
			"verification", "", "", &awaitingFalse, "", now,
		)
		return txErr
	})
	return &out, nil
}

// WaitConnectorReconnect long-polls for an active tool reconnection stream on the connector's machine.
func (s *OrchestrationService) WaitConnectorReconnect(
	ctx context.Context,
	actor domain.Actor,
	known string,
	wait time.Duration,
) (*domain.ReconnectStream, error) {
	if actor.Kind != domain.ActorMachine || actor.MachineID <= 0 {
		return nil, domain.Forbidden(
			apiv3.CodeConnectorOnly,
			"Only enrolled machine connectors may poll reconnection flows.",
			"Authenticate with a machine X-Agora-Token.",
		)
	}
	if wait < 0 {
		wait = 0
	}
	if wait > 55*time.Second {
		wait = 55 * time.Second
	}
	normKnown := normalizeReconnectKnown(known)
	flow, changed, err := s.checkReconnectStreamForMachine(ctx, actor.MachineID, normKnown)
	if err != nil {
		return nil, err
	}
	if changed || wait == 0 || s.bus == nil {
		if changed {
			return s.deliverReconnectFlow(ctx, actor.MachineID, flow)
		}
		return flow, nil
	}
	sub, err := s.bus.Subscribe(ctx, reconnectChannel(actor.MachineID))
	if err != nil {
		return nil, fmt.Errorf("subscribe to reconnect channel: %w", err)
	}
	defer func() { _ = sub.Close() }()
	flow, changed, err = s.checkReconnectStreamForMachine(ctx, actor.MachineID, normKnown)
	if err != nil {
		return nil, err
	}
	if changed {
		return s.deliverReconnectFlow(ctx, actor.MachineID, flow)
	}
	return s.pollReconnectFlowUntilChanged(ctx, actor.MachineID, normKnown, wait, sub, flow)
}

func (s *OrchestrationService) checkReconnectStreamForMachine(ctx context.Context, machineID int64, normKnown string) (*domain.ReconnectStream, bool, error) {
	rs, err := s.repo.GetActiveReconnectStreamForMachine(ctx, machineID)
	if errors.Is(err, domain.ErrNotFound) {
		return nil, normKnown != "", nil
	}
	if err != nil {
		return nil, false, err
	}
	sig := rs.ID + ":" + rs.Step
	changed := sig != normKnown || rs.Step == "code"
	return &rs, changed, nil
}

func (s *OrchestrationService) pollReconnectFlowUntilChanged(ctx context.Context, machineID int64, normKnown string, wait time.Duration, sub ports.Subscription, flow *domain.ReconnectStream) (*domain.ReconnectStream, error) {
	timer := time.NewTimer(wait)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return flow, nil
		case <-timer.C:
			return flow, nil
		case _, ok := <-sub.Events():
			if !ok {
				return flow, nil
			}
			var changed bool
			var err error
			flow, changed, err = s.checkReconnectStreamForMachine(ctx, machineID, normKnown)
			if err != nil {
				return nil, err
			}
			if changed {
				return s.deliverReconnectFlow(ctx, machineID, flow)
			}
		}
	}
}

// ReconnectStepInput holds the payload for POST /api/v3/connector/reconnect/{id}.
type ReconnectStepInput struct {
	Step         string
	URL          string
	UserCode     string
	AwaitingCode *bool
	Message      string
}

// ReportConnectorReconnectStep updates a reconnection stream step and notifies waiters via EventBus.
func (s *OrchestrationService) ReportConnectorReconnectStep(
	ctx context.Context,
	actor domain.Actor,
	streamID string,
	in ReconnectStepInput,
) (domain.ReconnectStream, error) {
	if actor.Kind != domain.ActorMachine || actor.MachineID <= 0 {
		return domain.ReconnectStream{}, domain.Forbidden(
			apiv3.CodeConnectorOnly,
			"Only enrolled machine connectors may report reconnection steps.",
			"Authenticate with a machine X-Agora-Token.",
		)
	}
	step := strings.ToLower(strings.TrimSpace(in.Step))
	switch step {
	case "link", "verification", "done", "failed", "cancelled", "expired":
	default:
		return domain.ReconnectStream{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Invalid reconnection step.",
			"Use link, verification, done, failed, cancelled, or expired.",
			apiv3.FieldProblem{Name: "step", Problem: "invalid step"},
		)
	}

	existing, err := s.repo.GetReconnectStreamByID(ctx, streamID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.ReconnectStream{}, domain.NotFound(
				apiv3.CodeNotFound,
				fmt.Sprintf("Reconnect stream %q was not found.", streamID),
				"Verify the reconnect stream identifier.",
			)
		}
		return domain.ReconnectStream{}, err
	}
	if existing.MachineID != actor.MachineID {
		return domain.ReconnectStream{}, domain.Forbidden(
			apiv3.CodeForeignSession,
			"Reconnect stream belongs to another machine.",
			"Authenticate with the owning machine token.",
		)
	}

	now := s.clock.Now().UTC()
	trimmedURL := strings.TrimSpace(in.URL)
	if (step == "link" || trimmedURL != "") && !domain.AllowedReconnectURL(existing.Tool, trimmedURL) {
		_ = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
			_, txErr := s.repo.UpdateReconnectStreamStep(
				txCtx, streamID, actor.MachineID,
				"failed", "", "", nil,
				"the host returned an unexpected login URL", now,
			)
			return txErr
		})
		if s.bus != nil {
			raw, _ := json.Marshal(map[string]any{"id": existing.ID, "step": "failed"})
			_ = s.bus.Publish(ctx, reconnectChannel(actor.MachineID), ports.Event{
				Type:       "reconnect.updated",
				Payload:    raw,
				OccurredAt: now,
			})
		}
		return domain.ReconnectStream{}, domain.InvalidInput(
			apiv3.RefusalCode("link_rejected"),
			"The login URL is not an allowed https URL for this tool.",
			"Abort the login in progress on the host.",
			apiv3.FieldProblem{Name: "url", Problem: "not an allowed https URL for this tool"},
		)
	}

	var updated domain.ReconnectStream
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		var txErr error
		updated, txErr = s.repo.UpdateReconnectStreamStep(
			txCtx, streamID, actor.MachineID,
			step, trimmedURL, strings.TrimSpace(in.UserCode),
			in.AwaitingCode, strings.TrimSpace(in.Message), now,
		)
		if txErr != nil || step != "done" {
			return txErr
		}
		// The connector verified the login: the tool is connected now, not at its next
		// heartbeat, so the "cut-off tool" card does not come back after a success. A real
		// later disconnection is still pushed by the connector and overrides this row.
		_, txErr = s.repo.UpsertToolConnection(txCtx, domain.ToolConnection{
			MachineID: actor.MachineID,
			Tool:      existing.Tool,
			State:     "connected",
			Since:     &now,
			Source:    "reconnect",
			UpdatedAt: now,
		})
		return txErr
	})
	if err != nil {
		return domain.ReconnectStream{}, err
	}
	if step == "done" || step == "failed" || step == "cancelled" || step == "expired" {
		s.clearReconnectCode(ctx, streamID)
	}
	if s.bus != nil {
		raw, _ := json.Marshal(map[string]any{"id": updated.ID, "step": updated.Step})
		_ = s.bus.Publish(ctx, reconnectChannel(actor.MachineID), ports.Event{
			Type:       "reconnect.updated",
			Payload:    raw,
			OccurredAt: now,
		})
	}
	return updated, nil
}

// PasteReconnectCode stores an operator-pasted OAuth code in ephemeral memory only,
// transitions the stream to step "code", and wakes the machine connector immediately.
func (s *OrchestrationService) PasteReconnectCode(ctx context.Context, actor domain.Actor, streamID, rawCode string) (domain.ReconnectStream, error) {
	if !actor.IsAuthenticated() || actor.Kind != domain.ActorOperator || actor.UserID <= 0 {
		return domain.ReconnectStream{}, domain.Forbidden(
			apiv3.CodeNotOperator,
			"Human operator authentication is required to paste a reconnection code.",
			"Authenticate as the owning human operator via the web interface.",
		)
	}
	existing, err := s.repo.GetReconnectStreamByID(ctx, streamID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.ReconnectStream{}, domain.NotFound(
				apiv3.CodeNotFound,
				"Reconnect stream not found.",
				"Restart reconnection from the For You card.",
			)
		}
		return domain.ReconnectStream{}, err
	}
	if existing.OwnerUserID != actor.UserID {
		return domain.ReconnectStream{}, domain.NotFound(
			apiv3.CodeNotFound,
			"Reconnect stream not found.",
			"Restart reconnection from the For You card.",
		)
	}
	if existing.Step != "link" || !existing.AwaitingCode {
		return domain.ReconnectStream{}, domain.Conflict(
			apiv3.RefusalCode("no_code_expected"),
			fmt.Sprintf("This login is not expecting a code right now (step: %s).", existing.Step),
			"Restart reconnection from the card if it failed.",
		)
	}
	cleaned, ok := domain.ValidateReconnectCode(rawCode)
	if !ok {
		return domain.ReconnectStream{}, domain.InvalidInput(
			apiv3.RefusalCode("unreadable_code"),
			fmt.Sprintf("The pasted code is not valid (empty, over %d characters, or contains whitespace/control characters).", domain.MaxReconnectCodeLength),
			"Copy the full code from the login page and paste it as-is.",
			apiv3.FieldProblem{Name: "code", Problem: "must be printable ASCII without whitespace"},
		)
	}

	s.setReconnectCode(ctx, streamID, cleaned)
	now := s.clock.Now().UTC()
	awaitingFalse := false
	var updated domain.ReconnectStream
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		var txErr error
		updated, txErr = s.repo.UpdateReconnectStreamStep(
			txCtx, streamID, existing.MachineID,
			"code", "", "", &awaitingFalse, "", now,
		)
		return txErr
	})
	if err != nil {
		s.clearReconnectCode(ctx, streamID)
		return domain.ReconnectStream{}, err
	}
	updated.Code = ""
	s.PublishReconnectWake(ctx, existing.MachineID, "reconnect.code", updated.ID, updated.Step, updated.Tool)
	return updated, nil
}

// CancelReconnectStream cancels an operator's reconnection flow, wipes any ephemeral
// code from memory, and wakes the machine connector immediately.
func (s *OrchestrationService) CancelReconnectStream(ctx context.Context, actor domain.Actor, streamID string) (domain.ReconnectStream, error) {
	if !actor.IsAuthenticated() || actor.Kind != domain.ActorOperator || actor.UserID <= 0 {
		return domain.ReconnectStream{}, domain.Forbidden(
			apiv3.CodeNotOperator,
			"Human operator authentication is required to cancel a reconnection flow.",
			"Authenticate as the owning human operator via the web interface.",
		)
	}
	existing, err := s.repo.GetReconnectStreamByID(ctx, streamID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.ReconnectStream{}, domain.NotFound(
				apiv3.CodeNotFound,
				"Reconnect stream not found.",
				"Verify stream_id.",
			)
		}
		return domain.ReconnectStream{}, err
	}
	if existing.OwnerUserID != actor.UserID {
		return domain.ReconnectStream{}, domain.NotFound(
			apiv3.CodeNotFound,
			"Reconnect stream not found.",
			"Verify stream_id.",
		)
	}
	s.clearReconnectCode(ctx, streamID)
	if existing.FinishedAt != nil {
		existing.Code = ""
		return existing, nil
	}
	now := s.clock.Now().UTC()
	awaitingFalse := false
	var updated domain.ReconnectStream
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		var txErr error
		updated, txErr = s.repo.UpdateReconnectStreamStep(
			txCtx, streamID, existing.MachineID,
			"cancelled", "", "", &awaitingFalse, "reconnection cancelled", now,
		)
		return txErr
	})
	if err != nil {
		return domain.ReconnectStream{}, err
	}
	updated.Code = ""
	s.PublishReconnectWake(ctx, existing.MachineID, "reconnect.cancelled", updated.ID, updated.Step, updated.Tool)
	return updated, nil
}

// StartReconnectStream creates a new reconnection flow for a machine and wakes its connector.
func (s *OrchestrationService) StartReconnectStream(ctx context.Context, actor domain.Actor, machineID int64, streamID, tool string) (domain.ReconnectStream, error) {
	if !actor.IsAuthenticated() || actor.Kind != domain.ActorOperator || actor.UserID <= 0 {
		return domain.ReconnectStream{}, domain.Forbidden(
			apiv3.CodeNotOperator,
			"Human operator authentication is required to start a reconnection flow.",
			"Authenticate as the owning human operator via the web interface.",
		)
	}
	if machineID <= 0 {
		return domain.ReconnectStream{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"A valid machine is required to start a reconnection flow.",
			"Provide machine_id or machine.",
			apiv3.FieldProblem{Name: "machine_id", Problem: "must be a positive machine ID"},
		)
	}
	tool = strings.ToLower(strings.TrimSpace(tool))
	if tool == "" {
		return domain.ReconnectStream{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Tool name is required.",
			"Provide the tool name to reconnect.",
			apiv3.FieldProblem{Name: "tool", Problem: "required"},
		)
	}
	ownerUserID, retired, err := s.repo.GetMachineOwnership(ctx, machineID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.ReconnectStream{}, domain.NotFound(
				apiv3.CodeNoMachine,
				fmt.Sprintf("Machine %d was not found.", machineID),
				"Verify the machine identifier.",
			)
		}
		return domain.ReconnectStream{}, err
	}
	if ownerUserID != actor.UserID {
		return domain.ReconnectStream{}, domain.Forbidden(
			apiv3.CodeAccessDenied,
			"You cannot start a reconnection flow on a machine belonging to another owner.",
			"Target a machine within your own workspace.",
		)
	}
	if retired {
		return domain.ReconnectStream{}, domain.Conflict(
			apiv3.CodeMachineRetired,
			fmt.Sprintf("Machine %d is retired and cannot start a reconnection flow.", machineID),
			"Choose an active machine.",
		)
	}
	if !domain.IsReconnectableTool(tool) {
		return domain.ReconnectStream{}, domain.Conflict(
			apiv3.RefusalCode("reconnect_unavailable"),
			fmt.Sprintf("Tool %q does not support remote reconnection.", tool),
			"Reconnect the tool directly on the host.",
		)
	}
	if strings.TrimSpace(streamID) == "" {
		suffix, err := randomHex(12)
		if err != nil {
			return domain.ReconnectStream{}, err
		}
		streamID = "rc_" + suffix
	}
	now := s.clock.Now().UTC()
	var created domain.ReconnectStream
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		var txErr error
		created, txErr = s.repo.UpsertReconnectStream(txCtx, domain.ReconnectStream{
			ID:          streamID,
			MachineID:   machineID,
			OwnerUserID: actor.UserID,
			Tool:        tool,
			Step:        "request",
			CreatedAt:   now,
			UpdatedAt:   now,
		})
		return txErr
	})
	if err != nil {
		return domain.ReconnectStream{}, err
	}
	if s.bus != nil {
		raw, _ := json.Marshal(map[string]any{"id": created.ID, "step": created.Step, "tool": created.Tool})
		_ = s.bus.Publish(ctx, reconnectChannel(machineID), ports.Event{
			Type:       "reconnect.requested",
			Payload:    raw,
			OccurredAt: now,
		})
	}
	return created, nil
}
