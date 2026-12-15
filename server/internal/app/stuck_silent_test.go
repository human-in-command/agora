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

type silentAlertLine struct {
	ThreadID  int64
	SessionID int64
	Body      string
}

// fakeSilentWorkerRepo extends the stuck fake with silent-candidate fixtures.
type fakeSilentWorkerRepo struct {
	fakeStuckWorkerRepo
	candidates  []ports.SilentSessionCandidate
	alertLines  []silentAlertLine
	alertErrors int
}

func (f *fakeSilentWorkerRepo) ListSilentUnansweredCandidates(_ context.Context, _ time.Time, _ time.Duration) ([]ports.SilentSessionCandidate, error) {
	return f.candidates, nil
}

func (f *fakeSilentWorkerRepo) PostSilentSessionAlertLine(_ context.Context, threadID, sessionID int64, body string, _ time.Time) (int64, error) {
	f.alertLines = append(f.alertLines, silentAlertLine{ThreadID: threadID, SessionID: sessionID, Body: body})
	return int64(len(f.alertLines)), nil
}

func silentCandidate(now time.Time) ports.SilentSessionCandidate {
	return ports.SilentSessionCandidate{
		SessionID:          301,
		AgentID:            21,
		Code:               "silen",
		AgentName:          "dev-agent",
		MachineName:        "workstation",
		Adapter:            "claude-code",
		AgentType:          "claude-code",
		MachineLastSeenAt:  now.Add(-2 * time.Minute),
		ThreadID:           55,
		UnansweredCount:    2,
		OldestUnansweredAt: now.Add(-45 * time.Minute),
	}
}

func newSilentDetector(t *testing.T, now time.Time, candidates []ports.SilentSessionCandidate, presences map[int64]ports.SessionPresence, incidentRepo *fakeStuckIncidentRepo) (*StuckSessionDetector, *fakeSilentWorkerRepo) {
	t.Helper()
	workerRepo := &fakeSilentWorkerRepo{
		fakeStuckWorkerRepo: fakeStuckWorkerRepo{
			sessions: []ports.WorkerActiveSession{{SessionID: 301, Code: "silen", AgentName: "dev-agent", MachineName: "workstation", Adapter: "claude-code", AgentType: "claude-code"}},
		},
		candidates: candidates,
	}
	detector := NewStuckSessionDetector(
		workerRepo,
		incidentRepo,
		&fakeStuckEphemeral{presences: presences},
		ports.NewFakeClock(now),
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		&fakeStuckMetrics{},
		StuckSessionConfig{},
	)
	return detector, workerRepo
}

func TestStuckDetectorSilentUnansweredAlertsOncePerEpisode(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 15, 16, 0, 0, 0, time.UTC)
	inTurnFalse := false
	incidentRepo := &fakeStuckIncidentRepo{}
	detector, workerRepo := newSilentDetector(t, now,
		[]ports.SilentSessionCandidate{silentCandidate(now)},
		map[int64]ports.SessionPresence{301: {InTurn: &inTurnFalse}},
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
	var details silentUnansweredDetails
	if err := json.Unmarshal(inc.Details, &details); err != nil {
		t.Fatalf("unmarshal details: %v", err)
	}
	if details.Reason != domain.StuckReasonSilentUnanswered || details.ThreadID != 55 || details.UnansweredCount != 2 {
		t.Fatalf("unexpected details: %+v", details)
	}
	if len(workerRepo.alertLines) != 1 {
		t.Fatalf("expected 1 thread alert line, got %d", len(workerRepo.alertLines))
	}
	line := workerRepo.alertLines[0]
	if line.ThreadID != 55 || line.SessionID != 301 || !strings.Contains(line.Body, "has not answered 2 messages") {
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

func TestStuckDetectorSilentUnansweredGuards(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 15, 16, 0, 0, 0, time.UTC)
	inTurn := true
	inTurnFalse := false

	cases := map[string]struct {
		candidate ports.SilentSessionCandidate
		presences map[int64]ports.SessionPresence
	}{
		"in turn": {
			candidate: silentCandidate(now),
			presences: map[int64]ports.SessionPresence{301: {InTurn: &inTurn}},
		},
		"delivery blocked": {
			candidate: func() ports.SilentSessionCandidate {
				c := silentCandidate(now)
				c.DeliveryBlocked = true
				return c
			}(),
			presences: map[int64]ports.SessionPresence{301: {InTurn: &inTurnFalse}},
		},
		"machine offline": {
			candidate: func() ports.SilentSessionCandidate {
				c := silentCandidate(now)
				c.MachineLastSeenAt = now.Add(-6 * time.Minute)
				return c
			}(),
			presences: map[int64]ports.SessionPresence{301: {InTurn: &inTurnFalse}},
		},
	}
	for name, tc := range cases {
		incidentRepo := &fakeStuckIncidentRepo{}
		detector, workerRepo := newSilentDetector(t, now, []ports.SilentSessionCandidate{tc.candidate}, tc.presences, incidentRepo)
		emitted, err := detector.Evaluate(context.Background())
		if err != nil {
			t.Fatalf("%s: Evaluate: %v", name, err)
		}
		if emitted != 0 || len(incidentRepo.inserted) != 0 || len(workerRepo.alertLines) != 0 {
			t.Errorf("%s: expected no alert, got emitted=%d incidents=%d lines=%d",
				name, emitted, len(incidentRepo.inserted), len(workerRepo.alertLines))
		}
	}

	// A missing ephemeral presence entry with a fresh DB heartbeat still
	// alerts: no presence only means the session is not busy in a turn.
	incidentRepo := &fakeStuckIncidentRepo{}
	detector, workerRepo := newSilentDetector(t, now,
		[]ports.SilentSessionCandidate{silentCandidate(now)},
		map[int64]ports.SessionPresence{}, incidentRepo)
	emitted, err := detector.Evaluate(context.Background())
	if err != nil {
		t.Fatalf("no-presence Evaluate: %v", err)
	}
	if emitted != 1 || len(incidentRepo.inserted) != 1 || len(workerRepo.alertLines) != 1 {
		t.Fatalf("no-presence: expected 1 alert + 1 line, got emitted=%d incidents=%d lines=%d",
			emitted, len(incidentRepo.inserted), len(workerRepo.alertLines))
	}
}
