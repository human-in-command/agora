package operations

import (
	"agora/connector/internal/v3fake"
	"strings"
	"testing"

	"agora/connector/internal/grammar"
	"agora/connector/internal/pyjson"
)

// `agora terminer` accepts a role (spaces, accents) besides a number or a
// code — the HTTP path must escape it (`url.PathEscape`), not leave it raw:
// an unescaped space or accent makes the HTTP request unreadable
// (`http.NewRequest` fails on the space). Pure unit test: no network, a fake
// `Call` just captures the requested path.
func TestTerminateEscapesPath(t *testing.T) {
	var path string
	g := &Operations{call: v3fake.Call(t, func(method, c string, body any) (any, error) {
		path = c
		return nil, nil
	})}
	if _, err := g.finish(A{"session": "essai lancement 307"}, nil); err != nil {
		t.Fatal(err)
	}
	const want = "/v2/sessions/essai%20lancement%20307/terminer"
	if path != want {
		t.Errorf("chemin = %q, veut %q", path, want)
	}

	// An accented role: the UTF-8 bytes of the accent must also be
	// percent-escaped (never left raw in the URL).
	if _, err := g.finish(A{"session": "testé"}, nil); err != nil {
		t.Fatal(err)
	}
	const wantAccent = "/v2/sessions/test%C3%A9/terminer"
	if path != wantAccent {
		t.Errorf("chemin = %q, veut %q", path, wantAccent)
	}
}

// `agora terminer --action <n>` designates a never declared spawn by its
// action; a session and an action at once, or neither, are refused before
// any call.
func TestTerminateByAction(t *testing.T) {
	var method, path string
	calls := 0
	g := &Operations{call: v3fake.Call(t, func(m, c string, body any) (any, error) {
		method, path = m, c
		calls++
		return pyjson.O("id", int64(140), "etat", "demandee"), nil
	})}
	s, err := g.finish(A{"action": int64(135)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if method != "POST" || path != "/v2/actions/135/terminer" {
		t.Errorf("appel = %s %s", method, path)
	}
	if !strings.Contains(s.Text, "action 135") || !strings.Contains(s.Text, "action 140") {
		t.Errorf("texte : %q", s.Text)
	}

	// proof by the negative: no call when the designation is ambiguous
	calls = 0
	for name, a := range map[string]A{
		"les deux": {"session": "12", "action": int64(135)},
		"aucune":   {},
	} {
		if _, err := g.finish(a, nil); err == nil {
			t.Errorf("%s : accepté", name)
		}
	}
	if calls != 0 {
		t.Errorf("%d appel(s) malgré le refus", calls)
	}

	// the call by session does not change
	if _, err := g.finish(A{"session": "12"}, nil); err != nil || path != "/v2/sessions/12/terminer" {
		t.Errorf("session : %v %s", err, path)
	}
}

// `agora lancer` carries the model; without it, the body is the previous
// one. Never a mode, the option no longer exists.
func TestLaunchModelWithoutMode(t *testing.T) {
	var body *pyjson.Object
	g := &Operations{call: v3fake.Call(t, func(m, c string, x any) (any, error) {
		body, _ = x.(*pyjson.Object)
		return pyjson.O("id", int64(9), "etat", "demandee"), nil
	})}
	a := A{"thread": int64(3), "machine": "sentinel", "tool": "cursor-agent", "repo": "ws", "role": "r",
		"model": "gpt-5.3-codex"}
	if _, err := g.launch(a, nil); err != nil {
		t.Fatal(err)
	}
	if body.Get("modele") != "gpt-5.3-codex" || body.Has("mode") {
		t.Fatalf("corps %s", pyjson.Dumps(body, -1))
	}
	delete(a, "model")
	if _, err := g.launch(a, nil); err != nil {
		t.Fatal(err)
	}
	if body.Has("modele") || body.Has("mode") {
		t.Fatalf("sans choix : %s", pyjson.Dumps(body, -1))
	}
}

// The output quotes the brief's message when the server returns it; without
// it (no brief, old server), it does not change.
func TestLaunchQuotesBrief(t *testing.T) {
	rendered := pyjson.O("id", int64(9), "etat", "demandee", "fil", int64(3), "brief_msg", int64(812))
	g := &Operations{call: v3fake.Call(t, func(m, c string, x any) (any, error) { return rendered, nil })}
	a := A{"thread": int64(3), "machine": "sentinel", "tool": "claude-code", "repo": "ws", "role": "r"}
	brief := "Relis le diff."
	s, err := g.launch(a, &brief)
	if err != nil {
		t.Fatal(err)
	}
	const want = "ok spawn requested (action 9, requested): claude-code on sentinel, role \"r\"; " +
		"the session will join thread 3; brief posted at msg 812\n" +
		// the follow-up command, with the action number.
		"next: once its lot is delivered, keep it idle while feedback or follow-up is possible; " +
		"once the subject is closed, terminate it (agora terminate --action 9) and close the thread"
	if s.Text != want {
		t.Fatalf("texte :\n%s\nveut :\n%s", s.Text, want)
	}
	rendered.Set("brief_msg", nil)
	if s, _ = g.launch(a, nil); strings.Contains(s.Text, "brief") {
		t.Fatalf("sans brief : %q", s.Text)
	}
}

// --nouveau-fil opens the thread (POST /v2/sessions/lancer); <fil> and
// --nouveau-fil together, or neither, do not leave.
func TestLaunchNewThread(t *testing.T) {
	var method, path string
	var body *pyjson.Object
	calls := 0
	g := &Operations{call: v3fake.Call(t, func(m, c string, x any) (any, error) {
		method, path = m, c
		body, _ = x.(*pyjson.Object)
		calls++
		return pyjson.O("id", int64(9), "etat", "demandee", "fil", int64(42)), nil
	})}
	a := A{"machine": "sentinel", "tool": "cursor-agent", "repo": "ws", "role": "Lot 602",
		"new_thread": "Lot 602", "goal": "le fil du lot"}
	s, err := g.launch(a, nil)
	if err != nil {
		t.Fatal(err)
	}
	if method != "POST" || path != "/v2/sessions/lancer" {
		t.Fatalf("appel = %s %s", method, path)
	}
	nf := pyjson.Obj(body.Get("nouveau_fil"))
	if nf == nil || nf.Get("sujet") != "Lot 602" || nf.Get("but") != "le fil du lot" {
		t.Fatalf("corps %s", pyjson.Dumps(body, -1))
	}
	if body.Has("fil") {
		t.Fatalf("le corps ne porte pas le fil : %s", pyjson.Dumps(body, -1))
	}
	if !strings.Contains(s.Text, "thread 42 opened") || !strings.Contains(s.Text, "action 9") {
		t.Fatalf("texte : %q", s.Text)
	}

	calls = 0
	for name, cases := range map[string]A{
		"les deux": {"thread": int64(35), "new_thread": "Lot 602", "machine": "s", "tool": "o",
			"repo": "d", "role": "r"},
		"aucun":    {"machine": "s", "tool": "o", "repo": "d", "role": "r"},
		"but seul": {"thread": int64(35), "goal": "x", "machine": "s", "tool": "o", "repo": "d", "role": "r"},
	} {
		if _, err := g.launch(cases, nil); err == nil {
			t.Errorf("%s : accepté", name)
		}
	}
	if calls != 0 {
		t.Errorf("%d appel(s) malgré le refus", calls)
	}
}

// `agora postes` says, under each installation that spawns, the model that
// leaves without --modele — Agora's (`modele_agora`, set by the server) and
// the tool's (`defaut` of the declared catalogue), or the tool's alone. An
// installation that does not spawn has no such line.
func TestMachinesModelWithoutModel(t *testing.T) {
	const response = `{"postes": [{"machine": "sentinel", "connecteur": {"version": "1.4", "vivant": true},
	  "sessions": [], "installations": [
	    {"outil": "zcode", "version": "2.0", "etat": "confirme",
	     "capacites": {"agora/host.session.spawn": {"etat": "oui"}},
	     "declaration": {"modeles": [{"id": "GLM-5.3", "defaut": true}, {"id": "GLM-5.3-Flash"}]},
	     "modele_agora": "GLM-5.3-Flash"},
	    {"outil": "cursor-agent", "version": "1.1", "etat": "confirme",
	     "capacites": {"agora/host.session.spawn": {"etat": "oui"}},
	     "declaration": {"modeles": ["auto", {"id": "gpt-6", "defaut": true}]},
	     "modele_agora": null},
	    {"outil": "cursor-ide", "version": "3.0", "etat": "confirme",
	     "capacites": {"agora/host.session.spawn": {"etat": "non", "raison": "l'IDE"}},
	     "declaration": {}, "modele_agora": null}]}]}`
	v, err := pyjson.Load([]byte(response))
	if err != nil {
		t.Fatal(err)
	}
	g := &Operations{call: v3fake.Call(t, func(m, c string, x any) (any, error) { return v, nil })}
	s, err := g.machines(A{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	const want = "sentinel · connector v1.4 alive · tools: zcode 2.0, cursor-agent 1.1, cursor-ide 3.0 · 0 session(s)\n" +
		"  zcode · model without --model: GLM-5.3-Flash (Agora default); tool default: GLM-5.3\n" +
		"  cursor-agent · model without --model: gpt-6 (tool default)"
	if s.Text != want {
		t.Errorf("texte :\n%s\nveut :\n%s", s.Text, want)
	}
}

// `agora postes --modeles` details the models sorted from the lightest to
// the strongest according to the server's `descriptions_modeles`, grouping
// the effort variants of a same base model.
func TestMachinesModelCatalog(t *testing.T) {
	const response = `{"postes": [{"machine": "sentinel", "connecteur": {"version": "1.4", "vivant": true},
	  "sessions": [], "installations": [
	    {"outil": "gemini", "version": "2.0.19", "etat": "confirme",
	     "capacites": {"agora/host.session.spawn": {"etat": "oui"}},
	     "declaration": {"modeles": [
	       {"id": "gemini-4-carbon-medium", "fenetre": 1000000},
	       {"id": "gemini-4-carbon-high", "fenetre": 1000000},
	       {"id": "gemini-4-neon-medium", "defaut": true, "fenetre": 1000000},
	       {"id": "gemini-4-neon-high", "fenetre": 1000000},
	       {"id": "gemini-4-hydrogen", "fenetre": 1000000}
	     ]},
	     "modele_agora": "gemini-4-neon-medium",
	     "descriptions_modeles": {
	       "gemini-4-hydrogen": {"rang": 10, "cout": "€", "repere": "≈ Haiku", "description": "Léger & rapide."},
	       "gemini-4-neon-medium": {"rang": 20, "cout": "€€", "repere": "≈ Sonnet", "description": "Polyvalent au milieu."},
	       "gemini-4-carbon-medium": {"rang": 30, "cout": "€€€", "repere": "≈ Opus", "description": "Poids lourd."}
	     }}]}]}`
	v, err := pyjson.Load([]byte(response))
	if err != nil {
		t.Fatal(err)
	}
	g := &Operations{call: v3fake.Call(t, func(m, c string, x any) (any, error) { return v, nil })}
	s, err := g.machines(A{"models": true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	const want = "sentinel · connector v1.4 alive · tools: gemini 2.0.19 · 0 session(s)\n" +
		"  gemini · model without --model: gemini-4-neon-medium (Agora default); tool default: gemini-4-neon-medium\n" +
		"    - gemini-4-hydrogen [≈ Haiku · € · 1 M] — Léger & rapide.\n" +
		"    - gemini-4-neon-{medium,high} [★ Agora default · ≈ Sonnet · €€ · 1 M] — Polyvalent au milieu.\n" +
		"    - gemini-4-carbon-{medium,high} [≈ Opus · €€€ · 1 M] — Poids lourd."
	if s.Text != want {
		t.Errorf("texte :\n%s\nveut :\n%s", s.Text, want)
	}
}

// `agora postes` says "en retard" of a machine when the served version has
// no binary for its platform — the incident behind it (four releases without
// Windows, a Windows machine stuck on an old one) is no longer silent. The
// version must be meant for it: a version first set for one server does not
// alert it.
func TestLateMachines(t *testing.T) {
	cases := []struct {
		name     string
		machines string
		manifest string
		want     string
	}{
		{"cible absente",
			`{"postes": [{"machine": "alien", "systeme": {"os": "windows", "version": "11", "arch": "amd64"},
			   "connecteur": {"version": "0.1.92", "vivant": true}, "sessions": [], "installations": []}]}`,
			`{"version": "0.1.96", "cibles": {"linux-amd64": {"sha256": "x"}}}`,
			"alien (windows 11) · connector v0.1.92 alive · behind: no windows-amd64 binary in 0.1.96 · tools: none · 0 session(s)"},
		{"restreinte ailleurs",
			`{"postes": [{"machine": "alien", "systeme": {"os": "windows", "version": "11", "arch": "amd64"},
			   "connecteur": {"version": "0.1.92", "vivant": true}, "sessions": [], "installations": []}]}`,
			`{"version": "0.1.96", "machines": ["sentinel"], "cibles": {"linux-amd64": {"sha256": "x"}}}`,
			"alien (windows 11) · connector v0.1.92 alive · tools: none · 0 session(s)"},
		// uname's arch (x86_64) is brought back to amd64: a Linux served by
		// linux-amd64 is not alerted (a false positive caught for real)
		{"linux x86_64 servi, pas d'alerte",
			`{"postes": [{"machine": "sentinel", "systeme": {"os": "linux", "version": "Ubuntu 24.04", "arch": "x86_64"},
			   "connecteur": {"version": "0.1.98", "vivant": true}, "sessions": [], "installations": []}]}`,
			`{"version": "0.1.98", "cibles": {"linux-amd64": {"sha256": "x"}, "windows-amd64": {"sha256": "y"}}}`,
			"sentinel (linux Ubuntu 24.04) · connector v0.1.98 alive · tools: none · 0 session(s)"},
	}
	for _, c := range cases {
		p, err := pyjson.Load([]byte(c.machines))
		if err != nil {
			t.Fatal(err)
		}
		m, err := pyjson.Load([]byte(c.manifest))
		if err != nil {
			t.Fatal(err)
		}
		g := &Operations{call: v3fake.Call(t, func(method, path string, x any) (any, error) {
			if strings.Contains(path, "/versions") {
				return m, nil
			}
			return p, nil
		})}
		s, err := g.machines(A{}, nil)
		if err != nil {
			t.Fatalf("%s : %v", c.name, err)
		}
		if s.Text != c.want {
			t.Errorf("%s :\n%s\nveut :\n%s", c.name, s.Text, c.want)
		}
	}
}

// The predicate alone — present, absent, restricted to another machine,
// restricted to its own without its target, no served version.
func TestLate(t *testing.T) {
	served := pyjson.O("version", "0.1.96",
		"cibles", pyjson.O("linux-amd64", pyjson.O("sha256", "x"), "windows-amd64", pyjson.O("sha256", "y")))
	restricted := pyjson.O("version", "0.1.98", "machines", []any{"sentinel", "alien"},
		"cibles", pyjson.O("linux-amd64", pyjson.O("sha256", "x")))
	cases := []struct {
		name    string
		served  *pyjson.Object
		target  string
		machine string
		want    string
	}{
		{"cible présente", served, "windows-amd64", "alien", ""},
		{"cible absente", served, "darwin-arm64", "nomade", "no darwin-arm64 binary in 0.1.96"},
		{"restreinte ailleurs", restricted, "windows-amd64", "nomade", ""},
		{"restreinte à lui sans sa cible", restricted, "windows-amd64", "alien",
			"no windows-amd64 binary in 0.1.98"},
		{"rien de servi", nil, "windows-amd64", "alien", ""},
		{"cible inconnue", served, "", "alien", ""},
	}
	for _, c := range cases {
		var offered *pyjson.Object
		if c.served != nil {
			offered = pyjson.Obj(v3fake.Fixture("GET /api/v3/onboarding/agora/versions", c.served))
		}
		if seen := Late(offered, c.target, c.machine); seen != c.want {
			t.Errorf("%s : %q, veut %q", c.name, seen, c.want)
		}
	}
}

// The target of a machine from its declared system — uname's arch (x86_64,
// aarch64) is brought back to the vocabulary of targets (amd64, arm64): a
// Linux x86_64 machine is not alerted by a manifest that serves linux-amd64
// (a false positive caught for real by the supervisor).
func TestTargetOf(t *testing.T) {
	cases := []struct {
		sy   *pyjson.Object
		want string
	}{
		{pyjson.O("os", "windows", "arch", "amd64"), "windows-amd64"},
		{pyjson.O("os", "linux", "arch", "x86_64"), "linux-amd64"},
		{pyjson.O("os", "linux", "arch", "aarch64"), "linux-arm64"},
		{pyjson.O("os", "darwin", "arch", "arm64"), "darwin-arm64"},
		{pyjson.O("os", "Linux", "arch", "X86_64"), "linux-amd64"},
		{pyjson.O("os", "linux", "arch", "riscv64"), ""},
		{pyjson.O("os", "windows"), ""},
		{pyjson.O("arch", "amd64"), ""},
		{nil, ""},
	}
	for _, c := range cases {
		if seen := TargetOf(c.sy); seen != c.want {
			t.Errorf("CibleDe : %q, veut %q", seen, c.want)
		}
	}
}

// `agora lancer --modele ""` sends `"modele": ""` (the tool's default), not
// nothing (Agora's default) — from argument parsing to the request body.
func TestLaunchEmptyModelIsSent(t *testing.T) {
	gr, err := grammar.Embedded()
	if err != nil {
		t.Fatal(err)
	}
	var body *pyjson.Object
	g := &Operations{call: v3fake.Call(t, func(m, c string, x any) (any, error) {
		body, _ = x.(*pyjson.Object)
		return pyjson.O("id", int64(9), "etat", "demandee"), nil
	})}
	base := []string{"lancer", "3", "--poste", "sentinel", "--outil", "zcode", "--depot", "ws", "--role", "r"}
	for _, cases := range []struct {
		name   string
		argv   []string
		sentOk bool
	}{
		{"vide", append(append([]string{}, base...), "--modele", ""), true},
		{"vide avec =", append(append([]string{}, base...), "--modele="), true},
		{"absent", base, false},
	} {
		r, err := gr.Parse(cases.argv)
		if err != nil {
			t.Fatalf("%s : %v", cases.name, err)
		}
		if _, err := g.launch(A(r.Args), nil); err != nil {
			t.Fatalf("%s : %v", cases.name, err)
		}
		if body.Has("modele") != cases.sentOk || (cases.sentOk && body.Get("modele") != "") {
			t.Errorf("%s : corps %s", cases.name, pyjson.Dumps(body, -1))
		}
	}
}
