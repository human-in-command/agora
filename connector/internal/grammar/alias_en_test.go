package grammar

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestEnglishAliasesPointToExistingCommands(t *testing.T) {
	g, err := Embedded()
	if err != nil {
		t.Fatalf("Embedded: %v", err)
	}
	for en, fr := range EnglishAliases {
		if g.Command(fr) == nil {
			t.Errorf("alias %q -> %q points to no command", en, fr)
		}
		if g.Command(en) == nil {
			t.Errorf("Command(%q) must resolve to %q", en, fr)
		}
	}
	for former, current := range FormerNames {
		if g.Command(current) == nil {
			t.Errorf("former name %q -> %q points to no command", former, current)
		}
		if g.Command(former) == nil {
			t.Errorf("Command(%q) must resolve to %q", former, current)
		}
	}
}

func TestParseEnglishAliases(t *testing.T) {
	g, err := Embedded()
	if err != nil {
		t.Fatalf("Embedded: %v", err)
	}
	cases := []struct {
		argv []string
		want string
	}{
		{[]string{"threads"}, "threads"},
		{[]string{"read", "42"}, "read"},
		{[]string{"write", "42"}, "write"},
		{[]string{"send", "42"}, "write"},
		{[]string{"ask", "42", "--to", "clara@agora"}, "ask"},
		{[]string{"status", "12", "in_progress"}, "status"},
		{[]string{"pulse"}, "pulse"},
		{[]string{"me"}, "whoami"},
		{[]string{"help", "write"}, "help"},
		{[]string{"projects"}, "projects"},
		{[]string{"projets", "show", "perso/agora"}, "projects"},
		{[]string{"repos", "show", "perso/agora"}, "projects"},
		{[]string{"repositories", "show", "perso/agora"}, "projects"},
		{[]string{"depots", "voir", "perso/agora"}, "projects"},
	}
	for _, c := range cases {
		req, err := g.Parse(c.argv)
		if err != nil {
			t.Errorf("Parse(%v): unexpected error %v", c.argv, err)
			continue
		}
		if req.Command != c.want {
			t.Errorf("Parse(%v) = %q, expected %q", c.argv, req.Command, c.want)
		}
	}
	if !g.Writing("write", []string{"write", "42"}) {
		t.Error("Writing(write) must be true")
	}
	if g.Writing("read", []string{"read", "42"}) {
		t.Error("Writing(read) must be false")
	}
}

// The help is in English by default, with nothing to switch it: the synopsis
// shows the English names under any of a command's names, the labels are the
// English ones, no line tells about aliases.
func TestHelpIsEnglishByDefault(t *testing.T) {
	g := testGrammar(t)
	general, err := g.Help("")
	if err != nil {
		t.Fatalf("Help(\"\"): %v", err)
	}
	if !strings.HasPrefix(general, GettingStarted+"\n") || !strings.Contains(general, "\n"+TopicsLabel+"\n") {
		t.Errorf("the general help does not open in English:\n%s", general[:min(200, len(general))])
	}
	for _, name := range []string{"write", "ecrire", "send"} {
		detail, err := g.Help(name)
		if err != nil {
			t.Fatalf("Help(%q): %v", name, err)
		}
		if !strings.HasPrefix(detail, "agora write <thread> ") || strings.Contains(detail, "alias") {
			t.Errorf("help %q is unexpected:\n%s", name, detail)
		}
	}
	// The labels the binary prints itself, at the start of their line: the
	// texts of the grammar may still hold French words.
	frenchLabel := func(help string) string {
		for _, line := range strings.Split(help, "\n") {
			for _, start := range []string{"  Voir : ", "  ex. ", "Qui peut s'en servir : ", "Pour commencer :", "Sujets :"} {
				if strings.HasPrefix(line, start) {
					return line
				}
			}
		}
		return ""
	}
	if line := frenchLabel(general); line != "" {
		t.Errorf("a French label remains in the general help: %q", line)
	}
	for _, name := range []string{"write", "deposit", "spawn", "effort", "close"} {
		detail, err := g.Help(name)
		if err != nil {
			t.Fatalf("Help(%q): %v", name, err)
		}
		if line := frenchLabel(detail); line != "" {
			t.Errorf("help %q keeps a French label: %q", name, line)
		}
		for _, former := range []string{" sur l'entrée standard (obligatoire).", " sur l'entrée standard (facultatif)."} {
			if strings.Contains(detail, g.Command(name).NameText+former) {
				t.Errorf("help %q keeps a French label (%q):\n%s", name, former, detail)
			}
		}
	}
}

// A call typed in French is answered in English: the unknown command is
// quoted the English way, the suggestions are the English names (the French
// ones only when the call itself is French), the known options are the
// English flags.
func TestUsageLinesAreEnglish(t *testing.T) {
	g := testGrammar(t)
	for _, c := range []struct {
		argv []string
		want string
	}{
		{[]string{"xyz"}, `usage: unknown command "xyz" → agora help`},
		{[]string{"de"}, `usage: unknown command "de" (did you mean: delete, decisions, decide, deposit?) → agora help`},
		{[]string{"ecri"}, `usage: unknown command "ecri" (did you mean: ecrire?) → agora help`},
		{[]string{"read", "1", "--nouveaux", "--brol"},
			`usage: unknown option --brol for "read" (known: --json --new --session --since -n) → agora help read`},
		{[]string{"statut", "12", "nope"},
			"usage: <state>: 'nope' is not one of in_progress | done → agora help status"},
	} {
		_, err := g.Parse(c.argv)
		var had *UsageError
		if !errors.As(err, &had) {
			t.Errorf("%q: a usage error is expected, got %v", c.argv, err)
			continue
		}
		if had.Line() != c.want {
			t.Errorf("%q:\n expected %s\n got      %s", c.argv, c.want, had.Line())
		}
	}
}

// The project of a spawn: `--project` is the flag the help shows, `--repo` and
// the French `--depot` stay accepted, silently: the three give the same request.
func TestSpawnProjectFlagAliases(t *testing.T) {
	g := testGrammar(t)
	var want []byte
	for _, flag := range []string{"--project", "--repo", "--depot"} {
		req, err := g.Parse([]string{"spawn", "12", "--machine", "box1", "--role", "lot 2", flag, "perso/agora"})
		if err != nil {
			t.Fatalf("%s: %v", flag, err)
		}
		if req.Args["repo"] != "perso/agora" {
			t.Errorf("%s: repo %v, expected perso/agora", flag, req.Args["repo"])
		}
		got, _ := json.Marshal(map[string]any{"commande": req.Command, "args": req.Args})
		if want == nil {
			want = got
		} else if !bytes.Equal(got, want) {
			t.Errorf("%s: request %s, expected the one of --project %s", flag, got, want)
		}
	}
	detail, err := g.Help("spawn")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{"[--project <project>]", "--project <project>: a project allowed on the machine"} {
		if !strings.Contains(detail, line) {
			t.Errorf("the help of spawn does not show %q:\n%s", line, detail)
		}
	}
	if strings.Contains(detail, "--repo") {
		t.Errorf("the help of spawn still shows --repo:\n%s", detail)
	}
}
