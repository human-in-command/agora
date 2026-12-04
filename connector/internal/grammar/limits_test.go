package grammar

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

// The length limits, stated in the help and checked before sending — nothing
// is sent to Agora to be refused wholesale.

func usageOf(t *testing.T, g *Grammar, argv ...string) string {
	t.Helper()
	r, err := g.Parse(argv)
	var had *UsageError
	if !errors.As(err, &had) {
		t.Fatalf("%q: a usage error is expected, got %+v / %v", argv, r, err)
	}
	return had.Line()
}

func accepts(t *testing.T, g *Grammar, argv ...string) *Request {
	t.Helper()
	r, err := g.Parse(argv)
	if err != nil {
		t.Fatalf("%q: unexpected usage error %v", argv, err)
	}
	return r
}

func TestPositionalLimits(t *testing.T) {
	g := testGrammar(t)
	for _, c := range []struct{ cmd, name string }{
		{"decide", "text"}, {"close", "conclusion"}, {"reopen", "reason"}, {"goal", "goal"},
		{"request-join", "reason"}, {"mandate", "line"},
	} {
		arg := g.Command(c.cmd).Args[len(g.Command(c.cmd).Args)-1]
		max := arg.Max
		argv := func(n int) []string {
			a := []string{c.cmd, "35", strings.Repeat("é", n)}
			if c.cmd == "mandate" {
				a = append(a, "--human", "10:12")
			}
			return a
		}
		accepts(t, g, argv(max)...)
		expected := fmt.Sprintf("usage: <%s>: %d characters at most (got %d) → agora help %s",
			c.name, max, max+1, c.cmd)
		if l := usageOf(t, g, argv(max+1)...); l != expected {
			t.Errorf("%s:\n expected %s\n got      %s", c.cmd, expected, l)
		}
	}
	accepts(t, g, "open", strings.Repeat("s", 200))
	if l := usageOf(t, g, "open", strings.Repeat("s", 201)); l !=
		"usage: <subject>: 200 characters at most (got 201) → agora help open" {
		t.Errorf("open: %s", l)
	}
}

func TestOptionLimits(t *testing.T) {
	g := testGrammar(t)
	for _, cmd := range []string{"request", "ask"} {
		long := strings.Repeat("o", 121)
		if l := usageOf(t, g, cmd, "35", "--option", "A", "--option", long); l !=
			"usage: --option #2: 120 characters at most (got 121) → agora help "+cmd {
			t.Errorf("%s, a long option: %s", cmd, l)
		}
		seven := []string{cmd, "35"}
		for i := 0; i < 7; i++ {
			seven = append(seven, "--option", strings.Repeat("o", 120))
		}
		if l := usageOf(t, g, seven...); l != "usage: --option: 6 at most (got 7) → agora help "+cmd {
			t.Errorf("%s, seven options: %s", cmd, l)
		}
		accepts(t, g, seven[:len(seven)-2]...)
	}
	if l := usageOf(t, g, "open", "Subject", "--goal", strings.Repeat("b", 301)); l !=
		"usage: --goal: 300 characters at most (got 301) → agora help open" {
		t.Errorf("open --goal: %s", l)
	}
}

// Only the summary is cut, with a warning: the request is sent.
func TestSummaryTruncated(t *testing.T) {
	g := testGrammar(t)
	for _, cmd := range []string{"write", "request", "ask"} {
		r := accepts(t, g, cmd, "35", "--summary", strings.Repeat("é", 250))
		v, _ := r.Args["summary"].(string)
		if pyLen(v) != 200 || !strings.HasSuffix(v, "…") || !strings.HasPrefix(v, "éé") {
			t.Errorf("%s: summary %q (%d)", cmd, v, pyLen(v))
		}
		if len(r.Warnings) != 1 || r.Warnings[0] !=
			"--summary cut to 200 characters (got 250); the detail stays in the text" {
			t.Errorf("%s: warnings %q", cmd, r.Warnings)
		}
		r = accepts(t, g, cmd, "35", "--summary", strings.Repeat("é", 200))
		if v, _ := r.Args["summary"].(string); v != strings.Repeat("é", 200) || len(r.Warnings) != 0 {
			t.Errorf("%s: a 200-character summary touched: %q %q", cmd, v, r.Warnings)
		}
	}
}

// The help states each limit, with its figure. The wording comes from the
// grammar; it is pinned by the help witnesses, not here.
func TestHelpStatesLimits(t *testing.T) {
	g := testGrammar(t)
	views := 0
	for i := range g.Commands {
		c := &g.Commands[i]
		help, err := g.Help(c.Name)
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range c.Args {
			if a.Max > 0 {
				views++
				if !strings.Contains(help, "  <"+a.Name+">: ") || !strings.Contains(a.Help, fmt.Sprint(a.Max)) {
					t.Errorf("help %s: <%s> does not state %d", c.Name, a.Name, a.Max)
				}
			}
		}
		for _, o := range c.Opts {
			if o.Max > 0 {
				views++
				if !strings.Contains(o.Help, fmt.Sprint(o.Max)) {
					t.Errorf("help %s: %s does not state %d", c.Name, o.last(), o.Max)
				}
			}
			if o.MaxCount > 0 && !strings.Contains(o.Help, fmt.Sprint(o.MaxCount)) {
				t.Errorf("help %s: %s does not state %d", c.Name, o.last(), o.MaxCount)
			}
		}
	}
	if views < 15 {
		t.Errorf("only %d limits stated", views)
	}
}

// Cutting is only allowed for the summary (the owner's decision): never an
// option, a decision or a conclusion.
func TestOnlySummaryIsTruncated(t *testing.T) {
	g := testGrammar(t)
	for i := range g.Commands {
		for _, o := range g.Commands[i].Opts {
			if o.Truncates && o.Name != "summary" {
				t.Errorf("%s: %s can be cut", g.Commands[i].Name, o.last())
			}
		}
	}
}
