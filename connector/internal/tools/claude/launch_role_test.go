package claude

// A `claude --bg` session is born from a spare of the Claude Code daemon and
// inherits the daemon's environment, not that of its spawn (measured on CLI
// 2.1.295: AGORA_ROLE=devops, that of the first spawn, and neither the role nor
// the AGORA_OFF of the spawn). The role of a conversation spawned by Agora
// therefore comes from the connector's table, matched by the key; the AGORA_ROLE
// of a session served by the daemon is never its own.

import (
	"strings"
	"testing"

	"agora/connector/internal/contract"
)

// The environment of a `claude --bg` carries no role: neither that of the
// spawn, nor an AGORA_ROLE of the connector or the configuration — a daemon born
// from this spawn stays neutral.
func TestBgLaunchEnvWithoutRole(t *testing.T) {
	env := BgLaunchEnv([]string{"PATH=/bin", "AGORA_ROLE=devops", "CLAUDECODE=1", "AGORA_OFF=1", "HOME=/h"},
		map[string]string{"X": "y", "AGORA_ROLE": "conf"})
	if strings.Join(env, " ") != "PATH=/bin HOME=/h X=y" {
		t.Errorf("%v", env)
	}
	// Negative proof: the spawn outside the daemon (the -p turn) keeps its role in
	// the environment, as before.
	if e := LaunchEnv([]string{"PATH=/bin"}, nil, "relais"); strings.Join(e, " ") != "PATH=/bin AGORA_ROLE=relais" {
		t.Errorf("%v", e)
	}
}

// Served by the daemon: the session is a spare (`claude bg-spare`), or its
// parent is the daemon's terminal host (`claude bg-pty-host`) or the daemon
// itself. A terminal `claude`, or one started from a background session (its
// parent is a shell), is not.
func TestServedByDaemon(t *testing.T) {
	yes := [][2][]string{
		{{"claude", "bg-spare", "--bg-spare", "/tmp/cc-daemon-1000/x/spare/a.claim.sock"},
			{"claude", "bg-pty-host", "--bg-pty-host", "/tmp/a.pty.sock", "200", "50", "--", "/x/claude"}},
		{{"/home/u/.local/bin/claude", "--resume", "k"}, {"claude", "bg-pty-host", "--bg-pty-host", "s"}},
		{{"claude"}, {"/home/u/.local/bin/claude", "daemon", "run", "--json-path", "/d.json"}},
		// The real lines (/proc/<pid>/cmdline, CLI 2.1.295, measured): the spare and
		// the terminal host rewrite their title, the first word carries "claude" AND the
		// subcommand.
		{{"claude bg-spare", "--bg-spare", "/tmp/cc-daemon-1000/fbfa25f3/spare/08ac65ce.claim.sock"},
			{"claude bg-pty-host", "--bg-pty-host", "/tmp/cc-daemon-1000/fbfa25f3/spare/08ac65ce.pty.sock", "200", "50",
				"--", "/home/alice/.local/share/claude/versions/2.1.295", "--bg-spare", "/tmp/s.claim.sock"}},
		{{"/home/u/.local/share/claude/versions/2.1.295", "--resume", "k"}, {"claude bg-pty-host", "--bg-pty-host", "s"}},
	}
	for _, c := range yes {
		if !ServedByDaemon(c[0], c[1]) {
			t.Errorf("non reconnue : %v / %v", c[0], c[1])
		}
	}
	no := [][2][]string{
		{{"claude", "--permission-mode", "plan"}, {"/bin/bash"}},
		{{"claude"}, {"bash", "-c", "claude bg-spare"}},
		{{"bash -c claude bg-spare"}, {"vim claude bg-pty-host"}},
		{{"claude bg-sparex"}, {"claude rc"}},
		{{"claude", "rc", "--spawn=same-dir"}, {"/usr/lib/systemd/systemd", "--user"}},
		{nil, nil},
	}
	for _, c := range no {
		if ServedByDaemon(c[0], c[1]) {
			t.Errorf("reconnue à tort : %v / %v", c[0], c[1])
		}
	}
}

// The declared role: that of the spawn when the table knows one; otherwise
// nothing for a session served by the daemon; otherwise that of the signal.
func TestSessionRole(t *testing.T) {
	cases := []struct {
		signal, launching string
		daemon            bool
		expected          string
	}{
		{"devops", "Lien — retrait", true, "Lien — retrait"},
		{"devops", "", true, ""},
		{"relecteur", "", false, "relecteur"},
		{"autre", "relecteur", false, "relecteur"},
		{"", "", false, ""},
	}
	for _, x := range cases {
		if r := SessionRole(x.signal, x.launching, x.daemon); r != x.expected {
			t.Errorf("%+v : %q", x, r)
		}
	}
}

// ancestryMachine: the command lines and parents of a few simulated
// processes.
type ancestryMachine struct {
	simulatedMachine
	argv    map[int][]string
	parents map[int]int
}

func (m *ancestryMachine) CommandLine(pid int) ([]string, error) { return m.argv[pid], nil }
func (m *ancestryMachine) Parent(pid int) (int, error)           { return m.parents[pid], nil }

func ancestryBench(t *testing.T) (*Claude, *ancestryMachine) {
	b := newBench(t)
	m := &ancestryMachine{simulatedMachine: simulatedMachine{liveOnes: map[int]bool{}},
		argv: map[int][]string{
			10: {"claude", "bg-spare", "--bg-spare", "s"}, 9: {"claude", "bg-pty-host", "--bg-pty-host", "s"},
			20: {"claude"}, 19: {"/bin/bash"},
		},
		parents: map[int]int{10: 9, 20: 19}}
	b.c.machine = m
	return b.c, m
}

// FixSignal: a conversation spawned by Agora, served by the daemon, takes
// the role of its spawn (matched by the key), whatever the inherited environment
// says; a daemon session unknown to the table has no role; a terminal session
// keeps its own.
func TestFixSignal(t *testing.T) {
	c, _ := ancestryBench(t)
	c.recordLaunched("abcd1234", "abcd1234-0000-0000-0000-000000000000",
		contract.Launch{Folder: "/d", Name: "n", Role: "Lien — retrait", Permission: "bypassPermissions"}, "claude")
	launched := c.FixSignal(contract.Signal{Tool: "claude-code", Key: "abcd1234-0000-0000-0000-000000000000",
		PID: 10, WithPID: true, Role: "devops"})
	if launched.Role != "Lien — retrait" {
		t.Errorf("lancée : %q", launched.Role)
	}
	unknownOne := c.FixSignal(contract.Signal{Tool: "claude-code", Key: "ffff0000-0000-0000-0000-000000000000",
		PID: 10, WithPID: true, Role: "devops"})
	if unknownOne.Role != "" {
		t.Errorf("démon, hors table : %q", unknownOne.Role)
	}
	terminal := c.FixSignal(contract.Signal{Tool: "claude-code", Key: "eeee0000-0000-0000-0000-000000000000",
		PID: 20, WithPID: true, Role: "relecteur"})
	if terminal.Role != "relecteur" {
		t.Errorf("terminal : %q", terminal.Role)
	}
	// The rest of the signal does not move.
	if launched.Key != "abcd1234-0000-0000-0000-000000000000" || launched.PID != 10 {
		t.Errorf("%+v", launched)
	}
}

// An entry linked by a hook shim before this change carries the role inherited
// from the daemon ("devops"): it is not authoritative — only a conversation
// spawned by Agora (a `--bg` job) has a spawn role.
func TestLinkedBeforeThisBatchNotAuthoritative(t *testing.T) {
	c, _ := ancestryBench(t)
	key := "bbbb0000-0000-0000-0000-000000000000"
	c.launchedList["claude-1-1"] = &launchedConversation{Job: "claude-1-1", Key: key, Role: "devops"}
	if r := c.FixSignal(contract.Signal{Key: key, PID: 10, WithPID: true, Role: "devops"}).Role; r != "" {
		t.Errorf("démon : %q", r)
	}
	if r := c.FixSignal(contract.Signal{Key: key, PID: 20, WithPID: true, Role: "relecteur"}).Role; r != "relecteur" {
		t.Errorf("terminal : %q", r)
	}
}

// the repository of a conversation spawned by Agora comes from its table, like
// the role — the AGORA_REPO of a daemon session is the daemon's. Without a spawn
// repository (a --dossier): the directory's git repository if there is one
// (returned empty: the hook shim deduces it), otherwise "aucun".
func TestSessionRepository(t *testing.T) {
	cases := []struct {
		signal, launching              string
		launched, daemon, inRepository bool
		expected                       string
	}{
		{"devops", "sentinel-control", true, true, true, "sentinel-control"}, // the spawn wins
		{"devops", "sentinel-control", true, true, false, "sentinel-control"},
		{"devops", "", true, true, false, "aucun"}, // directory without git: the daemon's repository is ignored
		{"devops", "", true, true, true, ""},       // directory in a repository: the hook shim deduces it
		{"", "", true, true, false, "aucun"},       // the reported case: a spawn action with depot null
		{"mien", "", true, false, false, "mien"},   // outside the daemon, the environment is authoritative
		{"", "", true, false, false, "aucun"},
		{"devops", "", false, false, false, "devops"}, // not spawned by Agora, outside the daemon: unchanged
		{"", "", false, false, false, ""},             // negative proof: a terminal outside a repository without AGORA_REPO stays undeclared
		{"", "", false, false, true, ""},
		// Race seen in acceptance testing: the hook shim speaks before Start knows the
		// key — served by the daemon, absent from the table.
		{"devops", "", false, true, false, "aucun"}, // the daemon's AGORA_REPO is ignored, outside a git repository
		{"", "", false, true, false, "aucun"},
		{"devops", "", false, true, true, ""}, // in a git repository: the hook shim deduces it
	}
	for _, x := range cases {
		got := SessionRepository(x.signal, x.launching, x.launched, x.daemon, func() bool { return x.inRepository })
		if got != x.expected {
			t.Errorf("%+v : %q", x, got)
		}
	}
}

// FixSignal sets the spawn repository (or "aucun") on the signal of a
// spawned conversation, without touching a terminal session.
func TestFixSignalRepository(t *testing.T) {
	c, _ := ancestryBench(t)
	c.gitRoot = func(cwd string) string {
		if cwd == "/dans/un/depot" {
			return "/dans/un/depot"
		}
		return ""
	}
	keyA, keyB, keyC := "a1a1a1a1-0000-0000-0000-000000000000", "b2b2b2b2-0000-0000-0000-000000000000",
		"c3c3c3c3-0000-0000-0000-000000000000"
	c.recordLaunched("a1a1a1a1", keyA, contract.Launch{Folder: "/d", Role: "r", Repository: "mon-depot"}, "claude")
	c.recordLaunched("b2b2b2b2", keyB, contract.Launch{Folder: "/sans/git", Role: "r"}, "claude")
	if d := c.FixSignal(contract.Signal{Key: keyA, PID: 10, WithPID: true, Repository: "devops", Cwd: "/d"}).Repository; d != "mon-depot" {
		t.Errorf("dépôt du lancement : %q", d)
	}
	if d := c.FixSignal(contract.Signal{Key: keyB, PID: 10, WithPID: true, Repository: "devops", Cwd: "/sans/git"}).Repository; d != "aucun" {
		t.Errorf("dossier sans dépôt : %q", d)
	}
	// Negative proof: the same spawn in a git repository does not receive "aucun"
	// (the hook shim takes the name of the root).
	c.recordLaunched("d4d4d4d4", "d4d4d4d4-0000-0000-0000-000000000000", contract.Launch{Folder: "/dans/un/depot", Role: "r"}, "claude")
	if d := c.FixSignal(contract.Signal{Key: "d4d4d4d4-0000-0000-0000-000000000000", PID: 10, WithPID: true, Repository: "devops", Cwd: "/dans/un/depot"}).Repository; d != "" {
		t.Errorf("dossier dans un dépôt : %q", d)
	}
	// Race: served by the daemon but absent from the table (the hook shim spoke
	// before Start) — outside a git repository, "aucun".
	if d := c.FixSignal(contract.Signal{Key: "f6f6f6f6-0000-0000-0000-000000000000", PID: 10, WithPID: true, Repository: "devops", Cwd: "/sans/git"}).Repository; d != "aucun" {
		t.Errorf("démon, hors table, hors dépôt : %q", d)
	}
	if d := c.FixSignal(contract.Signal{Key: "f6f6f6f6-0000-0000-0000-000000000000", PID: 10, WithPID: true, Repository: "devops", Cwd: "/dans/un/depot"}).Repository; d != "" {
		t.Errorf("démon, hors table, dans un dépôt : %q", d)
	}
	// Negative proof: a terminal (outside the table) does not change.
	if d := c.FixSignal(contract.Signal{Key: keyC, PID: 20, WithPID: true, Repository: "", Cwd: "/sans/git"}).Repository; d != "" {
		t.Errorf("terminal : %q", d)
	}
	if d := c.FixSignal(contract.Signal{Key: keyC, PID: 20, WithPID: true, Repository: "perso", Cwd: "/x"}).Repository; d != "perso" {
		t.Errorf("terminal avec AGORA_REPO : %q", d)
	}
}

// The table keeps the spawn repository.
func TestRecordLaunchedKeepsRepository(t *testing.T) {
	c, _ := ancestryBench(t)
	key := "e5e5e5e5-0000-0000-0000-000000000000"
	c.recordLaunched("e5e5e5e5", key, contract.Launch{Folder: "/d", Repository: "x"}, "claude")
	if r := c.launchedByKey(key); r == nil || r.Repository != "x" {
		t.Fatalf("%+v", r)
	}
}

// Acceptance test (a real spawn job): the hook shim speaks before Start knows
// the key, from a spare of the daemon whose command line is that of /proc
// (rewritten title). Served by the daemon, outside the table, in a directory
// without a git repository: declared "aucun", without the daemon's role.
func TestFixSignalReservedTitleRewritten(t *testing.T) {
	c, m := ancestryBench(t)
	c.gitRoot = func(string) string { return "" }
	m.argv[30] = []string{"claude bg-spare", "--bg-spare", "/tmp/cc-daemon-1000/fbfa25f3/spare/08ac65ce.claim.sock"}
	m.argv[29] = []string{"claude bg-pty-host", "--bg-pty-host", "/tmp/cc-daemon-1000/fbfa25f3/spare/08ac65ce.pty.sock",
		"200", "50", "--", "/home/alice/.local/share/claude/versions/2.1.295", "--bg-spare", "/tmp/s.claim.sock"}
	m.parents[30] = 29
	sig := c.FixSignal(contract.Signal{Tool: "claude-code", Key: "7852c8aa-fbd0-4958-8cf6-23fcd5b18124",
		PID: 30, WithPID: true, Role: "devops", Cwd: "/home/alice/projects/recette-509"})
	if sig.Repository != "aucun" || sig.Role != "" {
		t.Errorf("réserve du démon, hors table, hors dépôt : dépôt %q, rôle %q", sig.Repository, sig.Role)
	}
	// Negative proof: a terminal in the same directory, without AGORA_REPO, stays
	// undeclared (empty repository) and keeps its role.
	sig = c.FixSignal(contract.Signal{Tool: "claude-code", Key: "eeee0000-0000-0000-0000-000000000000",
		PID: 20, WithPID: true, Role: "relecteur", Cwd: "/home/alice/projects/recette-509"})
	if sig.Repository != "" || sig.Role != "relecteur" {
		t.Errorf("terminal : dépôt %q, rôle %q", sig.Repository, sig.Role)
	}
}
