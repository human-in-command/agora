package httpapi

import (
	"encoding/json"
	"testing"
	"time"
)

// TestGroupDeckFileEvent pins how a new file folds into the previous file
// message: the window, the stamp the window counts from, the blocks it keeps, and
// the keys it leaves alone. The expected strings were produced by the inline
// code before it became groupDeckFileEvent.
func TestGroupDeckFileEvent(t *testing.T) {
	created := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name      string
		raw       string
		minutes   int
		want      string
		wantCount int
		wantOK    bool
	}{
		{"one_file", `{"par":"agent","qui":"A","titre":"T","document":5,"fil":20,"travail":true,"fichiers":1,"blocs":[10],"dernier":"2026-12-03T12:00:00Z"}`, 3, "{\"blocs\":[10,11],\"dernier\":\"2026-12-03T12:03:00Z\",\"document\":5,\"fichiers\":2,\"fil\":20,\"par\":\"humain\",\"qui\":\"Zed\",\"titre\":\"Titre\",\"travail\":true}", 2, true},
		{"unknown_key_kept", `{"extra":"keep","fichiers":2,"blocs":[10,11],"dernier":"2026-12-03T12:00:00.5Z"}`, 1, "{\"blocs\":[10,11,11],\"dernier\":\"2026-12-03T12:01:00Z\",\"document\":5,\"extra\":\"keep\",\"fichiers\":3,\"fil\":20,\"par\":\"humain\",\"qui\":\"Zed\",\"titre\":\"Titre\",\"travail\":true}", 3, true},
		{"too_late", `{"fichiers":1,"blocs":[10],"dernier":"2026-12-03T12:00:00Z"}`, 6, "", 0, false},
		{"at_window", `{"fichiers":1,"blocs":[10],"dernier":"2026-12-03T12:00:00Z"}`, 5, "{\"blocs\":[10,11],\"dernier\":\"2026-12-03T12:05:00Z\",\"document\":5,\"fichiers\":2,\"fil\":20,\"par\":\"humain\",\"qui\":\"Zed\",\"titre\":\"Titre\",\"travail\":true}", 2, true},
		{"no_last_uses_created", `{"fichiers":1,"blocs":[10]}`, 1, "{\"blocs\":[10,11],\"dernier\":\"2026-12-03T12:01:00Z\",\"document\":5,\"fichiers\":2,\"fil\":20,\"par\":\"humain\",\"qui\":\"Zed\",\"titre\":\"Titre\",\"travail\":true}", 2, true},
		{"bad_last_uses_created", `{"fichiers":1,"blocs":[10],"dernier":"nope"}`, 1, "{\"blocs\":[10,11],\"dernier\":\"2026-12-03T12:01:00Z\",\"document\":5,\"fichiers\":2,\"fil\":20,\"par\":\"humain\",\"qui\":\"Zed\",\"titre\":\"Titre\",\"travail\":true}", 2, true},
		{"last_in_future", `{"fichiers":1,"blocs":[10],"dernier":"2026-12-03T12:10:00Z"}`, 1, "", 0, false},
		{"no_count", `{"blocs":[10],"dernier":"2026-12-03T12:00:00Z"}`, 1, "", 0, false},
		{"zero_count", `{"fichiers":0,"blocs":[10]}`, 1, "", 0, false},
		{"odd_blocs", `{"fichiers":3,"blocs":[10,0,"x",-4,12.0],"dernier":"2026-12-03T12:00:00Z"}`, 1, "{\"blocs\":[10,12,11],\"dernier\":\"2026-12-03T12:01:00Z\",\"document\":5,\"fichiers\":4,\"fil\":20,\"par\":\"humain\",\"qui\":\"Zed\",\"titre\":\"Titre\",\"travail\":true}", 4, true},
		{"no_blocs", `{"fichiers":1}`, 1, "{\"blocs\":[11],\"dernier\":\"2026-12-03T12:01:00Z\",\"document\":5,\"fichiers\":2,\"fil\":20,\"par\":\"humain\",\"qui\":\"Zed\",\"titre\":\"Titre\",\"travail\":true}", 2, true},
		{"null", `null`, 1, "", 0, false},
		{"invalid", `{`, 1, "", 0, false},
		{"empty", ``, 1, "", 0, false},
	}
	for _, c := range cases {
		got, count, ok, err := groupDeckFileEvent([]byte(c.raw), created, created.Add(time.Duration(c.minutes)*time.Minute), deckFileGroupInput{
			by: "humain", whoName: "Zed", title: "Titre", deckID: 5, threadID: 20, blockID: 11,
		})
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if string(got) != c.want || count != c.wantCount || ok != c.wantOK {
			t.Errorf("%s: grouping changed\n got: %q %d %v\nwant: %q %d %v", c.name, got, count, ok, c.want, c.wantCount, c.wantOK)
		}
	}
}

// TestDeckFileEventJSONWireShape pins the event data of a first file message.
func TestDeckFileEventJSONWireShape(t *testing.T) {
	ev := deckFileEvent{Blocs: []int64{11}, Dernier: "2026-12-03T12:00:00Z", Document: 5, Fichiers: 1, Fil: 20, Par: "agent", Qui: "Zed", Titre: "Titre", Travail: true}
	raw, err := json.Marshal(ev)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"blocs":[11],"dernier":"2026-12-03T12:00:00Z","document":5,"fichiers":1,"fil":20,"par":"agent","qui":"Zed","titre":"Titre","travail":true}`
	if string(raw) != want {
		t.Errorf("event data changed\n got: %s\nwant: %s", raw, want)
	}
}
