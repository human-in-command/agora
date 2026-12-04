package connector

import (
	"strings"
	"testing"

	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
)

func s(v string) *string { return &v }
func i(v int64) *int64   { return &v }
func b(v bool) *bool     { return &v }

// The sobriety of sends (`mesure_a_envoyer`, `a_redire`), case by case.
func TestRestraint(t *testing.T) {
	base := &Metrics{Model: s("opus"), ContextUsed: i(100000), InTurn: b(false)}
	cases := []struct {
		name     string
		lastOne  *Metrics
		fresh    *Metrics
		since    float64
		expected bool
	}{
		{"rien de neuf", base, &Metrics{}, 0, false},
		{"jamais envoyée", nil, base, 0, true},
		{"même", base, &Metrics{Model: s("opus"), ContextUsed: i(105000), InTurn: b(false)}, 30, false},
		{"seuil absolu", base, &Metrics{Model: s("opus"), ContextUsed: i(110000), InTurn: b(false)}, 30, true},
		{"seuil relatif", base, &Metrics{Model: s("opus"), ContextUsed: i(104000), ContextMax: i(200000), InTurn: b(false)}, 30, true},
		{"modèle", base, &Metrics{Model: s("sonnet"), ContextUsed: i(100000), InTurn: b(false)}, 0, true},
		{"contexte perdu", base, &Metrics{Model: s("opus"), InTurn: b(false)}, 0, true},
		{"rappel en tour", &Metrics{Model: s("opus"), InTurn: b(true)}, &Metrics{Model: s("opus"), InTurn: b(true)}, 61, true},
		{"en tour récent", &Metrics{Model: s("opus"), InTurn: b(true)}, &Metrics{Model: s("opus"), InTurn: b(true)}, 59, false},
	}
	for _, c := range cases {
		if got := MetricToSend(c.lastOne, c.fresh, c.since); got != c.expected {
			t.Errorf("%s : %v", c.name, got)
		}
	}
	p, a := ToOrderedDeclaration(map[string]contract.State{"agora/session.busy.read": contract.Yes{Via: "x", Reliability: "observe"}})
	e1 := &Item{SessionID: int64(61), Tool: "claude-code", Version: "2.1", Present: p, Missing: a, Metrics: base}
	e2 := *e1
	if !ToRepeat(nil, e1, 0) || ToRepeat(e1, &e2, 10) || !ToRepeat(e1, &e2, 120) {
		t.Error("a_redire : fraîcheur")
	}
	e2.Version = "2.2"
	if !ToRepeat(e1, &e2, 10) {
		t.Error("a_redire : version")
	}
}

func TestChoicesAndRules(t *testing.T) {
	cfg, _ := pyjson.Load([]byte(`{"outils": {"claude-code": "confirme", "zcode": "bizarre"},
		"racines": {"/a": "confirme", "/c": "exclu"}, "comptes": {}, "version": "v1", "machine": "sentinel"}`))
	ch := ReadChoices(servedConfig(cfg))
	if ChosenState(ch, "outils", "claude-code") != "confirme" || ChosenState(ch, "outils", "zcode") != "detecte" {
		t.Errorf("%v", ch)
	}
	r := EffectiveRules(&contract.Rules{Roots: []string{"/a", "/b", "/c"}}, ch)
	if len(r.Roots) != 1 || r.Roots[0] != "/a" || len(r.ToConfirm) != 1 || r.ToConfirm[0] != "/b" ||
		len(r.Excluded) != 1 || len(r.Candidates) != 3 {
		t.Errorf("%+v", r)
	}
	if OutsideRootsExcluded("/c/x", r) || !OutsideRootsExcluded("/d", r) || EffectiveRules(nil, ch) != nil {
		t.Error("hors racines exclues")
	}
	if Hide("anthropic:6bc3abcd:14a8efgh") != "anthropic:6bc3…:14a8…" || Hide("") != nil {
		t.Error("masquer")
	}
	conf, _ := pyjson.Load([]byte(`{"outils": {"zcode": false}, "mesures": {"toutes_les_s": 2}}`))
	if l := IgnoredSettings(pyjson.Obj(conf)); len(l) != 1 {
		t.Errorf("%v", l)
	}
	if m := MetricsConf(pyjson.Obj(conf)); m == nil || *m != MinMetricsTickS {
		t.Errorf("%v", m)
	}
	cut, _ := pyjson.Load([]byte(`{"mesures": false}`))
	if MetricsConf(pyjson.Obj(cut)) != nil {
		t.Error("mesures coupées")
	}
}

// The date of the value leaves with it in the send, and a date alone does
// not make a send.
func TestMeasuredAtInSend(t *testing.T) {
	m := &Metrics{ContextUsed: i(870000), MeasuredAt: s("2026-10-03T23:42:53.765Z")}
	if got := pyjson.Str(m.View().Get("measured_for")); got != "2026-10-03T23:42:53.765Z" {
		t.Errorf("mesure_du : %s", got)
	}
	if got := pyjson.Str(m.View().Get("context_used")); got != "870000" {
		t.Errorf("contexte_utilise : %s", got)
	}
	if (&Metrics{MeasuredAt: s("2026-10-03T23:42:53.765Z")}).empty() {
		t.Error("une date seule reste une mesure vide : rien à envoyer")
	}
	if (&Metrics{ContextUsed: i(1)}).View().Has("measured_for") {
		t.Error("sans date, le champ est absent")
	}
}

// The measured reasoning level leaves with the measurement, and its change
// makes a send.
func TestReasoningInSend(t *testing.T) {
	m := &Metrics{Model: s("GLM-5.3"), Reasoning: s("max")}
	if got := pyjson.Str(m.View().Get("reasoning")); got != "max" {
		t.Errorf("raisonnement : %s", got)
	}
	if (&Metrics{Model: s("GLM-5.3")}).View().Has("reasoning") {
		t.Error("non mesuré, le champ est absent")
	}
	if (&Metrics{Reasoning: s("max")}).empty() {
		t.Error("un niveau mesuré est une mesure")
	}
	if !MetricToSend(&Metrics{Model: s("GLM-5.3"), Reasoning: s("high")}, m, 0) {
		t.Error("niveau changé : envoi")
	}
	if MetricToSend(&Metrics{Model: s("GLM-5.3"), Reasoning: s("max")}, m, 0) {
		t.Error("même niveau : pas d'envoi")
	}
}

// The level requested at spawn, read from the action's parameters — a short
// word; everything else counts as "the tool's default".
func TestRequestedReasoning(t *testing.T) {
	cases := map[any]string{"max": "max", " high ": "high", "x-high_2": "x-high_2", nil: "", "": "",
		"a b": "", "--model": "", 3: "", strings.Repeat("a", 41): ""}
	for v, expected := range cases {
		if got := requestedReasoning(pyjson.O("reasoning", v)); got != expected {
			t.Errorf("%v : %q, attendu %q", v, got, expected)
		}
	}
	if requestedReasoning(pyjson.O()) != "" {
		t.Error("absent : le défaut")
	}
}

// The isolation requested at spawn — "worktree" only; everything else
// (absent, none, malformed) counts as the default: on the repository.
func TestRequestedIsolation(t *testing.T) {
	cases := map[any]string{"worktree": "worktree", " worktree ": "worktree", "aucune": "", "": "", nil: "",
		"autre": "", 3: ""}
	for v, expected := range cases {
		if got := requestedIsolation(pyjson.O("isolation", v)); got != expected {
			t.Errorf("%v : %q, attendu %q", v, got, expected)
		}
	}
	if requestedIsolation(pyjson.O()) != "" {
		t.Error("absent : sur le dépôt")
	}
}
