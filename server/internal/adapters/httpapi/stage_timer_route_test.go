package httpapi

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"
)

func TestLogRouteIfSlowReportsStagesAndQueries(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, nil))

	_, timer := newStageTimer(context.Background())
	timer.counter.Count() // the counter exists; queries are counted by the pool tracer
	timer.mark("first")
	timer.mark("second")

	// Fast request: nothing logged.
	timer.logRouteIfSlow(logger, "GET /api/v3/test", 500*time.Millisecond)
	if buf.Len() != 0 {
		t.Fatalf("a fast request was logged: %s", buf.String())
	}

	// Slow request: one warn line with the route, each stage and its query count.
	timer.start = time.Now().Add(-2 * time.Second)
	timer.stages[0].dur = 900 * time.Millisecond
	timer.stages[0].queries = 7
	timer.logRouteIfSlow(logger, "GET /api/v3/test", 500*time.Millisecond)
	line := buf.String()
	for _, want := range []string{
		"level=WARN", "slow route", "route=\"GET /api/v3/test\"",
		"stage_first_ms=900", "stage_first_queries=7", "stage_second_queries=0",
		"slowest_stage=first", "db_round_trips=",
	} {
		if !strings.Contains(line, want) {
			t.Fatalf("log line misses %q:\n%s", want, line)
		}
	}
	if strings.Count(line, "slow route") != 1 {
		t.Fatalf("want one log line, got:\n%s", line)
	}
}

// The temporary per-route thresholds (agora#94) are 150 ms for for-you and /threads; a
// 200 ms request is logged, a 100 ms one is not.
func TestTemporaryRouteThresholdsForYouAndThreads(t *testing.T) {
	for name, threshold := range map[string]time.Duration{"for-you": forYouSlowThreshold, "threads": threadsSlowThreshold} {
		if threshold != 150*time.Millisecond {
			t.Fatalf("%s threshold = %v, want 150ms", name, threshold)
		}
		var buf bytes.Buffer
		logger := slog.New(slog.NewTextHandler(&buf, nil))
		_, timer := newStageTimer(context.Background())
		timer.start = time.Now().Add(-100 * time.Millisecond)
		timer.logRouteIfSlow(logger, name, threshold)
		if buf.Len() != 0 {
			t.Fatalf("%s: a 100 ms request was logged", name)
		}
		timer.start = time.Now().Add(-200 * time.Millisecond)
		timer.logRouteIfSlow(logger, name, threshold)
		if !strings.Contains(buf.String(), "slow route") {
			t.Fatalf("%s: a 200 ms request was not logged", name)
		}
	}
}
