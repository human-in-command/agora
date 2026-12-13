package app

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"agora/server/internal/adapters/postgres"
	"agora/server/internal/domain"
)

func TestPutConnectorSessionMetricsConfigDriftPostgres(t *testing.T) {
	pool := startAuditTestPostgres(t)
	ctx := context.Background()
	suffix := randomAuditSuffix(t)
	now := time.Now().UTC().Truncate(time.Second)

	userID, machineID, _, agentAID, sessManualID, _, _ := seedO4UserAndAgents(t, ctx, pool, suffix)

	newLaunchedSession := func(tag, adapter string, params map[string]any) (int64, string, int64) {
		t.Helper()
		code := tag + suffix[:4]
		var sessID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO sessions (agent_id, code, role, session_key, adapter, wake_mode, pid, cwd)
			VALUES ($1, $2, $3, $4, $5, 'push', 4100, '/tmp')
			RETURNING id
		`, agentAID, code, "dev-"+tag, "sk-"+tag+"-"+suffix, adapter).Scan(&sessID); err != nil {
			t.Fatalf("insert session %s: %v", tag, err)
		}
		params["machine_id"] = machineID
		rawParams, err := json.Marshal(params)
		if err != nil {
			t.Fatalf("marshal params %s: %v", tag, err)
		}
		var actionID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO actions (
				type, target_session_id, requester_kind, requester_handle,
				depth, state, parameters, result, requested_at
			)
			VALUES ('agora/host.session.spawn', $1, 'human', 'owner', 1, 'done', $2::jsonb, $3::jsonb, $4)
			RETURNING id
		`, sessID, string(rawParams), fmt.Sprintf(`{"session_id": %d}`, sessID), now).Scan(&actionID); err != nil {
			t.Fatalf("insert spawn action %s: %v", tag, err)
		}
		return sessID, code, actionID
	}

	// 1. Escalation to max: asked (claude-opus-5-5, medium), applied (claude-opus-5-5, max).
	sessEscID, sessEscCode, actEscID := newLaunchedSession("esc", "claude-code", map[string]any{
		"tool":      "claude-code",
		"model":     "claude-opus-5-5",
		"reasoning": "medium",
		"level":     "advanced",
	})

	// 2. Delayed effort report: tick 1 reports model only, tick 2 reports mismatched effort.
	sessDelayedID, sessDelayedCode, actDelayedID := newLaunchedSession("dly", "claude-code", map[string]any{
		"tool":      "claude-code",
		"model":     "claude-opus-5-5",
		"reasoning": "medium",
		"level":     "advanced",
	})

	// 3. Equivalent model spelling (account prefix + case): zero drift.
	sessNormID, sessNormCode, _ := newLaunchedSession("nrm", "zcode", map[string]any{
		"tool":      "zcode",
		"model":     "account:zai-plan/GLM-5.4",
		"reasoning": "high",
		"level":     "standard",
	})

	// 4. Effort suffix in requested model matching separate applied effort: zero drift.
	sessSuffixID, sessSuffixCode, _ := newLaunchedSession("sfx", "gemini", map[string]any{
		"tool":  "gemini",
		"model": "gemini-4-neon-high",
		"level": "advanced",
	})

	clk := &p2aFakeClock{now: now}
	txMgr := postgres.NewTxManager(pool)
	orchRepo := postgres.NewOrchestrationRepo(pool)
	machRepo := postgres.NewMachineRepo(pool)
	sessRepo := postgres.NewSessionRepo(pool)
	incRepo := postgres.NewIncidentRepo(pool)
	incSvc := NewIncidentService(incRepo, clk, nil, nil)
	orchSvc := NewOrchestrationService(txMgr, orchRepo, machRepo, sessRepo, nil, nil, clk)
	orchSvc.SetIncidentService(incSvc)

	machActor := domain.Actor{
		Kind:        domain.ActorMachine,
		UserID:      userID,
		MachineID:   machineID,
		MachineName: "mach-" + suffix,
	}

	// Tick 1 across all sessions.
	if _, err := orchSvc.PutConnectorSessionMetrics(ctx, machActor, []ConnectorSessionMetricInput{
		{SessionID: sessEscID, Tool: "claude-code", Model: "claude-opus-5-5", Reasoning: "max"},
		{SessionID: sessDelayedID, Tool: "claude-code", Model: "claude-opus-5-5", Reasoning: ""},
		{SessionID: sessNormID, Tool: "zcode", Model: "glm-5.4", Reasoning: "high"},
		{SessionID: sessSuffixID, Tool: "gemini", Model: "gemini-4-neon", Reasoning: "high"},
		{SessionID: sessManualID, Tool: "claude-code", Model: "claude-opus-5-5", Reasoning: "max"},
	}); err != nil {
		t.Fatalf("PutConnectorSessionMetrics tick 1: %v", err)
	}

	// Delayed session has not reported effort yet -> zero incidents so far.
	delayedAfterTick1, err := incSvc.List(ctx, domain.IncidentFilter{
		Kind:        domain.IncidentKindConfigDrift,
		SessionCode: sessDelayedCode,
	})
	if err != nil {
		t.Fatalf("list delayed tick 1: %v", err)
	}
	if len(delayedAfterTick1) != 0 {
		t.Fatalf("expected 0 incidents before effort is reported, got %d", len(delayedAfterTick1))
	}

	// Tick 2: repeat on esc (must NOT duplicate), first effort on delayed (must record 1 warning).
	clk.Advance(15 * time.Second)
	if _, err := orchSvc.PutConnectorSessionMetrics(ctx, machActor, []ConnectorSessionMetricInput{
		{SessionID: sessEscID, Tool: "claude-code", Model: "claude-opus-5-5", Reasoning: "max"},
		{SessionID: sessDelayedID, Tool: "claude-code", Model: "claude-opus-5-5", Reasoning: "high"},
	}); err != nil {
		t.Fatalf("PutConnectorSessionMetrics tick 2: %v", err)
	}

	// Tick 3: repeat on both esc and delayed (still at most 1 incident per session).
	clk.Advance(15 * time.Second)
	if _, err := orchSvc.PutConnectorSessionMetrics(ctx, machActor, []ConnectorSessionMetricInput{
		{SessionID: sessEscID, Tool: "claude-code", Model: "claude-opus-5-5", Reasoning: "max"},
		{SessionID: sessDelayedID, Tool: "claude-code", Model: "claude-opus-5-5", Reasoning: "high"},
	}); err != nil {
		t.Fatalf("PutConnectorSessionMetrics tick 3: %v", err)
	}

	// Direct RecordOnceForSession retry on sessEscCode must also be a no-op.
	if _, inserted, err := incSvc.RecordOnceForSession(ctx, machActor, domain.ConnectorIncident{
		Kind:        domain.IncidentKindConfigDrift,
		Severity:    domain.IncidentSeverityCritical,
		SessionCode: sessEscCode,
		Tool:        "claude-code",
		Message:     "duplicate attempt",
	}); err != nil {
		t.Fatalf("RecordOnceForSession duplicate: %v", err)
	} else if inserted {
		t.Fatalf("expected duplicate RecordOnceForSession to return inserted=false")
	}

	// Assert esc session: exactly 1 critical incident with action_id and requested/applied details.
	escIncidents, err := incSvc.List(ctx, domain.IncidentFilter{
		Kind:        domain.IncidentKindConfigDrift,
		SessionCode: sessEscCode,
	})
	if err != nil {
		t.Fatalf("list esc incidents: %v", err)
	}
	if len(escIncidents) != 1 {
		t.Fatalf("esc incidents = %d, want 1", len(escIncidents))
	}
	if escIncidents[0].Severity != domain.IncidentSeverityCritical {
		t.Errorf("esc severity = %q, want %q", escIncidents[0].Severity, domain.IncidentSeverityCritical)
	}
	var escDetails struct {
		ActionID        int64  `json:"action_id"`
		RequestedModel  string `json:"requested_model"`
		AppliedModel    string `json:"applied_model"`
		RequestedEffort string `json:"requested_effort"`
		AppliedEffort   string `json:"applied_effort"`
	}
	if err := json.Unmarshal(escIncidents[0].Details, &escDetails); err != nil {
		t.Fatalf("unmarshal esc details: %v", err)
	}
	if escDetails.ActionID != actEscID || escDetails.RequestedEffort != "medium" || escDetails.AppliedEffort != "max" {
		t.Errorf("unexpected esc details: %+v (want action_id=%d, medium->max)", escDetails, actEscID)
	}

	// Assert delayed session: exactly 1 warning incident with action_id.
	delayedIncidents, err := incSvc.List(ctx, domain.IncidentFilter{
		Kind:        domain.IncidentKindConfigDrift,
		SessionCode: sessDelayedCode,
	})
	if err != nil {
		t.Fatalf("list delayed incidents: %v", err)
	}
	if len(delayedIncidents) != 1 {
		t.Fatalf("delayed incidents = %d, want 1", len(delayedIncidents))
	}
	if delayedIncidents[0].Severity != domain.IncidentSeverityWarning {
		t.Errorf("delayed severity = %q, want %q", delayedIncidents[0].Severity, domain.IncidentSeverityWarning)
	}
	var delayedDetails struct {
		ActionID int64 `json:"action_id"`
	}
	if err := json.Unmarshal(delayedIncidents[0].Details, &delayedDetails); err != nil {
		t.Fatalf("unmarshal delayed details: %v", err)
	}
	if delayedDetails.ActionID != actDelayedID {
		t.Errorf("delayed action_id = %d, want %d", delayedDetails.ActionID, actDelayedID)
	}

	// Assert zero incidents for normalized model, effort-suffix model, and manual session.
	for _, tc := range []struct {
		name string
		code string
	}{
		{"normalized model", sessNormCode},
		{"suffix model", sessSuffixCode},
	} {
		list, err := incSvc.List(ctx, domain.IncidentFilter{
			Kind:        domain.IncidentKindConfigDrift,
			SessionCode: tc.code,
		})
		if err != nil {
			t.Fatalf("list %s incidents: %v", tc.name, err)
		}
		if len(list) != 0 {
			t.Errorf("%s produced %d incidents, want 0", tc.name, len(list))
		}
	}

	var manualCount int
	if err := pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM connector_incidents
		WHERE kind = $1 AND session_code = (SELECT code FROM sessions WHERE id = $2)
	`, domain.IncidentKindConfigDrift, sessManualID).Scan(&manualCount); err != nil {
		t.Fatalf("count manual incidents: %v", err)
	}
	if manualCount != 0 {
		t.Errorf("manual session produced %d incidents, want 0", manualCount)
	}
}
