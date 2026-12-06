package httpapi

import (
	"testing"
	"time"
)

func TestConnectorAlive(t *testing.T) {
	now := time.Date(2026, 12, 6, 20, 0, 0, 0, time.UTC)

	fiveSecondsAgo := now.Add(-5 * time.Second)
	if !connectorAlive(&fiveSecondsAgo, now) {
		t.Fatalf("expected idle host with last_used_at 5s ago to be alive")
	}

	atBoundary := now.Add(-connectorPulseWindow)
	if !connectorAlive(&atBoundary, now) {
		t.Fatalf("expected host at exact pulse window boundary (%s) to be alive", connectorPulseWindow)
	}

	fiveMinutesAgo := now.Add(-5 * time.Minute)
	if connectorAlive(&fiveMinutesAgo, now) {
		t.Fatalf("expected host with last_used_at 5m ago to be offline")
	}

	if connectorAlive(nil, now) {
		t.Fatalf("expected host with nil last_used_at to be offline")
	}
}

func TestNewestTimeFoldsIdleHostLastUsedAt(t *testing.T) {
	now := time.Date(2026, 12, 6, 20, 0, 0, 0, time.UTC)
	staleMeasured := now.Add(-2 * time.Hour)
	freshToken := now.Add(-15 * time.Second)

	latest := newestTime(nil, &freshToken)
	latest = newestTime(latest, &staleMeasured)
	if !connectorAlive(latest, now) {
		t.Fatalf("expected idle host with stale installation measured_at and recent token last_used_at to be alive")
	}

	latestReverse := newestTime(nil, &staleMeasured)
	latestReverse = newestTime(latestReverse, &freshToken)
	if !connectorAlive(latestReverse, now) {
		t.Fatalf("expected newestTime to pick fresher token last_used_at regardless of order")
	}
}
