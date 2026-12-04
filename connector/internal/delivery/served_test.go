package delivery

// The served welcome, bounded to the tool's cap (short welcome sheet, then a
// line), the fallback in the log, and its push to Agora, which the hook shim
// does not wait for.

import (
	"agora/connector/internal/v3fake"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
)

// fakeCapTool: a tool with a welcome cap (Claude Code: 10,000).
type fakeCapTool struct {
	*fakeTool
	car, oct int
}

func (o *fakeCapTool) WelcomeCap() (int, int) { return o.car, o.oct }

// servedWelcome: a welcome for which Agora returns a full sheet of `complete`
// characters and a short one of `courte`; `put` receives each push (nil: no
// push).
func servedWelcome(t *testing.T, complete, short int, put func(path string, body any)) (*Welcome, *[]string) {
	t.Helper()
	var mu sync.Mutex
	var journal []string
	a := NewWelcome(v3fake.TimedCall(t, func(m, ch string, body any, _ time.Duration, _ int64) (any, error) {
		switch {
		case m == "POST" && ch == "/v2/sessions":
			return pyjson.O("session_id", 61, "code", "dalor", "identity", pyjson.O("machine", "sentinel",
				"repo", "agora", "agent_type", "claude-code", "handle", "agora-claude", "name", "agora-claude"),
				"wake_mode", "poussee"), nil
		case m == "GET" && strings.Contains(ch, "court=true"):
			return pyjson.O("text", "COURTE"+strings.Repeat("c", short-6)+"\n"), nil
		case m == "GET":
			return pyjson.O("text", "COMPLETE"+strings.Repeat("x", complete-8)+"\n"), nil
		case m == "PUT" && put != nil:
			put(ch, body)
			return pyjson.New(), nil
		}
		t.Errorf("appel inattendu %s %s", m, ch)
		return nil, nil
	}), fakeMachine{parents: map[int]int{999: 4242}}, nil)
	a.Tools = []contract.Tool{&fakeCapTool{fakeTool: &fakeTool{name: "claude-code", label: "Claude Code"}, car: 10000}}
	a.Root = func(string) string { return "/home/alice/projects/perso/agora" }
	a.Journal = func(l string) { mu.Lock(); journal = append(journal, l); mu.Unlock() }
	return a, &journal
}

func TestTooLongSheetShortOneServed(t *testing.T) {
	a, j := servedWelcome(t, 12000, 3000, nil)
	r := a.Start(pauseSignal(), 999, true)
	output := pyjson.Str(r.Get("output"))
	if !strings.Contains(output, "COURTE") || strings.Contains(output, "COMPLETE") {
		t.Fatalf("la courte doit être servie : %.120q", output)
	}
	// the identity is that of the welcome sheet (here, dummy); the connector
	// no longer prefixes its own. The wake-up remains.
	if strings.HasPrefix(output, "Agora — sentinel › agora") || !strings.Contains(output, "\nWake-up: ") {
		t.Errorf("fiche puis réveil : %.200q", output)
	}
	// The log gives the size of the full welcome, the one that exceeded.
	complete := strings.Replace(output, "COURTE"+strings.Repeat("c", 3000-6), "COMPLETE"+strings.Repeat("x", 12000-8), 1)
	car, _ := contract.MeasureWelcome(complete)
	expected := fmt.Sprintf("full sheet %d chars > cap 10000 from Claude Code: short sheet served (session 61)", car)
	if len(*j) != 1 || (*j)[0] != expected {
		t.Errorf("journal : %v\nattendu : %s", *j, expected)
	}
}

func TestEvenShortOneExceedsOneLine(t *testing.T) {
	a, j := servedWelcome(t, 12000, 11000, nil)
	output := pyjson.Str(a.Start(pauseSignal(), 999, true).Get("output"))
	if strings.Contains(output, "COURTE") || strings.Contains(output, "COMPLETE") {
		t.Fatalf("ni l'une ni l'autre : %.120q", output)
	}
	// the connector's identity line precedes the line put in place of the
	// welcome sheet (the server's one left with it).
	if !strings.HasPrefix(output, "Agora — sentinel › agora › Claude Code · session \"dalor\" (#61") ||
		!strings.Contains(output, "\nAgora — welcome sheet too long for Claude Code (") ||
		!strings.Contains(output, " chars): run `agora welcome` to read it\n") {
		t.Errorf("la ligne : %q", output)
	}
	if len(*j) != 2 || !strings.HasPrefix((*j)[1], "short sheet ") || !strings.Contains((*j)[1], "one-line fallback served") {
		t.Errorf("journal : %v", *j)
	}
}

func TestUnderCapNothingMoves(t *testing.T) {
	a, j := servedWelcome(t, 5000, 3000, nil)
	output := pyjson.Str(a.Start(pauseSignal(), 999, true).Get("output"))
	if !strings.Contains(output, "COMPLETE") || len(*j) != 0 {
		t.Errorf("sortie %.80q, journal %v", output, *j)
	}
}

func TestUnexpectedPush(t *testing.T) {
	released := make(chan struct{})
	received := make(chan *pyjson.Object, 1)
	var path string
	a, _ := servedWelcome(t, 12000, 3000, func(ch string, body any) {
		<-released // slow Agora: the hook shim must not wait for it
		path = ch
		received <- pyjson.Obj(body)
	})
	a.PushServed = true
	done := make(chan *pyjson.Object, 1)
	go func() { done <- a.Start(pauseSignal(), 999, true) }()
	var r *pyjson.Object
	select {
	case r = <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Demarrer attend la poussée de l'accueil servi")
	}
	close(released)
	var c *pyjson.Object
	select {
	case c = <-received:
	case <-time.After(3 * time.Second):
		t.Fatal("l'accueil servi n'a pas été poussé")
	}
	if path != "/v2/poste/sessions/61/accueil" {
		t.Errorf("chemin %q", path)
	}
	car, oct := contract.MeasureWelcome(pyjson.Str(r.Get("output")))
	if pyjson.Str(c.Get("texte")) != pyjson.Str(r.Get("output")) || !pyjson.Truthy(c.Get("courte")) ||
		!pyjson.Equal(c.Get("caracteres"), car) || !pyjson.Equal(c.Get("octets"), oct) ||
		!pyjson.Equal(c.Get("plafond_caracteres"), 10000) || pyjson.Str(c.Get("outil")) != "claude-code" ||
		pyjson.Str(c.Get("source")) != "startup" {
		t.Errorf("corps poussé : %.300s", pyjson.Dumps(c, -1))
	}
}

func TestMeasureWelcome(t *testing.T) {
	// "é": 1 UTF-16 unit, 2 bytes; "😀": 2 units, 4 bytes; the line break is
	// escaped in JSON (2 bytes), quotes surround it.
	car, oct := contract.MeasureWelcome("é😀\n")
	if car != 4 || oct != 2+4+2+2 {
		t.Errorf("car %d, oct %d", car, oct)
	}
}
