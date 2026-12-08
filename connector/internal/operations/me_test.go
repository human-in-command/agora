package operations

// The share of context of the calling session in `agora moi` — the line, and
// the bounded wait for the measurement.

import (
	"agora/connector/internal/v3fake"
	"testing"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/grammar"
	"agora/connector/internal/local"
	"agora/connector/internal/pyjson"
)

func TestContextLine(t *testing.T) {
	cases := []struct {
		name   string
		metric string
		want   string
	}{
		{"avec mesure", `{"modele": "GLM-5.3", "contexte_utilise": 430000, "contexte_max": 1000000,
		  "pourcentage": 43, "age_s": 30}`,
			"context: 43% (430 k / 1 M)"},
		{"mesure vieille", `{"contexte_utilise": 430000, "contexte_max": 1000000,
		  "pourcentage": 43, "age_s": 7200}`,
			"context: 43% (430 k / 1 M) · measured 2 h ago"},
		{"âge en minutes", `{"contexte_utilise": 430000, "contexte_max": 1000000,
		  "pourcentage": 43, "age_s": 745}`,
			"context: 43% (430 k / 1 M) · measured 12 min ago"},
		{"sans mesure", `null`, "context: no measurement (the tool does not give it)"},
		{"rien mesuré du contexte", `{"modele": "GLM-5.3", "en_tour": true}`,
			"context: no measurement (the tool does not give it)"},
		{"cumul, jamais de pourcentage", `{"contexte_utilise": 870000, "nature": "cumul",
		  "pourcentage": null, "age_s": 700}`,
			"context: 870 k (cumulative) · measured 11 min ago"},
		{"fenêtre inconnue", `{"contexte_utilise": 870000, "pourcentage": null}`,
			"context: 870 k (window unknown)"},
		{"échec dit sa raison", `{"etat": "echec", "raison": "base locale muette", "age_s": 60}`,
			"context: measurement failed (base locale muette)"},
	}
	for _, c := range cases {
		m := pyjson.Obj(v3fake.Fixture(sheet, pyjson.O("mesures", object(t, c.metric))).(*pyjson.Object).Get("metrics"))
		if got := contextLine(m, nil); got != c.want {
			t.Errorf("%s : %q, veut %q", c.name, got, c.want)
		}
	}
	if got := contextLine(nil, errMeasureTimeout); got != "context: unknown (Agora did not answer)" {
		t.Errorf("délai : %q", got)
	}
}

// The identity does not say it twice: without a measurement, the `mesures`
// field of --json stays null and the line stays a single one.
func TestMeWithoutMetric(t *testing.T) {
	g := NewOnes(v3fake.Call(t, func(meth, path string, body any) (any, error) {
		return object(t, `{"mesures": null}`), nil
	}), &local.Identification{SessionID: 61, Code: "ralab", AgentType: "claude-code",
		Source: "ascendance", Detail: "process claude-code 1000"}, nil)
	s, err := g.self(A{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := "session #61 \"ralab\" (claude-code) — recognized by ancestry (process claude-code 1000)\n" +
		"context: no measurement (the tool does not give it)"
	if s.Text != want {
		t.Errorf("texte :\n%q\nveut :\n%q", s.Text, want)
	}
}

// The spawned sessions still alive, under the context, with the command to
// terminate them; one not yet declared says so.
func TestMeLaunched(t *testing.T) {
	g := NewOnes(v3fake.Call(t, func(meth, path string, body any) (any, error) {
		return object(t, `{"mesures": null, "lancees": [
		  {"action_id": 5106, "session_id": 2762, "code": "juteh", "role": "Dev lot 2",
		   "fil": {"id": 1838, "sujet": "Dev"}, "depuis_s": 3900, "declaree": true,
		   "activite_s": 745},
		  {"action_id": 5110, "session_id": null, "code": null, "role": "Dev X", "fil": null,
		   "depuis_s": 30, "declaree": false, "activite_s": null}]}`), nil
	}), &local.Identification{SessionID: 61, Code: "ralab", AgentType: "claude-code",
		Source: "ascendance", Detail: "process claude-code 1000"}, nil)
	s, err := g.self(A{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := "session #61 \"ralab\" (claude-code) — recognized by ancestry (process claude-code 1000)\n" +
		"context: no measurement (the tool does not give it)\n" +
		"sessions spawned, still alive (2) — to terminate when their lot is delivered: agora terminate --action <n>\n" +
		"  #5106 \"Dev lot 2\" (#juteh) · thread 1838 · spawned 1 h 05 ago · active 12 min ago\n" +
		"  #5110 \"Dev X\" · spawned just now · not declared yet"
	if s.Text != want {
		t.Errorf("texte :\n%s\nveut :\n%s", s.Text, want)
	}
}

func TestAgo(t *testing.T) {
	for sec, want := range map[int64]string{10: "just now", 745: "12 min ago",
		3900: "1 h 05 ago", 3 * 86400: "3 d ago"} {
		if got := ago(sec); got != want {
			t.Errorf("ilYa(%d) : %q, veut %q", sec, got, want)
		}
	}
}

// A silent Agora is not waited for: the measurement hands back control at
// the end of the delay, the identity line is still served. Proven by
// ordering, without a stopwatch: the fake call stays blocked until the test
// releases it, after selfOf returns — if selfOf waited for the call, the test
// would not finish.
func TestTimingMeasure(t *testing.T) {
	before := timingMeasure
	timingMeasure = time.Millisecond
	defer func() { timingMeasure = before }()
	released := make(chan struct{})
	defer close(released)
	blocked := v3fake.Call(t, func(meth, path string, body any) (any, error) {
		<-released
		return object(t, `{"mesures": null}`), nil
	})
	g := NewOnes(blocked, &local.Identification{SessionID: 61}, nil)
	m, err := g.selfOf()
	if err != errMeasureTimeout || m != nil {
		t.Fatalf("soiDe : (%v, %v), veut (nil, errMesureDelai)", m, err)
	}
	if got := contextLine(m, err); got != "context: unknown (Agora did not answer)" {
		t.Errorf("ligne : %q", got)
	}
}

func TestCompactSize(t *testing.T) {
	cases := []struct {
		n    int64
		want string
	}{
		{0, "0"}, {870, "870"}, {430000, "430 k"}, {966000, "966 k"},
		{999999, "999 k"}, {1000000, "1 M"}, {1230000, "1.2 M"}, {2500000, "2.5 M"},
		{10000000, "10 M"}, {100000000, "100 M"},
	}
	for _, c := range cases {
		if got := CompactSize(c.n); got != c.want {
			t.Errorf("TailleCompacte(%d) : %q, veut %q", c.n, got, c.want)
		}
	}
}

func TestHumanDuration(t *testing.T) {
	cases := []struct {
		s    int64
		want string
	}{
		{300, "5 min"}, {745, "12 min"}, {3599, "59 min"},
		{3600, "1 h"}, {3900, "1 h 05"}, {7200, "2 h"},
	}
	for _, c := range cases {
		if got := HumanDuration(c.s); got != c.want {
			t.Errorf("DureeHumaine(%d) : %q, veut %q", c.s, got, c.want)
		}
	}
}

type trialContextTool struct {
	fakeTool
	used   int64
	model  string
	window int
}

func (o trialContextTool) LocalSession(ref contract.SessionRef) (*contract.LocalSession, *contract.No) {
	return &contract.LocalSession{Tool: o.Name(), Key: ref.SessionKey}, nil
}

func (o trialContextTool) ReadContext(*contract.LocalSession) (*contract.Context, error) {
	if o.used <= 0 {
		return nil, nil
	}
	return &contract.Context{Used: o.used, Nature: contract.NatureFill}, nil
}

func (trialContextTool) ReadContextCondition(*contract.LocalSession) string { return "" }

func (o trialContextTool) ReadModel(*contract.LocalSession) (string, error) {
	return o.model, nil
}

func (trialContextTool) ReadModelCondition(*contract.LocalSession) string { return "" }

func (o trialContextTool) CatalogModels() []contract.CatalogModel {
	if o.model == "" {
		return nil
	}
	return []contract.CatalogModel{{ID: o.model, Window: o.window}}
}

// At the very start of a session, before the connector's first periodic loop
// (`mesures: null` on Agora), `agora moi` reads the context directly from
// the local adapter if it already has it, or says "pas encore mesuré" rather
// than "l'outil ne la donne pas".
func TestMeLocalMetricOnFirstTurnAndFirstPollWait(t *testing.T) {
	gr, err := grammar.Embedded()
	if err != nil {
		t.Fatal(err)
	}
	sessions := pyjson.List(object(t, `{"s": [{"session_id": 61, "code": "ralab", "agent_type": "claude-code", "session_key": "cle-61"}]}`).Get("s"))
	apiWithoutMetric := v3fake.SessionCall(t, func(meth, path string, body any, session int64) (any, error) {
		if path == "/v2/poste/sessions" {
			return pyjson.O("sessions", sessions), nil
		}
		return object(t, `{"mesures": null}`), nil
	})

	// 1. The local adapter already has the fill of the first model call (for example agy acp): `agora moi` immediately displays the real percentage and the tokens.
	svDirect := &Service{
		API:     apiWithoutMetric,
		Machine: fakeMachine{},
		Tools:   []contract.Tool{trialContextTool{used: 18845, model: "gemini-4-argon-high", window: 1_048_576}},
		Grammar: gr,
	}
	rep1 := svDirect.Handle(map[string]any{
		"v": gr.Protocol, "command": "whoami", "args": map[string]any{},
		"hints": map[string]any{"AGORA_SESSION_ID": "61"},
	}, 0, false)
	want1 := "session #61 \"ralab\" (claude-code) — recognized by variable (AGORA_SESSION_ID)\n" +
		"context: 2% (18 k / 1 M)"
	if got := pyjson.Str(rep1.Get("output")); got != want1 {
		t.Fatalf("lecture locale directe :\nreçu : %q\nattendu : %q", got, want1)
	}

	// 2. The tool can measure the context, but no step has written any usage yet: `agora moi` says "pas encore mesuré (premier relevé en attente)".
	svWait := &Service{
		API:     apiWithoutMetric,
		Machine: fakeMachine{},
		Tools:   []contract.Tool{trialContextTool{used: 0}},
		Grammar: gr,
	}
	rep2 := svWait.Handle(map[string]any{
		"v": gr.Protocol, "command": "whoami", "args": map[string]any{},
		"hints": map[string]any{"AGORA_SESSION_ID": "61"},
	}, 0, false)
	want2 := "session #61 \"ralab\" (claude-code) — recognized by variable (AGORA_SESSION_ID)\n" +
		"context: not measured yet (first reading pending)"
	if got := pyjson.Str(rep2.Get("output")); got != want2 {
		t.Fatalf("attente premier relevé :\nreçu : %q\nattendu : %q", got, want2)
	}

	// 3. Even without a local tool, if the Agora server already declares the capability as "oui" but `mesures` is still null, the message also says "pas encore mesuré".
	gCap := NewOnes(v3fake.Call(t, func(meth, path string, body any) (any, error) {
		return object(t, `{"mesures": null, "capacites": {"agora/session.context.read": {"etat": "oui"}}}`), nil
	}), &local.Identification{SessionID: 61, Code: "ralab", AgentType: "zcode", Source: "variable", Detail: "AGORA_SESSION_ID"}, nil)
	sCap, err := gCap.self(A{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	want3 := "session #61 \"ralab\" (zcode) — recognized by variable (AGORA_SESSION_ID)\n" +
		"context: not measured yet (first reading pending)"
	if sCap.Text != want3 {
		t.Fatalf("capacité serveur oui sans mesure :\nreçu : %q\nattendu : %q", sCap.Text, want3)
	}
}
