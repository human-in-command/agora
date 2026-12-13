package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"agora/server/internal/adapters/postgres"
	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

type failingCreateHandoffRepo struct {
	*postgres.OrchestrationRepo
	err error
}

func (r *failingCreateHandoffRepo) CreateHandoff(ctx context.Context, h domain.Handoff) (domain.Handoff, error) {
	if r.err != nil {
		return domain.Handoff{}, r.err
	}
	return r.OrchestrationRepo.CreateHandoff(ctx, h)
}

func TestAutoHandoffEffectiveThresholdOnSmallWindowPostgres(t *testing.T) {
	pool := startAuditTestPostgres(t)
	ctx := context.Background()
	suffix := randomAuditSuffix(t)
	now := time.Now().UTC().Truncate(time.Second)

	userID, machineID, _, _, sessAID, _, _ := seedO4UserAndAgents(t, ctx, pool, suffix)
	if _, err := pool.Exec(ctx, `
		UPDATE users SET auto_successor = TRUE, auto_successor_threshold = 300000 WHERE id = $1
	`, userID); err != nil {
		t.Fatalf("configure auto_successor: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO actions (
			type, target_session_id, requester_kind, requester_handle,
			depth, state, parameters, result, requested_at
		)
		VALUES ('agora/host.session.spawn', $1, 'human', 'owner', 1, 'done', $2::jsonb, $3::jsonb, $4)
	`, sessAID, fmt.Sprintf(`{"machine_id": %d}`, machineID), fmt.Sprintf(`{"session_id": %d}`, sessAID), now); err != nil {
		t.Fatalf("insert spawn action: %v", err)
	}

	clk := &p2aFakeClock{now: now}
	txMgr := postgres.NewTxManager(pool)
	orchRepo := postgres.NewOrchestrationRepo(pool)
	machRepo := postgres.NewMachineRepo(pool)
	sessRepo := postgres.NewSessionRepo(pool)
	orchSvc := NewOrchestrationService(txMgr, orchRepo, machRepo, sessRepo, nil, nil, clk)
	orchSvc.SetEphemeralStore(postgres.NewEphemeralStore(pool, clk))

	machActor := domain.Actor{
		Kind:        domain.ActorMachine,
		UserID:      userID,
		MachineID:   machineID,
		MachineName: "mach-" + suffix,
	}

	// 200k window with 300k global threshold -> effective threshold is 160k (80%).
	window200k := 200000
	belowCap := 150000
	acksBelow, err := orchSvc.PutConnectorSessionMetrics(ctx, machActor, []ConnectorSessionMetricInput{
		{SessionID: sessAID, ContextUsed: &belowCap, ContextMax: &window200k, Nature: "fill", MetricState: "ok"},
	})
	if err != nil {
		t.Fatalf("PutConnectorSessionMetrics below cap: %v", err)
	}
	if len(acksBelow) != 1 || acksBelow[0].AutoHandoffTriggered {
		t.Fatalf("expected 150k/200k not to trigger auto-handoff, got %+v", acksBelow)
	}

	atCap := 160000
	acksAt, err := orchSvc.PutConnectorSessionMetrics(ctx, machActor, []ConnectorSessionMetricInput{
		{SessionID: sessAID, ContextUsed: &atCap, ContextMax: &window200k, Nature: "fill", MetricState: "ok"},
	})
	if err != nil {
		t.Fatalf("PutConnectorSessionMetrics at cap: %v", err)
	}
	if len(acksAt) != 1 || !acksAt[0].AutoHandoffTriggered {
		t.Fatalf("expected 160k/200k to trigger auto-handoff before saturation, got %+v", acksAt)
	}

	var trigThreshold int
	if err := pool.QueryRow(ctx, `
		SELECT COALESCE(trigger_threshold, 0)
		FROM handoffs
		WHERE session_id = $1 AND trigger_kind = 'auto'
		ORDER BY id DESC LIMIT 1
	`, sessAID).Scan(&trigThreshold); err != nil {
		t.Fatalf("read trigger_threshold: %v", err)
	}
	if trigThreshold != 160000 {
		t.Fatalf("trigger_threshold = %d, want 160000", trigThreshold)
	}
}

func TestAutoHandoffFailureLogsExplicitErrorPostgres(t *testing.T) {
	pool := startAuditTestPostgres(t)
	ctx := context.Background()
	suffix := randomAuditSuffix(t)
	now := time.Now().UTC().Truncate(time.Second)

	userID, machineID, _, _, sessAID, _, sessBID := seedO4UserAndAgents(t, ctx, pool, suffix)
	if _, err := pool.Exec(ctx, `
		UPDATE users SET auto_successor = TRUE, auto_successor_threshold = 200000 WHERE id = $1
	`, userID); err != nil {
		t.Fatalf("configure auto_successor: %v", err)
	}
	for _, sid := range []int64{sessAID, sessBID} {
		if _, err := pool.Exec(ctx, `
			INSERT INTO actions (
				type, target_session_id, requester_kind, requester_handle,
				depth, state, parameters, result, requested_at
			)
			VALUES ('agora/host.session.spawn', $1, 'human', 'owner', 1, 'done', $2::jsonb, $3::jsonb, $4)
		`, sid, fmt.Sprintf(`{"machine_id": %d}`, machineID), fmt.Sprintf(`{"session_id": %d}`, sid), now); err != nil {
			t.Fatalf("insert spawn action for session %d: %v", sid, err)
		}
	}

	clk := &p2aFakeClock{now: now}
	txMgr := postgres.NewTxManager(pool)
	baseOrchRepo := postgres.NewOrchestrationRepo(pool)
	failRepo := &failingCreateHandoffRepo{
		OrchestrationRepo: baseOrchRepo,
		err:               errors.New("simulated utf8 breadcrumb insert failure"),
	}
	machRepo := postgres.NewMachineRepo(pool)
	sessRepo := postgres.NewSessionRepo(pool)

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))

	orchSvc := NewOrchestrationService(txMgr, failRepo, machRepo, sessRepo, nil, nil, clk)
	orchSvc.SetEphemeralStore(postgres.NewEphemeralStore(pool, clk))
	orchSvc.SetLogger(logger)

	machActor := domain.Actor{
		Kind:        domain.ActorMachine,
		UserID:      userID,
		MachineID:   machineID,
		MachineName: "mach-" + suffix,
	}

	used := 250000
	window := 300000
	acks, err := orchSvc.PutConnectorSessionMetrics(ctx, machActor, []ConnectorSessionMetricInput{
		{SessionID: sessAID, ContextUsed: &used, ContextMax: &window, Nature: "fill", MetricState: "ok"},
	})
	if err != nil {
		t.Fatalf("PutConnectorSessionMetrics internal failure: %v", err)
	}
	if len(acks) != 1 || acks[0].AutoHandoffTriggered {
		t.Fatalf("expected AutoHandoffTriggered=false on CreateHandoff failure, got %+v", acks)
	}

	logged := logBuf.String()
	for _, want := range []string{
		`"level":"ERROR"`,
		`"msg":"automatic handoff failed"`,
		fmt.Sprintf(`"session_id":%d`, sessAID),
		"simulated utf8 breadcrumb insert failure",
	} {
		if !strings.Contains(logged, want) {
			t.Fatalf("expected log output to contain %q, got:\n%s", want, logged)
		}
	}

	// Domain refusals are also logged explicitly at WARN level with their refusal code.
	logBuf.Reset()
	failRepo.err = domain.Conflict(apiv3.CodeHandoffInProgress, "already in progress", "wait")
	acks2, err := orchSvc.PutConnectorSessionMetrics(ctx, machActor, []ConnectorSessionMetricInput{
		{SessionID: sessBID, ContextUsed: &used, ContextMax: &window, Nature: "fill", MetricState: "ok"},
	})
	if err != nil {
		t.Fatalf("PutConnectorSessionMetrics refusal: %v", err)
	}
	if len(acks2) != 1 || acks2[0].AutoHandoffTriggered {
		t.Fatalf("expected AutoHandoffTriggered=false on refusal, got %+v", acks2)
	}
	loggedRefusal := logBuf.String()
	for _, want := range []string{
		`"level":"WARN"`,
		`"msg":"automatic handoff refused"`,
		fmt.Sprintf(`"session_id":%d`, sessBID),
		string(apiv3.CodeHandoffInProgress),
	} {
		if !strings.Contains(loggedRefusal, want) {
			t.Fatalf("expected refusal log output to contain %q, got:\n%s", want, loggedRefusal)
		}
	}
}

func TestAutoHandoffBreakerCreatesVisibleIncidentPostgres(t *testing.T) {
	pool := startAuditTestPostgres(t)
	ctx := context.Background()
	suffix := randomAuditSuffix(t)
	now := time.Now().UTC().Truncate(time.Second)

	userID, _, _, agentAID, _, _, sessBID := seedO4UserAndAgents(t, ctx, pool, suffix)

	clk := &p2aFakeClock{now: now}
	orchRepo := postgres.NewOrchestrationRepo(pool)
	workerRepo := postgres.NewWorkerRepo(pool)
	incRepo := postgres.NewIncidentRepo(pool)

	var sessCode string
	if err := pool.QueryRow(ctx, `SELECT code FROM sessions WHERE id = $1`, sessBID).Scan(&sessCode); err != nil {
		t.Fatalf("read session code: %v", err)
	}

	due := now.Add(5 * time.Minute)
	for i := 1; i <= domain.AutoHandoffMaxAbandons; i++ {
		ha, err := orchRepo.CreateHandoff(ctx, domain.Handoff{
			SessionID:       sessBID,
			AgentID:         agentAID,
			State:           domain.HandoffStateNote,
			RequesterKind:   "human",
			RequesterHandle: "owner",
			OwnerUserID:     &userID,
			RequestedAt:     clk.Now(),
			DueAt:           &due,
			TriggerKind:     "auto",
		})
		if err != nil {
			t.Fatalf("CreateHandoff auto #%d: %v", i, err)
		}
		if ok, err := workerRepo.AbandonHandoff(ctx, ha.ID, "auto expired", clk.Now()); err != nil || !ok {
			t.Fatalf("AbandonHandoff auto #%d: ok=%v err=%v", i, ok, err)
		}
	}

	incidents, err := incRepo.ListIncidents(ctx, domain.IncidentFilter{
		OwnerUserID: &userID,
		Kind:        domain.IncidentKindAutoHandoffSuspended,
		SessionCode: sessCode,
	})
	if err != nil {
		t.Fatalf("ListIncidents: %v", err)
	}
	if len(incidents) != 1 {
		t.Fatalf("len(incidents) = %d, want 1 (%+v)", len(incidents), incidents)
	}

	inc := incidents[0]
	if inc.Severity != domain.IncidentSeverityError {
		t.Fatalf("incident severity = %q, want %q", inc.Severity, domain.IncidentSeverityError)
	}
	if inc.OwnerUserID == nil || *inc.OwnerUserID != userID {
		t.Fatalf("incident owner_user_id = %v, want %d", inc.OwnerUserID, userID)
	}

	var details struct {
		Reason        string                           `json:"reason"`
		SessionID     int64                            `json:"session_id"`
		SessionCode   string                           `json:"session_code"`
		AbandonedAuto int                              `json:"abandoned_auto"`
		Action        domain.AutoHandoffReenableAction `json:"action"`
	}
	if err := json.Unmarshal(inc.Details, &details); err != nil {
		t.Fatalf("unmarshal incident details: %v", err)
	}
	if details.Reason != domain.AutoHandoffBreakerIncidentReason {
		t.Fatalf("details.reason = %q, want %q", details.Reason, domain.AutoHandoffBreakerIncidentReason)
	}
	if details.SessionID != sessBID || details.SessionCode != sessCode || details.AbandonedAuto != domain.AutoHandoffMaxAbandons {
		t.Fatalf("unexpected incident details metadata: %+v", details)
	}
	wantPath := fmt.Sprintf("/api/v3/ui/sessions/%d/auto-handoff", sessBID)
	if details.Action.Kind != domain.AutoHandoffReenableActionKind ||
		details.Action.Method != "PUT" ||
		details.Action.Path != wantPath {
		t.Fatalf("unexpected re-enable action: %+v", details.Action)
	}
	if excl, ok := details.Action.Body["excluded"].(bool); !ok || excl {
		t.Fatalf("details.action.body.excluded = %#v, want false", details.Action.Body["excluded"])
	}

	// Abandoning another auto handoff while already excluded must not duplicate the incident.
	haExtra, err := orchRepo.CreateHandoff(ctx, domain.Handoff{
		SessionID:       sessBID,
		AgentID:         agentAID,
		State:           domain.HandoffStateNote,
		RequesterKind:   "human",
		RequesterHandle: "owner",
		OwnerUserID:     &userID,
		RequestedAt:     clk.Now(),
		DueAt:           &due,
		TriggerKind:     "auto",
	})
	if err != nil {
		t.Fatalf("CreateHandoff extra: %v", err)
	}
	if ok, err := workerRepo.AbandonHandoff(ctx, haExtra.ID, "auto expired again", clk.Now()); err != nil || !ok {
		t.Fatalf("AbandonHandoff extra: ok=%v err=%v", ok, err)
	}
	incidentsAfter, err := incRepo.ListIncidents(ctx, domain.IncidentFilter{
		OwnerUserID: &userID,
		Kind:        domain.IncidentKindAutoHandoffSuspended,
		SessionCode: sessCode,
	})
	if err != nil {
		t.Fatalf("ListIncidents after extra abandon: %v", err)
	}
	if len(incidentsAfter) != 1 {
		t.Fatalf("len(incidents) after already-excluded abandon = %d, want 1", len(incidentsAfter))
	}
}
