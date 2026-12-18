package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/shared/apiv3"
)

// ConnectorSessionMetricInput holds one session's metrics from PUT /api/v3/connector/sessions/metrics.
type ConnectorSessionMetricInput struct {
	SessionID    int64
	Tool         string
	Version      string
	Present      map[string]any
	Missing      map[string]any
	MissingKinds map[string]string
	Model        string
	Reasoning    string
	ContextUsed  *int
	ContextMax   *int
	InTurn       *bool
	Nature       string
	MetricState  string
	MetricReason string
	MeasuredFor  *time.Time
}

// ConnectorSessionAck reports acceptance or refusal of one session metric or activity item.
type ConnectorSessionAck struct {
	SessionID            int64
	Taken                bool
	Code                 string
	Reason               string
	AutoHandoffTriggered bool
	ObservedCompactions  []int64
}

// PutConnectorSessionMetrics persists session metrics and triggers automatic handoffs when threshold is crossed.
func (s *OrchestrationService) PutConnectorSessionMetrics(
	ctx context.Context,
	actor domain.Actor,
	items []ConnectorSessionMetricInput,
) ([]ConnectorSessionAck, error) {
	if actor.Kind != domain.ActorMachine || actor.MachineID <= 0 {
		return nil, domain.Forbidden(
			apiv3.CodeConnectorOnly,
			"Only enrolled machine connectors may push session metrics.",
			"Authenticate with a machine X-Agora-Token.",
		)
	}
	now := s.clock.Now().UTC()
	autoCfg, _ := s.repo.GetUserAutoSuccessorConfig(ctx, actor.UserID)
	if autoCfg.Threshold <= 0 {
		autoCfg.Threshold = domain.DefaultAutoSuccessorThreshold
	}
	// Phase 1: one read for the whole batch, then per-item ownership checks.
	guards, err := s.loadConnectorGuards(ctx, sessionIDsOf(items, func(it ConnectorSessionMetricInput) int64 { return it.SessionID }))
	if err != nil {
		return nil, err
	}
	acks, work, recs := prepareConnectorSessionMetrics(items, actor.MachineID, guards, now)
	// Phase 2: one transaction (one commit) for every accepted session.
	observed, err := s.persistConnectorSessionMetricsTx(ctx, recs, work, now)
	if err != nil {
		return nil, err
	}
	// Phase 3: presence and automatic handoff, per accepted session.
	for i, w := range work {
		if w == nil {
			continue
		}
		acks[i] = s.processConnectorMetricWorkItem(ctx, actor, w, autoCfg, observed[w.it.SessionID], now)
	}
	if len(acks) > 0 {
		s.publishUIEvent(ctx, actor.UserID, "session.metrics", map[string]any{
			"machine_id": actor.MachineID,
		})
	}
	return acks, nil
}

type connectorSessionMetricWork struct {
	it            ConnectorSessionMetricInput
	nature        string
	mState        string
	before        *int
	prevModel     string
	prevReasoning string
}

func normalizeMetricNature(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "fill", "remplissage":
		return "fill"
	case "cumulative", "cumul":
		return "cumulative"
	default:
		return ""
	}
}

func normalizeMetricState(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "failed", "echec":
		return "failed"
	case "ok":
		return "ok"
	case "":
		return ""
	default:
		return "ok"
	}
}

func prepareConnectorSessionMetrics(items []ConnectorSessionMetricInput, machineID int64, guards map[int64]ports.ConnectorSessionGuard, now time.Time) ([]ConnectorSessionAck, []*connectorSessionMetricWork, []domain.SessionMetricRecord) {
	acks := make([]ConnectorSessionAck, len(items))
	work := make([]*connectorSessionMetricWork, len(items))
	recs := make([]domain.SessionMetricRecord, 0, len(items))
	for i, it := range items {
		if ack, refused := refuseConnectorItem(it.SessionID, machineID, guards); refused {
			acks[i] = ack
			continue
		}
		nature := normalizeMetricNature(it.Nature)
		mState := normalizeMetricState(it.MetricState)
		capsJSON := marshalSessionCapabilities(it.Present, it.Missing, it.MissingKinds, it.Version)
		measuredAt := now
		recs = append(recs, domain.SessionMetricRecord{
			SessionID:    it.SessionID,
			ContextUsed:  it.ContextUsed,
			ContextMax:   it.ContextMax,
			Nature:       nature,
			MetricState:  mState,
			MetricReason: strings.TrimSpace(it.MetricReason),
			MeasuredAt:   &measuredAt,
			MeasuredFor:  it.MeasuredFor,
			Model:        strings.TrimSpace(it.Model),
			Reasoning:    strings.TrimSpace(it.Reasoning),
			Capabilities: capsJSON,
			InTurn:       it.InTurn,
		})
		g := guards[it.SessionID]
		work[i] = &connectorSessionMetricWork{
			it:            it,
			nature:        nature,
			mState:        mState,
			before:        g.ContextUsed,
			prevModel:     g.Model,
			prevReasoning: g.Reasoning,
		}
	}
	return acks, work, recs
}

func (s *OrchestrationService) persistConnectorSessionMetricsTx(ctx context.Context, recs []domain.SessionMetricRecord, work []*connectorSessionMetricWork, now time.Time) (map[int64][]int64, error) {
	observed := make(map[int64][]int64)
	if len(recs) == 0 {
		return observed, nil
	}
	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		if err := s.upsertSessionMetricsMany(txCtx, recs); err != nil {
			return err
		}
		return s.completeMetricWorkCompactionsInTx(txCtx, work, observed, now)
	})
	if err != nil {
		return nil, err
	}
	return observed, nil
}

func metricWorkCompactionCandidate(w *connectorSessionMetricWork) bool {
	return w != nil && w.before != nil && *w.before > 0 &&
		w.it.ContextUsed != nil && w.nature != "cumulative" &&
		float64(*w.it.ContextUsed) < float64(*w.before)*0.5
}

func (s *OrchestrationService) completeMetricWorkCompactionsInTx(txCtx context.Context, work []*connectorSessionMetricWork, observed map[int64][]int64, now time.Time) error {
	for _, w := range work {
		if !metricWorkCompactionCandidate(w) {
			continue
		}
		closedIDs, cErr := s.repo.CompleteOpenCompactionsForSession(txCtx, w.it.SessionID, *w.before, *w.it.ContextUsed, now)
		if cErr != nil {
			return cErr
		}
		observed[w.it.SessionID] = closedIDs
	}
	return nil
}

func (s *OrchestrationService) processConnectorMetricWorkItem(ctx context.Context, actor domain.Actor, w *connectorSessionMetricWork, autoCfg domain.UserAutoSuccessorConfig, observedCompactions []int64, now time.Time) ConnectorSessionAck {
	it := w.it
	if it.InTurn != nil {
		inTurn := *it.InTurn
		s.mergeSessionPresence(ctx, it.SessionID, now, func(p *ports.SessionPresence) {
			v := inTurn
			p.InTurn = &v
			if inTurn {
				markSessionPresenceBusy(p, now)
			}
		})
	}
	s.maybeRecordLaunchConfigDrift(ctx, actor, it, w.prevModel, w.prevReasoning, now)
	autoTriggered := s.maybeTriggerAutoHandoff(ctx, actor, it, w.nature, w.mState, autoCfg, now)
	if it.InTurn != nil && !*it.InTurn {
		// Turn end observed: a session that received its handoff signal in
		// the same lot and deposited no note gets its single reminder. The
		// sweeper retries on failure, so a failed attempt stays silent here.
		_, _ = s.MaybeSendHandoffNoteReminder(ctx, it.SessionID)
	}
	return ConnectorSessionAck{
		SessionID:            it.SessionID,
		Taken:                true,
		AutoHandoffTriggered: autoTriggered,
		ObservedCompactions:  observedCompactions,
	}
}

func (s *OrchestrationService) maybeTriggerAutoHandoff(ctx context.Context, actor domain.Actor, it ConnectorSessionMetricInput, nature, mState string, autoCfg domain.UserAutoSuccessorConfig, now time.Time) bool {
	effectiveThreshold := domain.AutoHandoffEffectiveThreshold(autoCfg.Threshold, it.ContextMax)
	if !autoCfg.Enabled || effectiveThreshold <= 0 ||
		it.ContextUsed == nil || *it.ContextUsed < effectiveThreshold ||
		nature == "cumulative" || (mState != "" && mState != "ok") {
		return false
	}
	aboveCap := it.InTurn == nil || !*it.InTurn || float64(*it.ContextUsed) > domain.AutoHandoffInTurnCap(effectiveThreshold, it.ContextMax)
	if !aboveCap {
		return false
	}
	guard, gErr := s.repo.GetSessionAutoHandoffGuard(ctx, it.SessionID)
	if gErr != nil || s.autoHandoffBlocked(ctx, it, guard, now) {
		return false
	}
	sess, sErr := s.sessions.GetSessionByID(ctx, it.SessionID)
	if sErr != nil {
		return false
	}
	ctxUsed := *it.ContextUsed
	thresh := effectiveThreshold
	// On a client project the data marks choose the successor, in RequestHandoff.
	if _, marksErr := s.sessionProjectMarks(ctx, sess); marksErr != nil {
		s.recordAutoHandoffRefusal(ctx, it.SessionID, now)
		return false
	}
	_, hErr := s.RequestHandoff(ctx, actor, it.SessionID, RequestHandoffInput{
		Reason:           fmt.Sprintf("Automatic handoff: context reached %d tokens (threshold %d).", ctxUsed, thresh),
		TriggerKind:      "auto",
		TriggerContext:   &ctxUsed,
		TriggerThreshold: &thresh,
	})
	if hErr == nil {
		if s.ephemeral != nil {
			cooldownKey := fmt.Sprintf("auto_handoff_cooldown:%d", it.SessionID)
			_ = s.ephemeral.SetKV(ctx, cooldownKey, []byte(now.Format(time.RFC3339)), time.Hour)
		}
		s.recordAutoHandoffGlobalTrigger(ctx, now)
		return true
	}
	s.logAutoHandoffFailure(sess, ctxUsed, thresh, it.ContextMax, hErr)
	s.recordAutoHandoffRefusal(ctx, it.SessionID, now)
	return false
}

func (s *OrchestrationService) autoHandoffBlocked(ctx context.Context, it ConnectorSessionMetricInput, guard domain.AutoHandoffGuard, now time.Time) bool {
	recentAbandon := guard.LastAbandonedAt != nil && now.Before(guard.LastAbandonedAt.Add(time.Hour))
	onCooldown := false
	if s.ephemeral != nil {
		cooldownKey := fmt.Sprintf("auto_handoff_cooldown:%d", it.SessionID)
		if v, ok, err := s.ephemeral.GetKV(ctx, cooldownKey); err == nil && ok && len(v) > 0 {
			onCooldown = true
		}
	}
	onRefusalCooldown := s.isAutoHandoffRefusalOnCooldown(ctx, it.SessionID, now)
	globalRateLimited := (guard.LastGlobalAutoAt != nil && now.Before(guard.LastGlobalAutoAt.Add(time.Minute))) ||
		s.isAutoHandoffGlobalRateLimited(ctx, now)
	return guard.SessionEnded || !guard.LaunchedByAgora ||
		domain.AutoHandoffBreakerTripped(guard.AbandonedCount) ||
		guard.HasActiveHandoff || guard.AlreadyRelayed || guard.HasPendingTerminate ||
		recentAbandon || onCooldown || onRefusalCooldown || globalRateLimited
}

const (
	autoHandoffRefusalCooldown = 15 * time.Minute
	autoHandoffGlobalInterval  = time.Minute
	autoHandoffGlobalKVKey     = "auto_handoff_global_last"
)

func (s *OrchestrationService) logAutoHandoffFailure(sess domain.SessionDetail, ctxUsed, threshold int, contextMax *int, err error) {
	if err == nil {
		return
	}
	logger := s.logger
	if logger == nil {
		logger = slog.Default()
	}
	attrs := []any{
		slog.Int64("session_id", sess.ID),
		slog.String("session_code", sess.Code),
		slog.String("agent", sess.AgentName),
		slog.String("machine", sess.MachineName),
		slog.Int("context_used", ctxUsed),
		slog.Int("threshold", threshold),
		slog.String("error", err.Error()),
	}
	if contextMax != nil && *contextMax > 0 {
		attrs = append(attrs, slog.Int("context_max", *contextMax))
	}
	var refusal *domain.Refusal
	if errors.As(err, &refusal) {
		attrs = append(attrs, slog.String("code", string(refusal.Code)))
		logger.Warn("automatic handoff refused", attrs...)
		return
	}
	logger.Error("automatic handoff failed", attrs...)
}

func (s *OrchestrationService) isAutoHandoffRefusalOnCooldown(ctx context.Context, sessionID int64, now time.Time) bool {
	if s.ephemeral != nil {
		key := fmt.Sprintf("auto_handoff_refusal:%d", sessionID)
		if v, ok, err := s.ephemeral.GetKV(ctx, key); err == nil && ok && len(v) > 0 {
			if ts, pErr := time.Parse(time.RFC3339Nano, string(v)); pErr == nil {
				if now.Before(ts.Add(autoHandoffRefusalCooldown)) {
					return true
				}
			} else {
				return true
			}
		}
	}
	s.autoMu.Lock()
	defer s.autoMu.Unlock()
	if until, ok := s.autoRefusalUntil[sessionID]; ok && now.Before(until) {
		return true
	}
	return false
}

func (s *OrchestrationService) recordAutoHandoffRefusal(ctx context.Context, sessionID int64, now time.Time) {
	if s.ephemeral != nil {
		key := fmt.Sprintf("auto_handoff_refusal:%d", sessionID)
		_ = s.ephemeral.SetKV(ctx, key, []byte(now.Format(time.RFC3339Nano)), autoHandoffRefusalCooldown)
	}
	s.autoMu.Lock()
	defer s.autoMu.Unlock()
	if s.autoRefusalUntil == nil {
		s.autoRefusalUntil = make(map[int64]time.Time)
	}
	s.autoRefusalUntil[sessionID] = now.Add(autoHandoffRefusalCooldown)
}

func (s *OrchestrationService) isAutoHandoffGlobalRateLimited(ctx context.Context, now time.Time) bool {
	if s.ephemeral != nil {
		if v, ok, err := s.ephemeral.GetKV(ctx, autoHandoffGlobalKVKey); err == nil && ok && len(v) > 0 {
			if ts, pErr := time.Parse(time.RFC3339Nano, string(v)); pErr == nil {
				if now.Before(ts.Add(autoHandoffGlobalInterval)) {
					return true
				}
			} else {
				return true
			}
		}
	}
	s.autoMu.Lock()
	defer s.autoMu.Unlock()
	return !s.autoGlobalLast.IsZero() && now.Before(s.autoGlobalLast.Add(autoHandoffGlobalInterval))
}

func (s *OrchestrationService) recordAutoHandoffGlobalTrigger(ctx context.Context, now time.Time) {
	if s.ephemeral != nil {
		_ = s.ephemeral.SetKV(ctx, autoHandoffGlobalKVKey, []byte(now.Format(time.RFC3339Nano)), autoHandoffGlobalInterval)
	}
	s.autoMu.Lock()
	defer s.autoMu.Unlock()
	s.autoGlobalLast = now
}
