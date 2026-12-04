package update

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A previous binary writes etat/maj.json with its keys, and reads it again
// after a rollback: both directions hold.
func TestStateFileOfPreviousVersions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "maj.json")
	former := `{"essai":"0.2.0","precedente":"0.1.9","depuis":"2026-10-01T10:00:00Z","prete":true,` +
		`"chutes":["2026-10-01T10:01:00Z"],"refusees":["0.1.8"],"demarrages":["2026-10-01T10:02:00Z"]}`
	if err := os.WriteFile(path, []byte(former), 0o600); err != nil {
		t.Fatal(err)
	}
	e := Read(path)
	if e.Trial != "0.2.0" || e.Previous != "0.1.9" || e.Since.IsZero() || !e.Ready || len(e.Crashes) != 1 ||
		!e.Refused("0.1.8") || len(e.Startups) != 1 {
		t.Fatalf("%+v", e)
	}
	b, err := encodeState(State{Trial: "0.3.0", Since: time.Date(2026, 10, 2, 0, 0, 0, 0, time.UTC),
		RefusedList: []string{"0.2.1"}})
	if err != nil {
		t.Fatal(err)
	}
	want := `{
  "depuis": "2026-10-02T00:00:00Z",
  "essai": "0.3.0",
  "refused": [
    "0.2.1"
  ],
  "refusees": [
    "0.2.1"
  ],
  "since": "2026-10-02T00:00:00Z",
  "trial": "0.3.0"
}`
	if string(b) != want {
		t.Errorf("%s", b)
	}
	// The key of now wins over the former one.
	if err := os.WriteFile(path, []byte(`{"trial":"new","essai":"old"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := Read(path).Trial; got != "new" {
		t.Errorf("%q", got)
	}
}
