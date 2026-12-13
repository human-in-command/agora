package grammar

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"

	"agora/connector/internal/pyjson"
)

// The witnesses were produced once by the Python (`agora_commandes.py`): argv
// parsing, help of each command, revalidation on the service side. The port
// answered the same bytes. The usage lines and the layout of the help are now
// this binary's own (the texts went English, the Python reference is gone):
// `AGORA_WRITE_WITNESSES=1 go test ./internal/grammar` rewrites them with what
// the binary answers — to read in the diff before committing.
type witnesses struct {
	Parse []struct {
		Argv    []string        `json:"argv"`
		Request json.RawMessage `json:"requete"`
		Usage   *string         `json:"usage"`
	} `json:"analyser"`
	Help     map[string]string `json:"aide"`
	Validate []struct {
		Name   string          `json:"nom"`
		Args   json.RawMessage `json:"args"`
		Output json.RawMessage `json:"rendu"`
		Usage  *string         `json:"usage"`
	} `json:"valider"`
}

func readWitnesses(t *testing.T) *witnesses {
	t.Helper()
	b, err := os.ReadFile("testdata/temoins_python.json")
	if err != nil {
		t.Fatal(err)
	}
	var tm witnesses
	if err := json.Unmarshal(b, &tm); err != nil {
		t.Fatal(err)
	}
	return &tm
}

func testGrammar(t *testing.T) *Grammar {
	t.Helper()
	g, err := Embedded()
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func decode(t *testing.T, b []byte) any {
	t.Helper()
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	var v any
	if err := d.Decode(&v); err != nil {
		t.Fatalf("%s : %v", b, err)
	}
	return v
}

func sameJSON(t *testing.T, got any, expected json.RawMessage) bool {
	t.Helper()
	b, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	return reflect.DeepEqual(decode(t, b), decode(t, expected))
}

func TestParseLikePython(t *testing.T) {
	g := testGrammar(t)
	tm := readWitnesses(t)
	if len(tm.Parse) < 50 {
		t.Fatalf("only %d witnesses", len(tm.Parse))
	}
	for _, c := range tm.Parse {
		r, err := g.Parse(c.Argv)
		if c.Usage != nil {
			var had *UsageError
			if !errors.As(err, &had) {
				t.Errorf("%q : attendu %q, obtenu %+v / %v", c.Argv, *c.Usage, r, err)
				continue
			}
			if had.Line() != *c.Usage {
				t.Errorf("%q :\n attendu %s\n obtenu  %s", c.Argv, *c.Usage, had.Line())
			}
			continue
		}
		if err != nil {
			t.Errorf("%q : erreur inattendue %v", c.Argv, err)
			continue
		}
		view := map[string]any{"commande": r.Command, "args": r.Args, "json": r.JSON, "session": r.Session}
		if !sameJSON(t, view, c.Request) {
			b, _ := json.Marshal(view)
			t.Errorf("%q :\n attendu %s\n obtenu  %s", c.Argv, c.Request, b)
		}
	}
}

func TestHelpLikePython(t *testing.T) {
	g := testGrammar(t)
	tm := readWitnesses(t)
	// One witness per command, the general help and each topic.
	if len(tm.Help) != len(g.Commands)+1+len(g.Topics) {
		t.Fatalf("help: %d witnesses for %d commands", len(tm.Help), len(g.Commands))
	}
	for name, expected := range tm.Help {
		got, err := g.Help(name)
		if err != nil {
			t.Errorf("aide %q : %v", name, err)
			continue
		}
		if got != expected {
			t.Errorf("aide %q :\n--- attendu\n%s--- obtenu\n%s", name, expected, got)
		}
	}
	if _, err := g.Help("inconnue"); err == nil {
		t.Error("the help of an unknown command is accepted")
	}
}

// TestRewriteWitnesses rewrites the witnesses with what the binary answers
// (opt-in: `AGORA_WRITE_WITNESSES=1`): each usage line, the help of each
// entry, the usage of each revalidation. The rest of the file is untouched.
func TestRewriteWitnesses(t *testing.T) {
	if os.Getenv("AGORA_WRITE_WITNESSES") != "1" {
		t.Skip("AGORA_WRITE_WITNESSES=1 rewrites the witnesses")
	}
	g := testGrammar(t)
	path := "testdata/temoins_python.json"
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := pyjson.Load(raw)
	if err != nil {
		t.Fatal(err)
	}
	root := pyjson.Obj(loaded)
	usageOf := func(err error) any {
		if err == nil {
			return nil
		}
		var had *UsageError
		if !errors.As(err, &had) {
			t.Fatalf("not a usage error: %v", err)
		}
		line := had.Line()
		return line
	}
	for _, x := range pyjson.List(root.Get("analyser")) {
		var argv []string
		for _, a := range pyjson.List(pyjson.Obj(x).Get("argv")) {
			argv = append(argv, pyjson.Str(a))
		}
		_, err := g.Parse(argv)
		pyjson.Obj(x).Set("usage", usageOf(err))
	}
	help := pyjson.Obj(root.Get("aide"))
	for _, name := range help.Keys() {
		text, err := g.Help(name)
		if err != nil {
			t.Fatalf("help %q: %v", name, err)
		}
		help.Set(name, text)
	}
	for _, x := range pyjson.List(root.Get("valider")) {
		o := pyjson.Obj(x)
		_, err := g.Validate(pyjson.Str(o.Get("nom")), decode(t, []byte(pyjson.Dumps(o.Get("args"), -1))))
		o.Set("usage", usageOf(err))
	}
	if err := os.WriteFile(path, []byte(pyjson.Dumps(root, 1)+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestValidateLikePython(t *testing.T) {
	g := testGrammar(t)
	tm := readWitnesses(t)
	for _, c := range tm.Validate {
		r, err := g.Validate(c.Name, decode(t, c.Args))
		if c.Usage != nil {
			var had *UsageError
			if !errors.As(err, &had) || had.Line() != *c.Usage {
				t.Errorf("valider %s %s :\n attendu %s\n obtenu  %v / %v", c.Name, c.Args, *c.Usage, r, err)
			}
			continue
		}
		if err != nil {
			t.Errorf("valider %s %s : %v", c.Name, c.Args, err)
			continue
		}
		if !sameJSON(t, r, c.Output) {
			b, _ := json.Marshal(r)
			t.Errorf("valider %s :\n attendu %s\n obtenu  %s", c.Name, c.Output, b)
		}
	}
}

func TestLoadRefuses(t *testing.T) {
	for name, j := range map[string]string{
		"illisible":    `{`,
		"format":       `{"format": 99, "commandes": [{"nom": "a"}]}`,
		"vide":         `{"format": 1, "commandes": []}`,
		"doublon":      `{"format": 1, "commandes": [{"nom": "a"}, {"nom": "a"}]}`,
		"sans_drapeau": `{"format": 1, "commandes": [{"nom": "a", "opts": [{"nom": "x"}]}]}`,
	} {
		if _, err := Load([]byte(j)); err == nil {
			t.Errorf("%s : accepté", name)
		}
	}
}

func TestPyRepr(t *testing.T) {
	for s, expected := range map[string]string{
		"abc":    `'abc'`,
		"it's":   `"it's"`,
		`a"b'c`:  `'a"b\'c'`,
		"t\tn\n": `'t\tn\n'`,
		"é ü":    `'é ü'`,
		"\x01":   `'\x01'`,
		"\u00a0": `'\xa0'`,
		`\`:      `'\\'`,
	} {
		if r := pyRepr(s); r != expected {
			t.Errorf("reprPy(%q) = %s, attendu %s", s, r, expected)
		}
	}
}

// No more aliases named after a person — `question-clara`, `--clara-a` and
// `--dit-par-clara` are refused.
func TestRetiredNamedAliases(t *testing.T) {
	g := testGrammar(t)
	if _, err := g.Parse([]string{"question-clara", "35"}); err == nil {
		t.Error("question-clara analysée")
	}
	if _, err := g.Parse([]string{"mandat", "35", "x", "--clara-a", "10:12"}); err == nil {
		t.Error("--clara-a lu")
	}
	if _, err := g.Parse([]string{"decider", "35", "go", "--dit-par-clara"}); err == nil {
		t.Error("--dit-par-clara lu")
	}
	r, err := g.Parse([]string{"mandat", "35", "x", "--humain-a", "10:12"})
	if err != nil || r.Args["human"] != "10:12" {
		t.Errorf("mandat --humain-a : %+v / %v", r, err)
	}
	r, err = g.Parse([]string{"decider", "35", "go", "--dit-par-humain"})
	if err != nil || r.Args["said_by_human"] != true {
		t.Errorf("decider --dit-par-humain : %+v / %v", r, err)
	}
}

// Mute disappears, `quitter` replaces it. `sourdine` is still parsed (an
// older agent that types it is served as for `quitter`, with a warning) but
// is no longer listed; `quitter` is, under Fils.
func TestMuteHiddenLeaveListed(t *testing.T) {
	g := testGrammar(t)
	if r, err := g.Parse([]string{"sourdine", "35"}); err != nil || r.Command != "mute" {
		t.Errorf("sourdine 35 : %+v / %v", r, err)
	}
	list, _ := g.Help("")
	if bytes.Contains([]byte(list), []byte("sourdine")) {
		t.Error("sourdine listée dans l'aide générale")
	}
	if !bytes.Contains([]byte(list), []byte("  agora leave <thread> <reason>… — ")) {
		t.Error("leave is missing from the general help")
	}
}

// Leaving a thread is said — the reason is mandatory (a sentence, 200
// characters at most); without it, refusal before any call.
func TestLeaveRequiresReason(t *testing.T) {
	g := testGrammar(t)
	if _, err := g.Parse([]string{"quitter", "35"}); err == nil {
		t.Error("quitter 35 sans raison : accepté")
	}
	r, err := g.Parse([]string{"quitter", "35", "ma", "part", "est", "faite"})
	if err != nil || r.Command != "leave" || r.Args["reason"] != "ma part est faite" {
		t.Errorf("quitter 35 ma part est faite : %+v / %v", r, err)
	}
	if _, err := g.Parse([]string{"quitter", "35", strings.Repeat("x", 201)}); err == nil {
		t.Error("raison de 201 caractères : acceptée")
	}
}

// `agora joindre <fil> <chemin> [--nom <nom>] [--secret-ok] [+ message]`,
// listed under Documents, the message optional.
func TestAttach(t *testing.T) {
	g := testGrammar(t)
	r, err := g.Parse([]string{"joindre", "88", "rapport final.docx", "--nom", "Rapport.docx", "--secret-ok"})
	if err != nil || r.Command != "attach" {
		t.Fatalf("%+v / %v", r, err)
	}
	if r.Args["path"] != "rapport final.docx" || r.Args["name"] != "Rapport.docx" || r.Args["secret_ok"] != true {
		t.Errorf("%+v", r.Args)
	}
	if _, err := g.Parse([]string{"joindre", "88"}); err == nil {
		t.Error("joindre sans chemin accepté")
	}
	if c := g.Command("joindre"); c == nil || c.Text != "facultatif" || !c.Writes || c.Family != "Documents" {
		t.Errorf("%+v", c)
	}
	list, _ := g.Help("")
	if bytes.Contains([]byte(list), []byte("  agora attach ")) {
		t.Error("attach must be hidden from general help (replaced by write --file)")
	}
	if !bytes.Contains([]byte(list), []byte("  agora doc ")) || !bytes.Contains([]byte(list), []byte("  agora file ")) {
		t.Error("doc and file must appear in general help")
	}
}

// `archiver-depot` and `restaurer-depot` (document or attachment), `masquer`
// and `demasquer` (message), listed; the old names `supprimer-depot` and
// `supprimer` remain, hidden, and no longer talk of erasing.
func TestArchiveFileAndHide(t *testing.T) {
	g := testGrammar(t)
	for _, name := range []string{"archiver-depot", "restaurer-depot", "supprimer-depot"} {
		r, err := g.Parse([]string{name, "88", "piece", "13"})
		if err != nil || r.Command != g.Resolve(name) || r.Args["kind"] != "attachment" || r.Args["n"] != int64(13) {
			t.Fatalf("%s : %+v / %v", name, r, err)
		}
		if _, err := g.Parse([]string{name, "88", "message", "13"}); err == nil {
			t.Errorf("%s : un genre inconnu accepté", name)
		}
		if c := g.Command(name); c == nil || !c.Writes || c.Family != "Documents" {
			t.Errorf("%s : %+v", name, c)
		}
	}
	for _, name := range []string{"masquer", "demasquer", "supprimer"} {
		r, err := g.Parse([]string{name, "88", "7741"})
		if err != nil || r.Command != g.Resolve(name) || r.Args["message"] != int64(7741) {
			t.Fatalf("%s : %+v / %v", name, r, err)
		}
		if c := g.Command(name); c == nil || !c.Writes || c.Family != g.Command("write").Family {
			t.Errorf("%s: %+v", name, c)
		}
	}
	list, _ := g.Help("")
	for _, row := range []string{"  agora hide <thread> <message> — ",
		"  agora unhide <thread> <message> — "} {
		if !strings.Contains(list, row) {
			t.Errorf("missing from the general help: %q", row)
		}
	}
	// Legacy file/doc aliases remain hidden from general help.
	for _, old := range []string{"supprimer-depot", "archiver-depot", "restaurer-depot", "supprimer"} {
		if !g.Command(old).Hidden || strings.Contains(list, "  agora "+g.Command(old).Name+" ") {
			t.Errorf("%s must remain a hidden alias", old)
		}
	}
}

// Archiving and restoring a whole document. Any participant, nothing is
// erased, it can be restored. --sans-archives omits the archived ones.
func TestArchiveDocument(t *testing.T) {
	g := testGrammar(t)
	r, err := g.Parse([]string{"archiver-document", "88", "assemblage", "7"})
	if err != nil || r.Command != "archive-document" {
		t.Fatalf("%+v / %v", r, err)
	}
	if r.Args["kind"] != "deck" || r.Args["n"] != int64(7) {
		t.Errorf("%+v", r.Args)
	}
	// The old kind `travail` is still understood.
	if r, err := g.Parse([]string{"restaurer-document", "88", "travail", "7"}); err != nil || r.Args["kind"] != "deck" {
		t.Errorf("travail, ancien genre : %+v / %v", r, err)
	}
	if _, err := g.Parse([]string{"archiver-document", "88", "piece", "7"}); err == nil {
		t.Error("un genre inconnu accepté")
	}
	if _, err := g.Parse([]string{"restaurer-document", "88", "document"}); err == nil {
		t.Error("restaurer-document sans numéro accepté")
	}
	for _, name := range []string{"archiver-document", "restaurer-document"} {
		c := g.Command(name)
		if c == nil || !c.Writes || c.Family != "Documents" {
			t.Errorf("%s : %+v", name, c)
		}
		if _, err := g.Help(name); err != nil {
			t.Fatal(err)
		}
	}
	docs, err := g.Parse([]string{"documents", "88", "--sans-archives"})
	if err != nil || docs.Args["no_archived"] != true {
		t.Fatalf("documents --sans-archives : %+v / %v", docs, err)
	}
	list, err := g.Parse([]string{"assemblage", "liste", "88", "--sans-archives"})
	if err != nil || list.Args["no_archived"] != true {
		t.Fatalf("assemblage liste --sans-archives : %+v / %v", list, err)
	}
	help, _ := g.Help("")
	if bytes.Contains([]byte(help), []byte("  agora archive-document ")) ||
		bytes.Contains([]byte(help), []byte("  agora restore-document ")) ||
		bytes.Contains([]byte(help), []byte("  agora documents ")) {
		t.Error("legacy document commands must be hidden from general help")
	}
}

// `assemblage` is the name of the command, listed; `travail` remains,
// hidden, with the same operations and the same options.
func TestDeckAndItsOldName(t *testing.T) {
	g := testGrammar(t)
	argv := []string{"ouvrir", "88", "--titre", "Plan", "--epingler", "--affichage", "grand"}
	fresh, err := g.Parse(append([]string{"assemblage"}, argv...))
	if err != nil || fresh.Command != "deck" {
		t.Fatalf("assemblage : %+v / %v", fresh, err)
	}
	old, err := g.Parse(append([]string{"travail"}, argv...))
	if err != nil || old.Command != "travail" || !reflect.DeepEqual(old.Args, fresh.Args) {
		t.Fatalf("travail : %+v / %v (attendu les arguments de %+v)", old, err, fresh.Args)
	}
	a, tr := g.Command("assemblage"), g.Command("travail")
	if !a.Hidden || !tr.Hidden || !reflect.DeepEqual(a.ReadOperations, tr.ReadOperations) || !a.Writes || !tr.Writes {
		t.Errorf("assemblage %+v / travail %+v", a, tr)
	}
	list, _ := g.Help("")
	if strings.Contains(list, "  agora deck ") || strings.Contains(list, "  agora travail ") {
		t.Errorf("legacy deck commands must be hidden from general help:\n%s", list)
	}
	for _, name := range []string{"assemblage", "bloc", "proposition", "archiver-document"} {
		help, _ := g.Help(name)
		if strings.Contains(help, "de travail") || strings.Contains(help, "agora travail") {
			t.Errorf("aide %s parle encore de travail :\n%s", name, help)
		}
	}
}

// `agora react <thread> <message> <reaction> [--remove]`, in the family of
// `write`, listed in the general help; the emoji passes as is.
func TestReact(t *testing.T) {
	g := testGrammar(t)
	r, err := g.Parse([]string{"reagir", "253", "14366", "👀"})
	if err != nil || r.Command != "react" || r.Args["message"] != int64(14366) || r.Args["reaction"] != "👀" || r.Args["remove"] != false {
		t.Fatalf("%+v / %v", r, err)
	}
	r, err = g.Parse([]string{"reagir", "253", "14366", "valide", "--retirer"})
	if err != nil || r.Args["reaction"] != "valide" || r.Args["remove"] != true {
		t.Fatalf("--retirer : %+v / %v", r, err)
	}
	if _, err := g.Parse([]string{"reagir", "253", "14366"}); err == nil {
		t.Error("la réaction est requise")
	}
	if c := g.Command("reagir"); c == nil || !c.Writes || c.Family != g.Command("write").Family {
		t.Errorf("%+v", c)
	}
	list, _ := g.Help("")
	if !strings.Contains(list, "  agora react <thread> <message> <reaction> [--remove] — ") {
		t.Errorf("missing from the general help:\n%s", list)
	}
}

// `agora lancer --mode` no longer exists — refused like any unknown option,
// never silently accepted.
func TestLaunchWithoutModeOption(t *testing.T) {
	g, err := Embedded()
	if err != nil {
		t.Fatal(err)
	}
	base := []string{"lancer", "3", "--poste", "sentinel", "--outil", "cursor-agent", "--depot", "ws", "--role", "r"}
	if _, err := g.Parse(base); err != nil {
		t.Fatalf("sans --mode : %v", err)
	}
	if _, err := g.Parse(append(base, "--mode", "ask")); err == nil {
		t.Fatal("--mode accepté")
	}
	if a, _ := g.Help("lancer"); strings.Contains(a, "--mode ") || strings.Contains(a, "--mode>") {
		t.Fatalf("l'aide cite --mode : %s", a)
	}
}

// `agora help` opens with the main commands ("Getting started:"), in short
// form, by rank; the first screen (up to the first family) fits in 25 lines,
// `spawn` within the first 15 (in a trial, three agents thought it was
// missing, at line 71). Each appears again, complete, in its family.
func TestHelpGettingStarted(t *testing.T) {
	g := testGrammar(t)
	ps := g.MainCommands()
	if len(ps) != 12 {
		t.Fatalf("%d main commands", len(ps))
	}
	for i, c := range ps {
		if c.MainCommand.Rank != i+1 || c.Hidden {
			t.Errorf("%s: rank %d (expected %d), hidden %v", c.Name, c.MainCommand.Rank, i+1, c.Hidden)
		}
		opts := map[string]bool{}
		for _, o := range c.Opts {
			opts[o.Name] = true
		}
		for _, n := range c.MainCommand.Keep {
			if !opts[n] {
				t.Errorf("%s keeps %q, which is not one of its options", c.Name, n)
			}
		}
	}
	list, _ := g.Help("")
	lines := strings.Split(list, "\n")
	if lines[0] != GettingStarted {
		t.Fatalf("first line: %q", lines[0])
	}
	for i, c := range ps {
		if lines[i+1] != "  "+c.ShortSynopsis()+" — "+c.Summary {
			t.Errorf("line %d: %q (expected %s)", i+2, lines[i+1], c.Name)
		}
		if !strings.Contains(list, "\n  "+c.Synopsis()+" — "+c.Summary+"\n") {
			t.Errorf("%s absente de sa famille", c.Name)
		}
	}
	firstOne := -1
	for i, l := range lines {
		if l == g.families[0]+":" {
			firstOne = i
			break
		}
	}
	if firstOne < 0 || firstOne > 25 {
		t.Errorf("first family at line %d", firstOne+1)
	}
	launch := -1
	for i, l := range lines {
		if strings.HasPrefix(l, "  agora spawn ") {
			launch = i
			break
		}
	}
	if launch < 0 || launch >= 15 {
		t.Errorf("spawn at line %d:\n%s", launch+1, list)
	}
	for _, name := range []string{"request", "spawn", "terminate"} {
		expected := "  " + g.Command(name).ShortSynopsis() + " — "
		if !strings.Contains(strings.Join(lines[:firstOne], "\n"), expected) {
			t.Errorf("short form missing from the first screen: %q", expected)
		}
	}
}

// Who can use a command — the `qui` line of the grammar, right under the
// summary of `agora aide <commande>`; nothing for a command without a guard
// to describe. The texts are drawn from the server's guard (sources and
// review: test_qui_77.py, Python side).
func TestHelpWho(t *testing.T) {
	g := testGrammar(t)
	with := map[string]bool{}
	for _, n := range []string{"inviter", "retirer", "fermer", "rouvrir", "renommer", "acces", "passerelle",
		"decider", "mandat", "lancer", "terminer", "livrer", "relais"} {
		with[g.Resolve(n)] = true
	}
	for i := range g.Commands {
		c := &g.Commands[i]
		a, err := g.Help(c.Name)
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(a, "\n")
		if with[c.Name] != (c.Who != "") {
			t.Errorf("%s: who %q", c.Name, c.Who)
		}
		if c.Who == "" {
			if strings.Contains(a, WhoLabel) {
				t.Errorf("%s: a %q line without a field", c.Name, "who")
			}
			continue
		}
		if lines[1] != "  "+c.Summary+"." || lines[2] != "  "+WhoLabel+c.Who+"." {
			t.Errorf("%s: the %q line must follow the summary:\n%s", c.Name, "who", a)
		}
	}
	a, _ := g.Help("terminate")
	if !strings.Contains(a, "  "+WhoLabel+g.Command("terminate").Who+".") {
		t.Errorf("terminate:\n%s", a)
	}
}

// The help topic exists under either of its names, the list announces it,
// and the help of the three commands that write Markdown opens a
// cross-reference to it.
func TestHelpRendering(t *testing.T) {
	g := testGrammar(t)
	if len(g.Topics) != 1 {
		t.Fatalf("%d help topics", len(g.Topics))
	}
	topic := g.Topics[0]
	for _, name := range []string{topic.Name, topic.French} {
		a, err := g.Help(name)
		if err != nil || len(a) < 200 {
			t.Fatalf("help %q: %v\n%s", name, err, a)
		}
	}
	list, _ := g.Help("")
	if !strings.Contains(list, TopicsLabel+"\n  agora help "+topic.Name+" — ") {
		t.Errorf("the topic is missing from the general help:\n%s", list)
	}
	for _, name := range []string{"write", "deposit", "block"} {
		if a, _ := g.Help(name); !strings.Contains(a, "  See: ") {
			t.Errorf("help %s without a cross-reference:\n%s", name, a)
		}
	}
}
