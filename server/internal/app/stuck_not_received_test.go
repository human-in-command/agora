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

func newLagDetector(t *testing.T, now time.Time, candidates []ports.MessageNotReceivedCandidate, incidentRepo *fakeStuckIncidentRepo) (*StuckSessionDetector, *fakeNotReceivedWorkerRepo) {
	t.Helper()
	workerRepo := &fakeNotReceivedWorkerRepo{
		fakeStuckWorkerRepo: fakeStuckWorkerRepo{
			sessions: []ports.WorkerActiveSession{{SessionID: 301, Code: "laggy", AgentName: "dev-agent", MachineName: "workstation", Adapter: "claude-code", AgentType: "claude-code"}},
		},
		candidates: candidates,
	}
	detector := NewStuckSessionDetector(
		workerRepo,
		incidentRepo,
		&fakeStuckEphemeral{},
		ports.NewFakeClock(now),
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		&fakeStuckMetrics{},
		StuckSessionConfig{},
	)
	return detector, workerRepo
}

func TestStuckDetectorMessageNotReceivedAlertsOncePerEpisode(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 15, 16, 0, 0, 0, time.UTC)
	incidentRepo := &fakeStuckIncidentRepo{}
	detector, workerRepo := newLagDetector(t, now,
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
		detector, workerRepo := newLagDetector(t, now, []ports.MessageNotReceivedCandidate{candidate}, incidentRepo)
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
