package httpapi_test

import (
	"testing"
	"time"

	"agora/server/internal/adapters/httpapi"
)

func TestUserPresenceTrackerStates(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	tr := httpapi.NewUserPresenceTracker()

	if p := tr.Snapshot(1, now, nil); p["state"] != "offline" || p["last_seen_at"] != nil || p["online"] != false {
		t.Fatalf("never seen = %v", p)
	}

	tr.Touch(1, now.Add(-90*time.Second))
	if p := tr.Snapshot(1, now, nil); p["state"] != "online" || p["since_s"] != int64(90) || p["online"] != true {
		t.Fatalf("90s ago = %v", p)
	}
	if p := tr.Snapshot(1, now.Add(time.Minute), nil); p["state"] != "recent" || p["online"] != false {
		t.Fatalf("150s ago = %v", p)
	}
	if p := tr.Snapshot(1, now.Add(25*time.Hour), nil); p["state"] != "offline" || p["last_seen_at"] == nil {
		t.Fatalf("25h ago = %v", p)
	}

	// A live stream keeps the user online whatever the age of the last request.
	tr.StreamOpened(2, now.Add(-3*time.Hour))
	if p := tr.Snapshot(2, now, nil); p["state"] != "online" {
		t.Fatalf("open stream = %v", p)
	}
	tr.StreamClosed(2, now.Add(-time.Hour))
	if p := tr.Snapshot(2, now, nil); p["state"] != "recent" {
		t.Fatalf("closed stream = %v", p)
	}

	// A persisted fallback is used when it is newer than memory (after a restart).
	fb := now.Add(-time.Hour)
	if p := tr.Snapshot(3, now, &fb); p["state"] != "recent" || p["last_seen_at"] == nil {
		t.Fatalf("fallback = %v", p)
	}
}
