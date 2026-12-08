package postgres_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"agora/server/internal/adapters/postgres"
	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

// TestConnectorBatchWritesMatchPerSessionWrites checks that a 50-session metrics
// and activity batch (one transaction, set-based statements) produces the same
// rows as the per-session statements, and that sessions that are not the calling
// machine's are refused and never written.
func TestConnectorBatchWritesMatchPerSessionWrites(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx := context.Background()
	if err := postgres.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	txMgr := postgres.NewTxManager(pool)
	authRepo := postgres.NewAuthRepo(pool)
	machineRepo := postgres.NewMachineRepo(pool)
	sessionRepo := postgres.NewSessionRepo(pool)
	msgRepo := postgres.NewMessagingRepo(pool)
	orchRepo := postgres.NewOrchestrationRepo(pool)
	bus := postgres.NewEventBus(pool)
	t.Cleanup(func() { _ = bus.Close() })

	now := time.Date(2026, 12, 8, 10, 0, 30, 0, time.UTC)
	clk := ports.NewFakeClock(now)
	msgSvc := app.NewMessagingService(txMgr, msgRepo, authRepo, bus, clk)
	orchSvc := app.NewOrchestrationService(txMgr, orchRepo, machineRepo, sessionRepo, msgSvc, bus, clk)

	owner, err := authRepo.CreateUser(ctx, domain.User{Login: "batch_owner", DisplayName: "Owner", Email: "owner@example.test", PlatformAdmin: true, State: "active"})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	other, err := authRepo.CreateUser(ctx, domain.User{Login: "batch_other", DisplayName: "Other", Email: "other@example.test", State: "active"})
	if err != nil {
		t.Fatalf("create other user: %v", err)
	}
	mach, err := machineRepo.CreateMachine(ctx, domain.Machine{OwnerUserID: owner.ID, Name: "batch-1", Kind: "machine", CreatedAt: now})
	if err != nil {
		t.Fatalf("create machine: %v", err)
	}
	foreignMach, err := machineRepo.CreateMachine(ctx, domain.Machine{OwnerUserID: other.ID, Name: "batch-2", Kind: "machine", CreatedAt: now})
	if err != nil {
		t.Fatalf("create foreign machine: %v", err)
	}
	actor := domain.Actor{Kind: domain.ActorMachine, UserID: owner.ID, MachineID: mach.ID, MachineName: mach.Name}

	// Session codes are 5 characters from an alphabet without 0 or 1.
	const codeAlphabet = "abcdefghjkmnpqrstuvwxyz"
	codeSeq := 0
	nextCode := func() string {
		codeSeq++
		var b [5]byte
		for k, v := 4, codeSeq; k >= 0; k, v = k-1, v/len(codeAlphabet) {
			b[k] = codeAlphabet[v%len(codeAlphabet)]
		}
		return string(b[:])
	}
	newSession := func(m domain.Machine, name string) int64 {
		t.Helper()
		agent, err := sessionRepo.GetOrCreateAgent(ctx, m.ID, "gemini", name, "agora", now)
		if err != nil {
			t.Fatalf("create agent %s: %v", name, err)
		}
		sess, err := sessionRepo.CreateSession(ctx, domain.Session{AgentID: agent.ID, Code: nextCode(), Adapter: "gemini", WakeMode: "poll", StartedAt: now})
		if err != nil {
			t.Fatalf("create session %s: %v", name, err)
		}
		return sess.ID
	}

	const n = 50
	batchIDs := make([]int64, n)
	controlIDs := make([]int64, n)
	for i := 0; i < n; i++ {
		batchIDs[i] = newSession(mach, fmt.Sprintf("b%03d", i))
		controlIDs[i] = newSession(mach, fmt.Sprintf("c%03d", i))
	}
	foreignID := newSession(foreignMach, "foreign")
	endedID := newSession(mach, "ended")
	if _, err := pool.Exec(ctx, `UPDATE sessions SET ended_at = $2, end_reason = 'detached' WHERE id = $1`, endedID, now); err != nil {
		t.Fatalf("end session: %v", err)
	}
	const unknownID = int64(9_000_000)

	inTurn := true
	input := func(i int, round int) app.ConnectorSessionMetricInput {
		in := app.ConnectorSessionMetricInput{Nature: []string{"fill", "cumul", "", "remplissage", "fill"}[i%5]}
		if round == 1 || i%3 != 0 {
			used, max := 1000*(i+1)+round, 200000
			in.ContextUsed, in.ContextMax = &used, &max
		}
		if i%2 == 0 {
			in.Model = fmt.Sprintf("model-%d", i%4)
			in.Reasoning = "high"
		}
		if i%5 == 0 {
			in.Version = "1.2.3"
			in.Present = map[string]any{"context": true}
			in.Missing = map[string]any{"tokens": "unsupported"}
		}
		if i%7 == 0 {
			in.MetricState, in.MetricReason = "failed", "transcript unreadable"
		}
		if i%4 == 0 {
			in.InTurn = &inTurn
		}
		return in
	}

	for round := 1; round <= 2; round++ {
		// Control: the same inputs through the per-session statement.
		measuredAt := now
		for i := 0; i < n; i++ {
			in := input(i, round)
			nature := map[string]string{"cumul": "cumulative", "remplissage": "fill"}[in.Nature]
			if nature == "" {
				nature = in.Nature
			}
			var caps []byte
			if len(in.Present) > 0 || len(in.Missing) > 0 {
				caps = []byte(`{"missing":{"tokens":"unsupported"},"present":{"context":true},"version":"1.2.3"}`)
			}
			if err := orchRepo.UpsertSessionMetrics(ctx, domain.SessionMetricRecord{
				SessionID: controlIDs[i], ContextUsed: in.ContextUsed, ContextMax: in.ContextMax,
				Nature: nature, MetricState: in.MetricState, MetricReason: in.MetricReason,
				MeasuredAt: &measuredAt, Model: in.Model, Reasoning: in.Reasoning, Capabilities: caps,
			}); err != nil {
				t.Fatalf("control upsert %d: %v", i, err)
			}
		}

		// Batch: 50 sessions plus a foreign, an ended and an unknown one.
		items := make([]app.ConnectorSessionMetricInput, 0, n+3)
		for i := 0; i < n; i++ {
			in := input(i, round)
			in.SessionID = batchIDs[i]
			items = append(items, in)
		}
		items = append(items,
			app.ConnectorSessionMetricInput{SessionID: foreignID, Model: "stolen"},
			app.ConnectorSessionMetricInput{SessionID: endedID, Model: "late"},
			app.ConnectorSessionMetricInput{SessionID: unknownID},
		)
		acks, err := orchSvc.PutConnectorSessionMetrics(ctx, actor, items)
		if err != nil {
			t.Fatalf("round %d: put metrics: %v", round, err)
		}
		if len(acks) != len(items) {
			t.Fatalf("round %d: %d acks for %d items", round, len(acks), len(items))
		}
		for i := 0; i < n; i++ {
			if !acks[i].Taken || acks[i].SessionID != batchIDs[i] {
				t.Fatalf("round %d: item %d not taken: %+v", round, i, acks[i])
			}
		}
		for i, want := range map[int]string{n: "foreign_machine", n + 1: "session_ended", n + 2: "unknown"} {
			if acks[i].Taken || acks[i].Code != want {
				t.Fatalf("round %d: ack %d = %+v, want refusal %q", round, i, acks[i], want)
			}
		}

		for i := 0; i < n; i++ {
			want := metricsRow(t, pool, controlIDs[i])
			got := metricsRow(t, pool, batchIDs[i])
			if want != got {
				t.Fatalf("round %d: session %d rows differ\n control: %s\n batch:   %s", round, i, want, got)
			}
		}
		for _, id := range []int64{foreignID, endedID} {
			var rows int
			if err := pool.QueryRow(ctx, `SELECT count(*) FROM session_metrics WHERE session_id = $1`, id).Scan(&rows); err != nil || rows != 0 {
				t.Fatalf("round %d: refused session %d has %d metric rows (err %v)", round, id, rows, err)
			}
			var model *string
			if err := pool.QueryRow(ctx, `SELECT model FROM sessions WHERE id = $1`, id).Scan(&model); err != nil || model != nil {
				t.Fatalf("round %d: refused session %d model = %v (err %v)", round, id, model, err)
			}
		}
	}

	// Activity: token totals and minute rows for a mixed batch.
	in1, out1, req1 := int64(500), int64(120), 4
	items := make([]app.ConnectorActivityInput, 0, n+1)
	for i := 0; i < n; i++ {
		it := app.ConnectorActivityInput{SessionID: batchIDs[i], State: "working"}
		if i%2 == 0 {
			a, b, r := in1+int64(i), out1, req1
			it.InputTokens, it.OutputTokens, it.Requests = &a, &b, &r
		}
		items = append(items, it)
	}
	items = append(items, app.ConnectorActivityInput{SessionID: foreignID, State: "working", InputTokens: &in1})
	acks, err := orchSvc.PutConnectorActivity(ctx, actor, items)
	if err != nil {
		t.Fatalf("put activity: %v", err)
	}
	if len(acks) != n+1 || acks[n].Taken || acks[n].Code != "foreign_machine" {
		t.Fatalf("activity acks: want foreign refusal last, got %+v", acks[n])
	}
	for i := 0; i < n; i++ {
		if !acks[i].Taken {
			t.Fatalf("activity item %d refused: %+v", i, acks[i])
		}
		var tokens *int64
		var requests *int
		if err := pool.QueryRow(ctx, `SELECT tokens_input, tokens_request_count FROM session_metrics WHERE session_id = $1`, batchIDs[i]).Scan(&tokens, &requests); err != nil {
			t.Fatalf("read tokens %d: %v", i, err)
		}
		if i%2 == 0 && (tokens == nil || *tokens != in1+int64(i) || requests == nil || *requests != req1) {
			t.Fatalf("session %d tokens = %v requests = %v", i, tokens, requests)
		}
		var minuteIn int64
		var minuteReq int
		err := pool.QueryRow(ctx, `SELECT COALESCE(sum(input_tokens), 0), COALESCE(sum(requests), 0) FROM activity_minutes WHERE session_id = $1`, batchIDs[i]).Scan(&minuteIn, &minuteReq)
		if err != nil {
			t.Fatalf("read minutes %d: %v", i, err)
		}
		wantIn, wantReq := int64(0), 0
		if i%2 == 0 {
			wantIn, wantReq = in1+int64(i), req1
		}
		if minuteIn != wantIn || minuteReq != wantReq {
			t.Fatalf("session %d minutes input=%d requests=%d, want %d/%d", i, minuteIn, minuteReq, wantIn, wantReq)
		}
	}
	var foreignMinutes int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM activity_minutes WHERE session_id = $1`, foreignID).Scan(&foreignMinutes); err != nil || foreignMinutes != 0 {
		t.Fatalf("foreign session has %d activity rows (err %v)", foreignMinutes, err)
	}
}

// metricsRow renders every written column of one session so two sessions can be compared.
func metricsRow(t *testing.T, pool *pgxpool.Pool, id int64) string {
	t.Helper()
	var row string
	err := pool.QueryRow(context.Background(), `
		SELECT COALESCE((to_jsonb(sm) - 'session_id')::text, 'no metrics') || ' | ' ||
		       COALESCE(s.model, '-') || ' | ' || COALESCE(s.reasoning, '-') || ' | ' ||
		       COALESCE(s.capabilities::text, '-') || ' | ' || COALESCE(s.last_seen_at::text, '-')
		FROM sessions s
		LEFT JOIN session_metrics sm ON sm.session_id = s.id
		WHERE s.id = $1
	`, id).Scan(&row)
	if err != nil {
		t.Fatalf("read metrics row %d: %v", id, err)
	}
	return row
}
