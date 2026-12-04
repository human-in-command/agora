package claude

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agora/connector/internal/contract"
)

// The isolation regime of the spawn is kept in the table of spawned
// conversations, and it is what the `--bg --resume` wake-up replays.
func TestIsolationKeptByTable(t *testing.T) {
	b, _, _ := bgBench(t)
	b.c.lmu.Lock()
	if r := b.c.byKey(bgKey); r == nil || r.Isolation != "aucune" {
		t.Errorf("lancée sans option : sur le dépôt (aucune), %+v", r)
	}
	b.c.lmu.Unlock()

	other := "11111111-2222-3333-4444-555555555555"
	b.c.recordLaunched("deadbeef", other, contract.Launch{Folder: t.TempDir(), Permission: "bypassPermissions",
		Name: "Isolée", Isolation: "worktree"}, "/x/claude")
	c2 := &Claude{stateDir: b.c.stateDir}
	c2.loadLaunched()
	if r := c2.byKey(other); r == nil || r.Isolation != "worktree" {
		t.Errorf("isolation non persistée : %+v", r)
	}
}

// An entry from before the option reads its regime back from the job state:
// without `--settings`, it was spawned under the former regime (worktree) and
// keeps it; with it, it is on the repository.
func TestIsolationRereadFromJob(t *testing.T) {
	for _, c := range []struct {
		flags string
		want  string
	}{
		{`"-n", "Vieille"`, "worktree"},
		{`"-n", "Neuve", "--settings", "{\"worktree\":{\"bgIsolation\":\"none\"}}"`, "aucune"},
	} {
		b, _, _ := bgBench(t)
		b.c.lmu.Lock()
		r := b.c.byKey(bgKey)
		r.Name, r.Isolation = "", ""
		b.c.lmu.Unlock()
		d := filepath.Join(b.c.root, "jobs", bgJob)
		os.MkdirAll(d, 0o700)
		os.WriteFile(filepath.Join(d, "state.json"), []byte(`{"name": "N", "respawnFlags": [`+c.flags+`]}`), 0o600)
		b.c.lmu.Lock()
		b.c.completeFromJob(r)
		got := r.Isolation
		b.c.lmu.Unlock()
		if got != c.want {
			t.Errorf("%s : isolation %q, attendu %q", strings.Fields(c.flags)[1], got, c.want)
		}
	}
}

// An entry from before the option (empty regime) wakes as before: no
// `--settings`, the session stays under the former regime.
func TestResumeInputWithoutMode(t *testing.T) {
	c := strings.Join(BgResumeCommand("/x/claude", bgKey, "default", "n", "", "", "", "msg"), " ")
	if strings.Contains(c, "--settings") {
		t.Errorf("entrée d'avant l'option : %s", c)
	}
}
