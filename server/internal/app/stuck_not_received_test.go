package app

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

type notReceivedAlertLine struct {
	ThreadID  int64
	SessionID int64
	Body      string
}

// fakeNotReceivedWorkerRepo extends the stuck fake with receipt-lag fixtures.
type fakeNotReceivedWorkerRepo struct {
	fakeStuckWorkerRepo
	candidates  []ports.MessageNotReceivedCandidate
	alertLines  []notReceivedAlertLine
	alertErrors int
}

func (f *fakeNotReceivedWorkerRepo) ListMessageNotReceivedCandidates(_ context.Context, _ time.Time, _ time.Duration) ([]ports.MessageNotReceivedCandidate, error) {
	return f.candidates, nil
}

func (f *fakeNotReceivedWorkerRepo) PostMessageNotReceivedAlertLine(_ context.Context, threadID, sessionID int64, body string, _ time.Time) (int64, error) {
	f.alertLines = append(f.alertLines, notReceivedAlertLine{ThreadID: threadID, SessionID: sessionID, Body: body})
	return int64(len(f.alertLines)), nil
}

func lagCandidate(now time.Time) ports.MessageNotReceivedCandidate {
	return ports.MessageNotReceivedCandidate{
		SessionID:        301,
		AgentID:          21,
		Code:             "laggy",
		AgentName:        "dev-agent",
		MachineName:      "workstation",
		Adapter:          "claude-code",
		AgentType:        "claude-code",
		LastSeenAt:       now.Add(-2 * time.Minute),
		ThreadID:         55,
		LaggingMessageID: 900,
		LaggingSince:     now.Add(-12 * time.Minute),
		ReceivedUpto:     899,
	}
}

func newLagDetector(t *testing.T, now time.Time, candidates []ports.MessageNotReceivedCandidate, incidentRepo *fakeStuckIncidentRepo) (*StuckSessionDetector, *fakeNotReceivedWorkerRepo, *fakeStuckEphemeral) {
	t.Helper()
	ephemeral := &fakeStuckEphemeral{}
	workerRepo := &fakeNotReceivedWorkerRepo{
		fakeStuckWorkerRepo: fakeStuckWorkerRepo{
			sessions: []ports.WorkerActiveSession{{SessionID: 301, Code: "laggy", AgentName: "dev-agent", MachineName: "workstation", Adapter: "claude-code", AgentType: "claude-code"}},
		},
		candidates: candidates,
	}
	detector := NewStuckSessionDetector(
		workerRepo,
		incidentRepo,
		ephemeral,
		ports.NewFakeClock(now),
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		&fakeStuckMetrics{},
		StuckSessionConfig{},
	)
	return detector, workerRepo, ephemeral
}

func TestStuckDetectorMessageNotReceivedAlertsOncePerEpisode(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 15, 16, 0, 0, 0, time.UTC)
	incidentRepo := &fakeStuckIncidentRepo{}
	detector, workerRepo, _ := newLagDetector(t, now,
		[]ports.MessageNotReceivedCandidate{lagCandidate(now)},
		incidentRepo,
	)

	emitted, err := detector.Evaluate(context.Background())
	if err != nil {
		t.Fatalf("Evaluate: %v", err)
	}
	if emitted != 1 {
		t.Fatalf("first Evaluate emitted %d alerts, want 1", emitted)
	}
	if len(incidentRepo.inserted) != 1 {
		t.Fatalf("expected 1 incident, got %d", len(incidentRepo.inserted))
	}
	inc := incidentRepo.inserted[0]
	if inc.Kind != domain.IncidentKindSessionStuck || inc.Severity != domain.IncidentSeverityCritical {
		t.Fatalf("unexpected incident kind/severity: %s/%s", inc.Kind, inc.Severity)
	}
	var details messageNotReceivedDetails
	if err := json.Unmarshal(inc.Details, &details); err != nil {
		t.Fatalf("unmarshal details: %v", err)
	}
	if details.Reason != domain.StuckReasonMessageNotReceived || details.ThreadID != 55 || details.LaggingMessageID != 900 {
		t.Fatalf("unexpected details: %+v", details)
	}
	if len(workerRepo.alertLines) != 1 {
		t.Fatalf("expected 1 thread alert line, got %d", len(workerRepo.alertLines))
	}
	line := workerRepo.alertLines[0]
	if line.ThreadID != 55 || line.SessionID != 301 || !strings.Contains(line.Body, "has not received message 900") {
		t.Fatalf("unexpected alert line: %+v", line)
	}

	// Second pass on the same episode: no new incident, no new thread line.
	emitted, err = detector.Evaluate(context.Background())
	if err != nil {
		t.Fatalf("second Evaluate: %v", err)
	}
	if emitted != 0 {
		t.Fatalf("second Evaluate emitted %d alerts, want 0", emitted)
	}
	if len(incidentRepo.inserted) != 1 || len(workerRepo.alertLines) != 1 {
		t.Fatalf("deduplication failed: incidents=%d lines=%d", len(incidentRepo.inserted), len(workerRepo.alertLines))
	}
}

func TestStuckDetectorMessageNotReceivedGuards(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 15, 16, 0, 0, 0, time.UTC)

	cases := map[string]ports.MessageNotReceivedCandidate{
		"machine offline": func() ports.MessageNotReceivedCandidate {
			c := lagCandidate(now)
			c.LastSeenAt = now.Add(-6 * time.Minute)
			return c
		}(),
		"lag too short": func() ports.MessageNotReceivedCandidate {
			c := lagCandidate(now)
			c.LaggingSince = now.Add(-2 * time.Minute)
			return c
		}(),
	}
	for name, candidate := range cases {
		incidentRepo := &fakeStuckIncidentRepo{}
		detector, workerRepo, _ := newLagDetector(t, now, []ports.MessageNotReceivedCandidate{candidate}, incidentRepo)
		emitted, err := detector.Evaluate(context.Background())
		if err != nil {
			t.Fatalf("%s: Evaluate: %v", name, err)
		}
		if emitted != 0 || len(incidentRepo.inserted) != 0 || len(workerRepo.alertLines) != 0 {
			t.Errorf("%s: expected no alert, got emitted=%d incidents=%d lines=%d",
				name, emitted, len(incidentRepo.inserted), len(workerRepo.alertLines))
		}
	}
}

func TestStuckDetectorMessageNotReceivedBusyAgentNeverAlerts(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 15, 16, 0, 0, 0, time.UTC)
	inTurn := boolPtr(true)
	incidentRepo := &fakeStuckIncidentRepo{}
	detector, workerRepo, ephemeral := newLagDetector(t, now,
		[]ports.MessageNotReceivedCandidate{lagCandidate(now)},
		incidentRepo,
	)
	ephemeral.presences = map[int64]ports.SessionPresence{
		301: {SessionID: 301, InTurn: inTurn, LastSeenAt: now.Add(-time.Minute)},
	}

	emitted, err := detector.Evaluate(context.Background())
	if err != nil {
		t.Fatalf("Evaluate: %v", err)
	}
	if emitted != 0 || len(incidentRepo.inserted) != 0 || len(workerRepo.alertLines) != 0 {
		t.Errorf("delivered · agent busy must never alert, got emitted=%d incidents=%d lines=%d",
			emitted, len(incidentRepo.inserted), len(workerRepo.alertLines))
	}
}

func TestStuckDetectorMessageNotReceivedDeliveredAtRest(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 15, 16, 0, 0, 0, time.UTC)
	// delivered 12 minutes ago, agent returned to rest 6 minutes ago:
	// the count runs from the return to rest => 6 min > 5 min -> alert.
	lastBusyAt := now.Add(-6 * time.Minute)
	incidentRepo := &fakeStuckIncidentRepo{}
	detector, workerRepo, ephemeral := newLagDetector(t, now,
		[]ports.MessageNotReceivedCandidate{lagCandidate(now)},
		incidentRepo,
	)
	ephemeral.presences = map[int64]ports.SessionPresence{
		301: {SessionID: 301, LastSeenAt: now.Add(-time.Minute), LastBusyAt: &lastBusyAt},
	}

	emitted, err := detector.Evaluate(context.Background())
	if err != nil {
		t.Fatalf("Evaluate: %v", err)
	}
	if emitted != 1 || len(incidentRepo.inserted) != 1 || len(workerRepo.alertLines) != 1 {
		t.Errorf("delivered + agent at rest for 6 min should alert, got emitted=%d incidents=%d lines=%d",
			emitted, len(incidentRepo.inserted), len(workerRepo.alertLines))
	}
}

func TestStuckDetectorMessageNotReceivedWaitingMessage(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 15, 16, 0, 0, 0, time.UTC)
	// waiting (never delivered to the connector: InboxMsgCursor behind the
	// message), alerts after 5 min even if the agent is busy.
	c := lagCandidate(now)
	c.InboxMsgCursor = c.LaggingMessageID // never delivered
	incidentRepo := &fakeStuckIncidentRepo{}
	detector, _, ephemeral := newLagDetector(t, now,
		[]ports.MessageNotReceivedCandidate{c},
		incidentRepo,
	)
	ephemeral.presences = map[int64]ports.SessionPresence{
		301: {SessionID: 301, InTurn: boolPtr(true), LastSeenAt: now.Add(-time.Minute)},
	}

	emitted, err := detector.Evaluate(context.Background())
	if err != nil {
		t.Fatalf("Evaluate: %v", err)
	}
	if emitted != 1 || len(incidentRepo.inserted) != 1 {
		t.Errorf("waiting for 12 min should alert, got emitted=%d incidents=%d",
			emitted, len(incidentRepo.inserted))
	}
}
