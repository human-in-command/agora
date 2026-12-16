package app

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/shared/apiv3"
)

// ConnectorActivityInput holds one session's activity and token readings from PUT /api/v3/connector/activity.
type ConnectorActivityInput struct {
	SessionID        int64
	State            string
	Detail           string
	Since            *time.Time
	Permission       *ConnectorActivityPermission
	InputTokens      *int64
	OutputTokens     *int64
	CacheReadTokens  *int64
	CacheWriteTokens *int64
	Requests         *int
}

func normalizeActivityState(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "working", "travaille", "thinking", "tool":
		return "working"
	case "waiting", "attend", "permission":
		return "waiting"
	case "idle", "inactif":
		return "idle"
	case "unknown", "inconnu":
		return "unknown"
	default:
		return ""
	}
}

func truncateActivityDetail(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	r := []rune(s)
	if len(r) > maxActivityDetailRunes {
		return string(r[:maxActivityDetailRunes])
	}
	return s
}

func (s *OrchestrationService) publishUIEvent(ctx context.Context, userID int64, evType string, payloadMap map[string]any) {
	if s.bus == nil {
		return
	}
	raw, _ := json.Marshal(payloadMap)
	ev := ports.Event{
		Type:       evType,
		Payload:    raw,
		OccurredAt: s.clock.Now().UTC(),
	}
	if userID > 0 {
		ch := fmt.Sprintf("user_%d", userID)
		ev.Channel = ch
		_ = s.bus.Publish(ctx, ch, ev)
	}
}

// PutConnectorActivity persists per-minute session activity and token totals into activity_minutes and session_metrics.
func (s *OrchestrationService) PutConnectorActivity(
	ctx context.Context,
	actor domain.Actor,
	items []ConnectorActivityInput,
) ([]ConnectorSessionAck, error) {
	if actor.Kind != domain.ActorMachine || actor.MachineID <= 0 {
		return nil, domain.Forbidden(
			apiv3.CodeConnectorOnly,
			"Only enrolled machine connectors may push session activity.",
			"Authenticate with a machine X-Agora-Token.",
		)
	}
	now := s.clock.Now().UTC()
	minute := now.Truncate(time.Minute)

	// Phase 1: one read for the whole batch, then per-item ownership checks.
	guards, err := s.loadConnectorGuards(ctx, sessionIDsOf(items, func(it ConnectorActivityInput) int64 { return it.SessionID }))
	if err != nil {
		return nil, err
	}
	acks, work, presenceIDs := prepareConnectorActivityWork(items, actor.MachineID, guards)
	// Credit working seconds since the previous activity report when the session was working.
	s.creditConnectorActivityWorkSeconds(ctx, work, presenceIDs, now)

	// Phase 2: one transaction (one commit) for every accepted session.
	var closedReqs []closedPermissionRequest
	if countAcceptedActivityWork(work) > 0 {
		sequential := hasDuplicateIDs(sessionIDsOf(items, func(it ConnectorActivityInput) int64 { return it.SessionID }))
		closedReqs, err = s.persistConnectorActivityTx(ctx, work, guards, sequential, minute, now)
		if err != nil {
			return nil, err
		}
	}
	s.publishClosedPermissionRequests(ctx, closedReqs, now)

	// Phase 3: presence, per accepted session.
	s.applyConnectorActivityPresence(ctx, work, acks, now)
	if len(acks) > 0 {
		s.publishUIEvent(ctx, actor.UserID, "session.activity", map[string]any{
			"machine_id": actor.MachineID,
		})
	}
	return acks, nil
}

type connectorActivityWork struct {
	it        ConnectorActivityInput
	normState string
	hasTokens bool
	curr      domain.SessionTokenBaseline
	workByMin map[time.Time]int
}

func connectorTokenBaseline(it ConnectorActivityInput) (bool, domain.SessionTokenBaseline) {
	var curr domain.SessionTokenBaseline
	hasTokens := it.InputTokens != nil || it.OutputTokens != nil || it.CacheReadTokens != nil || it.CacheWriteTokens != nil || it.Requests != nil
	if !hasTokens {
		return false, curr
	}
	if it.InputTokens != nil && *it.InputTokens > 0 {
		curr.Input = *it.InputTokens
	}
	if it.OutputTokens != nil && *it.OutputTokens > 0 {
		curr.Output = *it.OutputTokens
	}
	if it.CacheReadTokens != nil && *it.CacheReadTokens > 0 {
		curr.CacheRead = *it.CacheReadTokens
	}
	if it.CacheWriteTokens != nil && *it.CacheWriteTokens > 0 {
		curr.CacheWrite = *it.CacheWriteTokens
	}
	if it.Requests != nil && *it.Requests >= 0 {
		v := *it.Requests
		curr.Requests = &v
	}
	return hasTokens, curr
}

func prepareConnectorActivityWork(items []ConnectorActivityInput, machineID int64, guards map[int64]ports.ConnectorSessionGuard) ([]ConnectorSessionAck, []*connectorActivityWork, []int64) {
	acks := make([]ConnectorSessionAck, len(items))
	work := make([]*connectorActivityWork, len(items))
	var presenceIDs []int64
	for i, it := range items {
		if ack, refused := refuseConnectorItem(it.SessionID, machineID, guards); refused {
			acks[i] = ack
			continue
		}
		w := &connectorActivityWork{it: it, normState: normalizeActivityState(it.State)}
		w.hasTokens, w.curr = connectorTokenBaseline(it)
		if w.normState != "" {
			presenceIDs = append(presenceIDs, it.SessionID)
		}
		work[i] = w
	}
	return acks, work, presenceIDs
}

func (s *OrchestrationService) creditConnectorActivityWorkSeconds(ctx context.Context, work []*connectorActivityWork, presenceIDs []int64, now time.Time) {
	if len(presenceIDs) == 0 {
		return
	}
	prevMap := s.GetSessionPresences(ctx, presenceIDs)
	for _, w := range work {
		if w == nil || w.normState == "" {
			continue
		}
		if prev, ok := prevMap[w.it.SessionID]; ok {
			w.workByMin = distributeWorkingSeconds(prev.ActivityState, prev.ActivityAt, now)
		}
	}
}

func countAcceptedActivityWork(work []*connectorActivityWork) int {
	accepted := 0
	for _, w := range work {
		if w != nil {
			accepted++
		}
	}
	return accepted
}

func (s *OrchestrationService) persistConnectorActivityTx(ctx context.Context, work []*connectorActivityWork, guards map[int64]ports.ConnectorSessionGuard, sequential bool, minute, now time.Time) ([]closedPermissionRequest, error) {
	var closedReqs []closedPermissionRequest
	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		closed, txErr := s.persistConnectorActivityInTx(txCtx, work, guards, sequential, minute, now)
		closedReqs = closed
		return txErr
	})
	if err != nil {
		return nil, err
	}
	return closedReqs, nil
}

func (s *OrchestrationService) flushConnectorActivityBatch(txCtx context.Context, lines []domain.ActivityMinuteRecord, mrecs []domain.SessionMetricRecord) error {
	if err := s.upsertActivityMinutesMany(txCtx, lines); err != nil {
		return err
	}
	if err := s.upsertSessionMetricsMany(txCtx, mrecs); err != nil {
		return err
	}
	return nil
}

func (s *OrchestrationService) persistConnectorActivityInTx(txCtx context.Context, work []*connectorActivityWork, guards map[int64]ports.ConnectorSessionGuard, sequential bool, minute, now time.Time) ([]closedPermissionRequest, error) {
	var lines []domain.ActivityMinuteRecord
	var mrecs []domain.SessionMetricRecord
	for _, w := range work {
		if w == nil {
			continue
		}
		itLines, mrec, err := s.connectorActivityMinuteRecordsInTx(txCtx, w, guards, minute, now)
		if err != nil {
			return nil, err
		}
		lines = append(lines, itLines...)
		if mrec != nil {
			mrecs = append(mrecs, *mrec)
		}
		if sequential {
			// A session repeated in the batch must see its own earlier write.
			if err := s.flushConnectorActivityBatch(txCtx, lines, mrecs); err != nil {
				return nil, err
			}
			lines, mrecs = nil, nil
		}
	}
	if err := s.flushConnectorActivityBatch(txCtx, lines, mrecs); err != nil {
		return nil, err
	}
	return s.followConnectorActivityPermissionsInTx(txCtx, work, now)
}

func (s *OrchestrationService) connectorActivityMinuteRecordsInTx(txCtx context.Context, w *connectorActivityWork, guards map[int64]ports.ConnectorSessionGuard, minute, now time.Time) ([]domain.ActivityMinuteRecord, *domain.SessionMetricRecord, error) {
	it := w.it
	var delta *domain.SessionTokenBaseline
	if w.hasTokens {
		base, err := s.repo.GetSessionTokenBaseline(txCtx, it.SessionID)
		if err != nil {
			return nil, nil, err
		}
		delta = computeTokenDelta(base, w.curr)
	}
	g := guards[it.SessionID]
	minuteReasoning := domain.EffectiveMinuteReasoning("", g.Reasoning, g.Model)
	lines := buildActivityMinuteRecords(it.SessionID, minute, w.workByMin, delta, minuteReasoning)
	if !w.hasTokens {
		return lines, nil, nil
	}
	tNow := now
	return lines, &domain.SessionMetricRecord{
		SessionID:          it.SessionID,
		TokensInput:        it.InputTokens,
		TokensOutput:       it.OutputTokens,
		TokensCacheRead:    it.CacheReadTokens,
		TokensCacheWrite:   it.CacheWriteTokens,
		TokensRequestCount: it.Requests,
		TokensAt:           &tNow,
	}, nil
}

func (s *OrchestrationService) followConnectorActivityPermissionsInTx(txCtx context.Context, work []*connectorActivityWork, now time.Time) ([]closedPermissionRequest, error) {
	var closedReqs []closedPermissionRequest
	for _, w := range work {
		if w == nil || w.normState == "" {
			continue
		}
		var perm *domain.PermissionBlock
		if w.it.Permission != nil {
			perm = domain.NewPermissionBlock(w.it.Permission.Tool, w.it.Permission.Description)
		}
		closed, txErr := s.followPermissionWait(txCtx, w.it.SessionID, w.normState, strings.TrimSpace(w.it.Detail), w.it.Since, perm, now)
		if txErr != nil {
			return nil, txErr
		}
		closedReqs = append(closedReqs, closed...)
	}
	return closedReqs, nil
}

func (s *OrchestrationService) applyConnectorActivityPresence(ctx context.Context, work []*connectorActivityWork, acks []ConnectorSessionAck, now time.Time) {
	for i, w := range work {
		if w == nil {
			continue
		}
		if w.normState != "" {
			normState := w.normState
			detail := truncateActivityDetail(w.it.Detail)
			since := w.it.Since
			s.mergeSessionPresence(ctx, w.it.SessionID, now, func(p *ports.SessionPresence) {
				t := now
				prevState := p.ActivityState
				p.ActivityState = normState
				p.ActivityDetail = detail
				p.ActivityAt = &t
				if normState == "working" {
					markSessionPresenceBusy(p, now)
				}
				if since != nil {
					ts := since.UTC()
					p.ActivitySince = &ts
				} else if prevState != normState || p.ActivitySince == nil {
					p.ActivitySince = &t
				}
			})
			if normState == "idle" {
				// Turn end observed through activity: send the single
				// handoff-note reminder when the note is still missing.
				// The sweeper retries on failure.
				_, _ = s.MaybeSendHandoffNoteReminder(ctx, w.it.SessionID)
			}
		}
		acks[i] = ConnectorSessionAck{SessionID: w.it.SessionID, Taken: true}
	}
}

// computeTokenDelta computes the non-negative delta between two cumulative token snapshots.
// When prev is nil (first send of a fresh conversation), baseline is zero and the full
// snapshot is credited. When any counter goes backwards (rewritten transcript or reset),
// it returns nil so the baseline is reset without crediting anything.
func computeTokenDelta(prev *domain.SessionTokenBaseline, curr domain.SessionTokenBaseline) *domain.SessionTokenBaseline {
	if prev == nil {
		zero := 0
		prev = &domain.SessionTokenBaseline{Requests: &zero}
	}
	if curr.Input < prev.Input ||
		curr.Output < prev.Output ||
		curr.CacheRead < prev.CacheRead ||
		curr.CacheWrite < prev.CacheWrite {
		return nil
	}
	var reqDelta *int
	if prev.Requests != nil && curr.Requests != nil {
		if *curr.Requests < *prev.Requests {
			return nil
		}
		d := *curr.Requests - *prev.Requests
		reqDelta = &d
	}
	return &domain.SessionTokenBaseline{
		Input:      curr.Input - prev.Input,
		Output:     curr.Output - prev.Output,
		CacheRead:  curr.CacheRead - prev.CacheRead,
		CacheWrite: curr.CacheWrite - prev.CacheWrite,
		Requests:   reqDelta,
	}
}

// distributeWorkingSeconds credits elapsed working seconds between the previous report and now
// when the previous state was "working", capped at activityWorkMaxDuration and split across UTC minutes.
func distributeWorkingSeconds(prevState string, prevAt *time.Time, now time.Time) map[time.Time]int {
	if prevState != "working" || prevAt == nil {
		return nil
	}
	start := prevAt.UTC()
	end := now.UTC()
	if !end.After(start) {
		return nil
	}
	if maxEnd := start.Add(activityWorkMaxDuration); end.After(maxEnd) {
		end = maxEnd
	}
	out := make(map[time.Time]int)
	t := start
	for t.Before(end) {
		minStart := t.Truncate(time.Minute)
		edge := minStart.Add(time.Minute)
		segEnd := edge
		if end.Before(segEnd) {
			segEnd = end
		}
		sec := int(math.Round(segEnd.Sub(t).Seconds()))
		if sec > 0 {
			out[minStart] += sec
		}
		t = edge
	}
	return out
}

// buildActivityMinuteRecords merges credited working seconds and token deltas into
// sorted non-empty ActivityMinuteRecord increments ready for additive upsert.
func buildActivityMinuteRecords(
	sessionID int64,
	nowMinute time.Time,
	workByMin map[time.Time]int,
	delta *domain.SessionTokenBaseline,
	reasoning string,
) []domain.ActivityMinuteRecord {
	normReasoning := domain.NormalizeUsageReasoning(reasoning)
	byMin := make(map[time.Time]*domain.ActivityMinuteRecord, len(workByMin)+1)
	for m, sec := range workByMin {
		if sec <= 0 {
			continue
		}
		mt := m.UTC().Truncate(time.Minute)
		byMin[mt] = &domain.ActivityMinuteRecord{
			SessionID:      sessionID,
			Minute:         mt,
			WorkingSeconds: sec,
			Reasoning:      normReasoning,
		}
	}
	if delta != nil {
		req := 0
		if delta.Requests != nil && *delta.Requests > 0 {
			req = *delta.Requests
		}
		if delta.Input > 0 || delta.Output > 0 || delta.CacheRead > 0 || delta.CacheWrite > 0 || req > 0 {
			mt := nowMinute.UTC().Truncate(time.Minute)
			rec, ok := byMin[mt]
			if !ok {
				rec = &domain.ActivityMinuteRecord{
					SessionID: sessionID,
					Minute:    mt,
					Reasoning: normReasoning,
				}
				byMin[mt] = rec
			}
			rec.InputTokens += delta.Input
			rec.OutputTokens += delta.Output
			rec.CacheReadTokens += delta.CacheRead
			rec.CacheWriteTokens += delta.CacheWrite
			rec.Requests += req
		}
	}
	if len(byMin) == 0 {
		return nil
	}
	keys := make([]time.Time, 0, len(byMin))
	for k := range byMin {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i].Before(keys[j]) })
	out := make([]domain.ActivityMinuteRecord, 0, len(keys))
	for _, k := range keys {
		out = append(out, *byMin[k])
	}
	return out
}
