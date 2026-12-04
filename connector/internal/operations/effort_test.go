package operations

// `agora effort <niveau>` — the operation (POST /v2/sessions/{sid}/effort,
// confirmation "au prochain tour"), the server's family refusal made
// readable (AgoraRefusal), and the declaration in the grammar (synopsis, help,
// usage without argument).

import (
	"errors"
	"strings"
	"testing"

	"agora/connector/internal/api"
	"agora/connector/internal/grammar"
	"agora/connector/internal/pyjson"
)

func TestRequestedEffort(t *testing.T) {
	g, seenSet := fakeOperations(pyjson.O("id", int64(71), "type", "agora/session.effort.set",
		"etat", "demandee", "session_id", int64(625)), nil)
	g.sid = 625
	output, err := g.effort(A{"level": "max"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	const want = "ok switches to the effort max at the next turn (action 71, requested)"
	if output.Text != want {
		t.Errorf("sortie :\n%q\nattendu :\n%q", output.Text, want)
	}
	if len(*seenSet) != 1 {
		t.Fatalf("appels : %+v", *seenSet)
	}
	v := (*seenSet)[0]
	if v.method != "POST" || v.path != "/v2/sessions/625/effort" {
		t.Errorf("appel : %s %s", v.method, v.path)
	}
	if got := jsonBody(v.body); got != `{"raisonnement": "max"}` {
		t.Errorf("corps : %s", got)
	}
}

// The server's family 422 (claude-code sets its effort at spawn, cursor ties
// it to the model) comes back in plain words, not as a raw error: AgoraRefusal
// renders it, as is.
func TestEffortFamilyRefusalSurfaces(t *testing.T) {
	body := pyjson.O("error", "raisonnement_non_permis",
		"why", "Changement d'effort refusé : l'effort d'une session claude-code se pose à son "+
			"lancement, pas à chaud ; sa relève le reprend tel quel.",
		"what_to_do", "Les niveaux d'un lancement : agora lancer --effort.",
		"session_id", int64(625))
	refusal := api.NewRefusal(422, toMap(t, body).(map[string]any))
	refusal.PyBody = body
	g, seenSet := fakeOperations(nil, refusal)
	g.sid = 625
	_, err := g.effort(A{"level": "high"}, nil)
	if err == nil {
		t.Fatal("refus attendu")
	}
	var ra *api.Refusal
	if !errors.As(err, &ra) {
		t.Fatalf("un *api.Refus, pas %T", err)
	}
	line := AgoraRefusal(ra)
	const want = "refusal reasoning_not_allowed: Changement d'effort refusé : l'effort d'une session " +
		"claude-code se pose à son lancement, pas à chaud ; sa relève le reprend tel quel." +
		" → Les niveaux d'un lancement : agora lancer --effort."
	if line != want {
		t.Errorf("ligne :\n%q\nattendu :\n%q", line, want)
	}
	if len(*seenSet) != 1 { // the request did leave before the refusal
		t.Errorf("appels : %+v", *seenSet)
	}
}

// The grammar declares the command: synopsis, help (what it does, the effect
// at the next turn, the tools that refuse), and usage without argument.
func TestEffortGrammar(t *testing.T) {
	g, err := grammar.Embedded()
	if err != nil {
		t.Fatal(err)
	}
	c := g.Command("effort")
	if c == nil {
		t.Fatal("no command effort in the grammar")
	}
	if c.Family != g.Command("whoami").Family || c.Hidden {
		t.Errorf("family %q, hidden %v", c.Family, c.Hidden)
	}
	if len(c.Args) != 1 || len(c.Opts) != 0 {
		t.Fatalf("one positional, no option: %+v", c)
	}
	if got := c.Synopsis(); got != "agora effort <"+c.Args[0].Name+">" {
		t.Errorf("synopsis: %q", got)
	}
	if !c.Writes {
		t.Error("effort writes to Agora (an action, one line)")
	}
	help, err := g.Help("effort")
	if err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{
		"claude-code", // the tools that refuse, in the level's help
		"cursor",
	} {
		if !strings.Contains(help, expected) {
			t.Errorf("%q missing from the help:\n%s", expected, help)
		}
	}
	// Without argument: the usage says what is missing and points to the
	// command's help.
	if _, err := g.Validate("effort", map[string]any{}); err == nil ||
		!strings.Contains(err.Error(), "<"+c.Args[0].Name+"> is missing") {
		t.Errorf("without a level: %v", err)
	}
	if _, err := g.Validate("effort", map[string]any{"level": "max"}); err != nil {
		t.Errorf("with a level: %v", err)
	}
}
