package httpapi_test

import (
	"encoding/json"
	"testing"
	"time"

	"agora/server/internal/adapters/httpapi"
)

// presenceJSON pins the exact wire shape of a user presence object: all four
// keys always present, the nullable ones as null.
func presenceJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal presence: %v", err)
	}
	return string(b)
}

func TestUserPresenceTrackerStates(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	tr := httpapi.NewUserPresenceTracker()

	if got := presenceJSON(t, tr.Snapshot(1, now, nil)); got != `{"state":"offline","last_seen_at":null,"since_s":null,"online":false}` {
		t.Fatalf("never seen = %s", got)
	}

	tr.Touch(1, now.Add(-90*time.Second))
	at := now.Add(-90 * time.Second).UTC().Format(time.RFC3339Nano)
	if got := presenceJSON(t, tr.Snapshot(1, now, nil)); got != `{"state":"online","last_seen_at":"`+at+`","since_s":90,"online":true}` {
		t.Fatalf("90s ago = %s", got)
	}
	if p := tr.Snapshot(1, now.Add(time.Minute), nil); func() bool {
		b, _ := json.Marshal(p)
		return string(b) != `{"state":"recent","last_seen_at":"`+at+`","since_s":150,"online":false}`
	}() {
		t.Fatalf("150s ago = %s", presenceJSON(t, p))
	}
	if got := presenceJSON(t, tr.Snapshot(1, now.Add(25*time.Hour), nil)); got != `{"state":"offline","last_seen_at":"`+at+`","since_s":90090,"online":false}` {
		t.Fatalf("25h ago = %s", got)
	}

	// A live stream keeps the user online whatever the age of the last request.
	tr.StreamOpened(2, now.Add(-3*time.Hour))
	streamAt := now.Add(-3 * time.Hour).UTC().Format(time.RFC3339Nano)
	if got := presenceJSON(t, tr.Snapshot(2, now, nil)); got != `{"state":"online","last_seen_at":"`+streamAt+`","since_s":10800,"online":true}` {
		t.Fatalf("open stream = %s", got)
	}
	tr.StreamClosed(2, now.Add(-time.Hour))
	closedAt := now.Add(-time.Hour).UTC().Format(time.RFC3339Nano)
	if got := presenceJSON(t, tr.Snapshot(2, now, nil)); got != `{"state":"recent","last_seen_at":"`+closedAt+`","since_s":3600,"online":false}` {
		t.Fatalf("closed stream = %s", got)
	}

	// A persisted fallback is used when it is newer than memory (after a restart).
	fb := now.Add(-time.Hour)
	fbAt := fb.UTC().Format(time.RFC3339Nano)
	if got := presenceJSON(t, tr.Snapshot(3, now, &fb)); got != `{"state":"recent","last_seen_at":"`+fbAt+`","since_s":3600,"online":false}` {
		t.Fatalf("fallback = %s", got)
	}
}
