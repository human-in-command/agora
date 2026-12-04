package cursor

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agora/connector/internal/contract"
	"agora/connector/internal/hooks"
	"agora/connector/internal/pyjson"
)

// The real inputs of the hooks, measured on a Windows machine (specification
// §3): the IDE prefixes its JSON with a BOM and gives workspace_roots as a URI
// (`/c:/…`); the interactive CLI, without BOM, as a Windows path and with a dated
// version.
const (
	ideConv = "6f1c2a1e-0d3b-4c55-9a52-3f0b7d1e8a10"

	ideStartInput = "\xef\xbb\xbf" + `{"conversation_id":"` + ideConv + `","generation_id":"","model":"grok-4.7-high",` +
		`"model_id":"grok-4.7","model_params":[{"id":"context","value":"256k"},{"id":"reasoning_effort","value":"high"},` +
		`{"id":"fast","value":"false"}],"is_background_agent":false,"composer_mode":"agent","session_id":"` + ideConv + `",` +
		`"hook_event_name":"sessionStart","cursor_version":"3.24.9","workspace_roots":["/c:/Sources/Loudsi/ControlWindows"],` +
		`"user_email":"x@example.com","transcript_path":null}`

	idePromptInput = "\xef\xbb\xbf" + `{"conversation_id":"` + ideConv + `","generation_id":"0b9c1d2e-3f40-4152-8637-48495a5b6c7d",` +
		`"session_id":"` + ideConv + `","hook_event_name":"beforeSubmitPrompt","cursor_version":"3.24.9",` +
		`"workspace_roots":["/c:/Sources/Loudsi/ControlWindows"],"prompt":"bonjour","attachments":[]}`

	ideStopInput = "\xef\xbb\xbf" + `{"conversation_id":"` + ideConv + `","generation_id":"0b9c1d2e-3f40-4152-8637-48495a5b6c7d",` +
		`"session_id":"` + ideConv + `","hook_event_name":"stop","cursor_version":"3.24.9","status":"completed",` +
		`"loop_count":0,"input_tokens":1200,"output_tokens":80,"cache_read_tokens":0,"cache_write_tokens":0,` +
		`"workspace_roots":["/c:/Sources/Loudsi/ControlWindows"]}`

	cliStartInput = `{"conversation_id":"9a8b7c6d-1111-4222-8333-944455556666","generation_id":"9a8b7c6d-1111-4222-8333-944455556666",` +
		`"model":"composer-2.5-fast","is_background_agent":false,"session_id":"9a8b7c6d-1111-4222-8333-944455556666",` +
		`"hook_event_name":"sessionStart","cursor_version":"2026.05.20-2b5dd59","workspace_roots":["C:\\Users\\clara"],` +
		`"user_email":"x@example.com","transcript_path":null}`
)

// environment inherited from a Claude Code session (spec §3, "Héritage").
var inheritedEnv = []string{
	"AGORA_SESSION_ID=42", "AGORA_SESSION_CODE=sentinel-control-claude", "AGORA_REPO=sentinel-control",
	"AGORA_ROLE=chef", "CLAUDECODE=1", "CLAUDE_CODE_SESSION_ID=abc", "CURSOR_PROJECT_DIR=C:\\ailleurs",
	"CURSOR_VERSION=3.24.9",
}

func newTrialIDE(t *testing.T) (*IDE, *fakeMachine) {
	m := alienCursor()
	i := NewIDE(m, nil, nil)
	i.mailboxes = t.TempDir()
	i.parent = func() int { return 300 }
	return i, m
}

func execute(t *testing.T, i *IDE, evt, entry string, environ []string, svc contract.ShimService) map[string]any {
	t.Helper()
	var output, errs bytes.Buffer
	if code := i.Run(evt, []byte(entry), environ, svc, &output, &errs); code != 0 {
		t.Fatalf("%s : code %d", evt, code)
	}
	var v map[string]any
	if err := json.Unmarshal(output.Bytes(), &v); err != nil {
		t.Fatalf("%s : la sortie doit être un objet JSON, %q (%v ; erreurs %q)", evt, output.String(), err, errs.String())
	}
	return v
}

func TestNormalizeRoot(t *testing.T) {
	cases := []struct{ goos, raw, expected string }{
		{"windows", "/c:/Sources/Loudsi/ControlWindows", `C:\Sources\Loudsi\ControlWindows`},
		{"windows", `C:\Users\clara`, `C:\Users\clara`},
		{"windows", `c:\Sources\Loudsi\ControlWindows\`, `C:\Sources\Loudsi\ControlWindows`},
		{"windows", "/c%3A/Sources/x", `C:\Sources\x`},
		{"windows", "file:///d:/projets/p", `D:\projets\p`},
		{"windows", "/c:/", `C:\`},
		{"linux", "/home/clara/p/", "/home/clara/p"},
		{"darwin", "/Users/clara/p", "/Users/clara/p"},
		{"linux", "  ", ""},
	}
	for _, c := range cases {
		if got := NormalizeRoot(c.raw, c.goos); got != c.expected {
			t.Errorf("%s %q : %q, attendu %q", c.goos, c.raw, got, c.expected)
		}
	}
}

func TestDatedCLIVersion(t *testing.T) {
	if !IsCLIVersion("2026.05.20-2b5dd59") {
		t.Error("version de la CLI non reconnue")
	}
	for _, v := range []string{"3.24.9", "3.19.7", "", "2026.05.20"} {
		if IsCLIVersion(v) {
			t.Errorf("%q pris pour la CLI", v)
		}
	}
}

func TestIsCursorProcess(t *testing.T) {
	yes := [][]string{
		{`C:\Users\clara\AppData\Local\Programs\cursor\Cursor.exe`, "--type=utility"},
		{"/Applications/Cursor.app/Contents/MacOS/Cursor"},
		{"/tmp/.mount_CursorX/cursor", "--no-sandbox"},
		{"/Applications/Cursor.app/Contents/Frameworks/Cursor Helper (Plugin).app/Contents/MacOS/Cursor Helper (Plugin)"},
	}
	no := [][]string{{}, {"powershell.exe"}, {`C:\Users\clara\AppData\Local\cursor-agent\versions\x\node.exe`, "index.js"},
		{"/usr/bin/cursor-agent"}}
	for _, a := range yes {
		if !IsCursorProcess(a) {
			t.Errorf("%q non reconnu", a)
		}
	}
	for _, a := range no {
		if IsCursorProcess(a) {
			t.Errorf("%q pris pour Cursor", a)
		}
	}
}

func TestMainCursorPID(t *testing.T) {
	if p := pidCursor(alienCursor(), 300); p != 100 {
		t.Fatalf("pid %d, attendu le Cursor.exe principal (100)", p)
	}
	if p := pidCursor(&fakeMachine{name: "windows", argv: map[int][]string{300: {"powershell.exe"}},
		parents: map[int]int{300: 1}}, 300); p != 0 {
		t.Fatalf("pid %d sans Cursor dans l'ascendance", p)
	}
}

// -- hooks.json ---------------------------------------------------------------------------

const windowsBin = `C:\Users\clara\.agora\bin\agora.exe`

func readJSON(t *testing.T, path string) *pyjson.Object {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	v, err := pyjson.Load(b)
	if err != nil {
		t.Fatal(err)
	}
	return pyjson.Obj(v)
}

func commands(t *testing.T, r *pyjson.Object, evt string) []string {
	t.Helper()
	var out []string
	for _, x := range pyjson.List(pyjson.Obj(r.Get("hooks")).Get(evt)) {
		out = append(out, pyjson.Str(pyjson.Obj(x).Get("command")))
	}
	return out
}

func TestCursorHooksCommands(t *testing.T) {
	h := CursorHooks(windowsBin, "windows")
	expectedSet := map[string]string{"sessionStart": "demarrer", "beforeSubmitPrompt": "invite", "postToolUse": "apres-outil", "stop": "stop"}
	if len(h) != len(expectedSet) {
		t.Fatalf("%d hooks", len(h))
	}
	for _, x := range h {
		evt := expectedSet[x.Event]
		if x.Command != `& 'C:\Users\clara\.agora\bin\agora.exe' cale cursor-ide `+evt {
			t.Errorf("%s : %q (powershell lance le hook : un chemin cité doit être appelé par &)", x.Event, x.Command)
		}
		if !hooks.IsOurs(x.Command) {
			t.Errorf("%q non reconnue comme nôtre", x.Command)
		}
	}
	if c := CursorHooks("/home/clara/.agora/bin/agora", "linux")[0].Command; c != "/home/clara/.agora/bin/agora cale cursor-ide demarrer" {
		t.Errorf("linux : %q", c)
	}
}

func TestHooksJSONMergedNeverOverwritten(t *testing.T) {
	d := t.TempDir()
	path := filepath.Join(d, "hooks.json")
	before := `{
  "version": 1,
  "hooks": {
    "stop": [{"command": "C:\\Users\\clara\\scripts\\notifier.ps1", "timeout": 5}],
    "afterFileEdit": [{"command": "prettier --write"}]
  },
  "autre": {"garde": true}
}`
	if err := os.WriteFile(path, []byte(before), 0o600); err != nil {
		t.Fatal(err)
	}
	f := CursorFile(d)
	backup := filepath.Join(d, "sauvegardes")
	l, err := f.InstallHooks(CursorHooks(windowsBin, "windows"), backup)
	if err != nil || !strings.Contains(l, "installed") || !strings.Contains(l, "backup") {
		t.Fatalf("pose : %q, %v", l, err)
	}
	r := readJSON(t, path)
	if pyjson.Str(r.Get("version")) != "1" || !pyjson.Truthy(pyjson.Obj(r.Get("autre")).Get("garde")) {
		t.Fatalf("le reste du fichier doit rester : %s", pyjson.Dumps(r, -1))
	}
	stop := commands(t, r, "stop")
	if len(stop) != 2 || stop[0] != `C:\Users\clara\scripts\notifier.ps1` || !strings.HasSuffix(stop[1], "cale cursor-ide stop") {
		t.Fatalf("stop : %q (celui de Clara d'abord, le nôtre ajouté)", stop)
	}
	if c := commands(t, r, "afterFileEdit"); len(c) != 1 || c[0] != "prettier --write" {
		t.Fatalf("afterFileEdit : %q", c)
	}
	for _, evt := range []string{"sessionStart", "beforeSubmitPrompt", "postToolUse"} {
		if c := commands(t, r, evt); len(c) != 1 || !hooks.IsOurs(c[0]) {
			t.Fatalf("%s : %q", evt, c)
		}
	}
	if s := f.VerifyHooks(CursorHooks(windowsBin, "windows")); s != "" {
		t.Fatalf("vérification : %q", s)
	}
	// Setting again: nothing changes.
	if l, err := f.InstallHooks(CursorHooks(windowsBin, "windows"), backup); err != nil || !strings.Contains(l, "already in place") {
		t.Fatalf("repose : %q, %v", l, err)
	}
	// Another binary: replaced in place, no duplicate.
	other := `D:\outils\.agora\bin\agora.exe`
	if _, err := f.InstallHooks(CursorHooks(other, "windows"), backup); err != nil {
		t.Fatal(err)
	}
	r = readJSON(t, path)
	if stop := commands(t, r, "stop"); len(stop) != 2 || !strings.Contains(stop[1], `D:\outils`) {
		t.Fatalf("stop après changement de binaire : %q", stop)
	}
	// Removal: only our entries go.
	if l, err := f.InstallHooks(nil, backup); err != nil || !strings.Contains(l, "removed") {
		t.Fatalf("retrait : %q, %v", l, err)
	}
	r = readJSON(t, path)
	if stop := commands(t, r, "stop"); len(stop) != 1 || stop[0] != `C:\Users\clara\scripts\notifier.ps1` {
		t.Fatalf("stop après retrait : %q", stop)
	}
	if pyjson.Str(pyjson.Obj(pyjson.List(pyjson.Obj(r.Get("hooks")).Get("stop"))[0]).Get("timeout")) != "5" {
		t.Fatal("les réglages du hook de Clara doivent rester")
	}
	for _, evt := range []string{"sessionStart", "beforeSubmitPrompt", "postToolUse"} {
		if pyjson.Obj(r.Get("hooks")).Has(evt) {
			t.Errorf("%s doit disparaître (il ne portait que le nôtre)", evt)
		}
	}
	if c := commands(t, r, "afterFileEdit"); len(c) != 1 || !pyjson.Truthy(pyjson.Obj(r.Get("autre")).Get("garde")) {
		t.Fatalf("le reste doit rester : %s", pyjson.Dumps(r, -1))
	}
}

func TestInstallationOnly(t *testing.T) {
	if !installationOnly(pyjson.O("version", 1, "hooks", pyjson.New())) {
		t.Fatal("version 1 et hooks vides : la coquille de l'installation")
	}
	if installationOnly(pyjson.O("version", 1, "hooks", pyjson.O("stop", []any{}))) {
		t.Fatal("un événement, même vide, n'est pas la coquille")
	}
	if installationOnly(pyjson.O("version", 1, "hooks", pyjson.New(), "autre", true)) {
		t.Fatal("une autre clé reste")
	}
	if installationOnly(pyjson.O("version", 2, "hooks", pyjson.New())) {
		t.Fatal("une autre version reste")
	}
	if installationOnly(nil) {
		t.Fatal("rien")
	}
}

func TestEmptyHooksJSONDeletedOnRemoval(t *testing.T) {
	d := t.TempDir()
	f := CursorFile(d)
	backup := filepath.Join(d, "s")
	if _, err := f.InstallHooks(CursorHooks("/home/clara/.agora/bin/agora", "linux"), backup); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(f.Path); err != nil {
		t.Fatal(err)
	}
	if _, err := f.InstallHooks(nil, backup); err != nil {
		t.Fatal(err)
	}
	stripped, err := removeInstallationHooks(f.Path)
	if err != nil || !stripped {
		t.Fatalf("suppression : %v %v", stripped, err)
	}
	if _, err := os.Stat(f.Path); !os.IsNotExist(err) {
		t.Fatalf("hooks.json doit disparaître : %v", err)
	}
	// A file that carries another hook stays.
	other := filepath.Join(d, "hooks.json")
	before := `{"version": 1, "hooks": {"stop": [{"command": "notifier"}]}}`
	if err := os.WriteFile(other, []byte(before), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := f.InstallHooks(CursorHooks("/home/clara/.agora/bin/agora", "linux"), backup); err != nil {
		t.Fatal(err)
	}
	if _, err := f.InstallHooks(nil, backup); err != nil {
		t.Fatal(err)
	}
	if stripped, err := removeInstallationHooks(f.Path); err != nil || stripped {
		t.Fatalf("un hook d'ailleurs doit rester : %v %v", stripped, err)
	}
	if b, err := os.ReadFile(f.Path); err != nil || !strings.Contains(string(b), "notifier") {
		t.Fatalf("fichier gardé : %s %v", b, err)
	}
}

func TestHooksJSONMissingCreated(t *testing.T) {
	d := t.TempDir()
	f := CursorFile(d)
	if l, err := f.InstallHooks(nil, filepath.Join(d, "s")); err != nil || !strings.Contains(l, "nothing to remove") {
		t.Fatalf("retrait sans fichier : %q, %v", l, err)
	}
	if _, err := f.InstallHooks(CursorHooks(windowsBin, "windows"), filepath.Join(d, "s")); err != nil {
		t.Fatal(err)
	}
	r := readJSON(t, filepath.Join(d, "hooks.json"))
	if k := r.Keys(); len(k) != 2 || k[0] != "version" || k[1] != "hooks" || pyjson.Str(r.Get("version")) != "1" {
		t.Fatalf("fichier créé : %s", pyjson.Dumps(r, -1))
	}
}

func TestHooksJSONUnexpectedShapeNothingWritten(t *testing.T) {
	d := t.TempDir()
	path := filepath.Join(d, "hooks.json")
	before := `{"version": 1, "hooks": {"stop": {"command": "x"}}}`
	os.WriteFile(path, []byte(before), 0o600)
	if _, err := CursorFile(d).InstallHooks(CursorHooks(windowsBin, "windows"), filepath.Join(d, "s")); err == nil {
		t.Fatal("une forme inattendue doit être refusée")
	}
	if b, _ := os.ReadFile(path); string(b) != before {
		t.Fatalf("rien ne doit être écrit : %s", b)
	}
}

// -- the IDE hook shim ---------------------------------------------------------------------

func TestShimStartDeclaresByConversationID(t *testing.T) {
	i, _ := newTrialIDE(t)
	svc := &fakeService{response: map[string]any{"code": 0, "output": "Agora — tu es « controlwindows-cursor-ide »\nFiche.", "session_id": 7}}
	if v := execute(t, i, "demarrer", ideStartInput, inheritedEnv, svc); len(v) != 0 {
		t.Fatalf("sortie de sessionStart : %v", v)
	}
	if len(svc.sentOnes) != 1 || svc.commands[0] != "start" {
		t.Fatalf("une déclaration attendue : %v", svc.commands)
	}
	s := svc.sentOnes[0]
	if s.Tool != IDETool || s.Key != ideConv || s.PID != 100 || !s.WithPID || s.Source != "startup" {
		t.Fatalf("signal %+v", s)
	}
	if s.Cwd != `C:\Sources\Loudsi\ControlWindows` {
		t.Fatalf("cwd %q : workspace_roots normalisé, ni CURSOR_PROJECT_DIR ni le dossier du hook", s.Cwd)
	}
	if s.Repository != "" || s.Role != "" || s.SessionID != 0 || s.WithSessionID {
		t.Fatalf("rien d'hérité de la session Claude : %+v", s)
	}
	// The welcome sheet waits for the first turn: it goes as additional_context.
	v := execute(t, i, "invite", idePromptInput, inheritedEnv, svc)
	if c, _ := v["additional_context"].(string); !strings.Contains(c, "controlwindows-cursor-ide") {
		t.Fatalf("invite : %v", v)
	}
	if v["continue"] != true {
		t.Fatalf("invite doit laisser passer l'invite : %v", v)
	}
	if v := execute(t, i, "invite", idePromptInput, inheritedEnv, svc); len(v) != 0 {
		t.Fatalf("la fiche ne se donne qu'une fois : %v", v)
	}
	if len(svc.sentOnes) != 1 {
		t.Fatal("les hooks de tour ne parlent jamais au service")
	}
}

func TestShimStartInteractiveCLIIgnored(t *testing.T) {
	i, _ := newTrialIDE(t)
	svc := &fakeService{}
	execute(t, i, "demarrer", cliStartInput, nil, svc)
	if len(svc.sentOnes) != 0 || len(svc.journal) != 1 || !strings.Contains(svc.journal[0], "cursor-agent") {
		t.Fatalf("envoyés %d, journal %q", len(svc.sentOnes), svc.journal)
	}
}

func TestShimStartWithoutIdentityIgnored(t *testing.T) {
	cases := map[string]string{
		"sans conversation_id": `{"session_id":"x","cursor_version":"3.24.9","workspace_roots":["/c:/p"]}`,
		"entrée vide":          ``,
		"sans dossier":         `{"conversation_id":"` + ideConv + `","cursor_version":"3.24.9"}`,
	}
	for name, e := range cases {
		i, _ := newTrialIDE(t)
		svc := &fakeService{}
		// Inherited AGORA_SESSION_*: never an identity.
		execute(t, i, "demarrer", e, []string{"AGORA_SESSION_ID=42", "AGORA_SESSION_CODE=c"}, svc)
		if len(svc.sentOnes) != 0 || len(svc.journal) != 1 || !strings.HasPrefix(svc.journal[0], "hook ignored: ") {
			t.Errorf("%s : envoyés %d, journal %q", name, len(svc.sentOnes), svc.journal)
		}
	}
}

func TestShimStartWithoutCursorInAncestry(t *testing.T) {
	i, _ := newTrialIDE(t)
	i.parent = func() int { return 50 }
	svc := &fakeService{}
	execute(t, i, "demarrer", ideStartInput, nil, svc)
	if len(svc.sentOnes) != 0 || len(svc.journal) != 1 || !strings.Contains(svc.journal[0], "Cursor") {
		t.Fatalf("envoyés %d, journal %q", len(svc.sentOnes), svc.journal)
	}
}

func TestShimTurnWithoutMailboxReturnsEmptyObject(t *testing.T) {
	i, _ := newTrialIDE(t)
	for _, c := range []struct{ evt, entry string }{{"invite", idePromptInput}, {"apres-outil", idePromptInput}, {"stop", ideStopInput}} {
		if v := execute(t, i, c.evt, c.entry, nil, &fakeService{}); len(v) != 0 {
			t.Errorf("%s : %v", c.evt, v)
		}
	}
}

// -- IDE delivery ------------------------------------------------------------------------

func openIDEDelivery(t *testing.T, i *IDE) *ideDelivery {
	t.Helper()
	s, no := i.LocalSession(contract.SessionRef{SessionKey: ideConv, PID: func() *int { p := 100; return &p }()})
	if no != nil {
		t.Fatalf("session : %s", no.Reason)
	}
	liv, err := i.OpenDelivery(s, contract.Signal{Tool: IDETool, Key: ideConv, PID: 100, WithPID: true,
		SessionID: 7, WithSessionID: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { liv.Close() })
	return liv.(*ideDelivery)
}

func TestIDEDeliveryByStopAndPostToolUse(t *testing.T) {
	i, m := newTrialIDE(t)
	writeSession(mailboxOf(i.mailboxes, ideConv), "controlwindows-cursor-ide")
	l := openIDEDelivery(t, i)
	if err := l.Deliver("[fil 12] clara : tu peux relire ?", map[string]any{"id": "m-81"}); err != nil {
		t.Fatal(err)
	}
	if err := l.Deliver("[fil 12] clara : merci", map[string]any{"id": "m-82"}); err != nil {
		t.Fatal(err)
	}
	// Dropped again (same id): never duplicated.
	l.Deliver("[fil 12] clara : tu peux relire ?", map[string]any{"id": "m-81"})
	v := execute(t, i, "stop", ideStopInput, nil, &fakeService{})
	f, _ := v["followup_message"].(string)
	if strings.Count(f, "tu peux relire") != 1 || !strings.Contains(f, "merci") ||
		strings.Index(f, "relire") > strings.Index(f, "merci") {
		t.Fatalf("followup_message : %q", f)
	}
	if !strings.Contains(f, "agora -s controlwindows-cursor-ide") {
		t.Fatalf("l'identité de la conversation doit être rappelée : %q", f)
	}
	l.collected()
	if e := l.Entered(); len(e) != 2 || e[0] != "m-81" || e[1] != "m-82" {
		t.Fatalf("entrées %q", e)
	}
	if v := execute(t, i, "stop", ideStopInput, nil, &fakeService{}); len(v) != 0 {
		t.Fatalf("plus rien à livrer : %v", v)
	}
	l.Deliver("[fil 12] clara : encore une", map[string]any{"id": "m-83"})
	v = execute(t, i, "apres-outil", idePromptInput, nil, &fakeService{})
	if c, _ := v["additional_context"].(string); !strings.Contains(c, "encore une") {
		t.Fatalf("postToolUse : %v", v)
	}
	// Polling: the Cursor window.
	if ok, _, _ := l.Pulse(); !ok {
		t.Fatal("Cursor vivant")
	}
	m.liveOnes[100] = false
	if ok, why, end := l.Pulse(); ok || end || !strings.Contains(why, "Cursor") {
		t.Fatalf("Cursor fermé : %v %q %v", ok, why, end)
	}
}

func TestIDEDeliveryUnsubscribedNothingGoesOut(t *testing.T) {
	i, _ := newTrialIDE(t)
	l := openIDEDelivery(t, i)
	l.Deliver("x", map[string]any{"id": "m-1"})
	v := execute(t, i, "stop", ideStopInput, nil, &fakeService{unsubscribedSet: map[string]bool{ideConv: true}})
	if len(v) != 0 {
		t.Fatalf("désabonnée : %v", v)
	}
}

func TestIDESeveralConversationsPerWindow(t *testing.T) {
	i, _ := newTrialIDE(t)
	if !i.MultipleSessionsPerProcess() {
		t.Fatal("une fenêtre Cursor porte plusieurs conversations : le pid ne désigne pas la session")
	}
	if listener, ack, footer := contract.Properties(i); listener || !ack || !footer {
		t.Fatalf("propriétés %v %v %v", listener, ack, footer)
	}
}
