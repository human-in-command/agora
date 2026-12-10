package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"unicode/utf16"

	"agora/connector/internal/grammar"
)

// "déjà reçu" as measured on a Windows machine.
const (
	alreadyCP850  = "\x64\x82\x6a\x85\x20\x72\x65\x87\x75"
	alreadyCP1252 = "\x64\xe9\x6a\xe0\x20\x72\x65\xe7\x75"
	alreadyUTF8   = "déjà reçu"
)

func TestBOMRemoved(t *testing.T) {
	for _, pages := range [][]int{nil, {850}} {
		if r := decodeInput([]byte("\xef\xbb\xbf"+alreadyUTF8), pages); r != alreadyUTF8 {
			t.Errorf("pages %v : %q", pages, r)
		}
	}
	if r := decodeInput([]byte("\xef\xbb\xbf"), nil); r != "" {
		t.Errorf("BOM seul : %q", r)
	}
	// A U+FEFF in the middle of the text is not a BOM.
	if r := decodeInput([]byte("a\xef\xbb\xbfb"), nil); r != "a\ufeffb" {
		t.Errorf("milieu : %q", r)
	}
}

func TestValidUTF8Unchanged(t *testing.T) {
	for _, pages := range [][]int{nil, {850}, {437, 1252}} {
		if r := decodeInput([]byte(alreadyUTF8), pages); r != alreadyUTF8 {
			t.Errorf("pages %v : %q", pages, r)
		}
	}
}

func TestCP850(t *testing.T) {
	if r := decodeInput([]byte(alreadyCP850), []int{850}); r != alreadyUTF8 {
		t.Errorf("cp850 : %q", r)
	}
}

func TestCP437(t *testing.T) {
	if r := decodeInput([]byte(alreadyCP850), []int{437}); r != alreadyUTF8 {
		t.Errorf("cp437 : %q", r)
	}
	// 0x9b: "¢" in 437, "ø" in 850.
	if r := decodeInput([]byte("\x9b"), []int{437}); r != "¢" {
		t.Errorf("437 0x9b : %q", r)
	}
	if r := decodeInput([]byte("\x9b"), []int{850}); r != "ø" {
		t.Errorf("850 0x9b : %q", r)
	}
}

func TestCP1252(t *testing.T) {
	if r := decodeInput([]byte(alreadyCP1252), []int{1252}); r != alreadyUTF8 {
		t.Errorf("cp1252 : %q", r)
	}
	if r := decodeInput([]byte("\x80\x92"), []int{1252}); r != "€’" {
		t.Errorf("euro et apostrophe : %q", r)
	}
	if r := decodeInput([]byte("\x81"), []int{1252}); r != "�" {
		t.Errorf("octet indéfini : %q", r)
	}
}

func TestNextPage(t *testing.T) {
	// Unknown console (932), ANSI 1252: the ANSI page is used.
	if r := decodeInput([]byte(alreadyCP1252), []int{932, 1252}); r != alreadyUTF8 {
		t.Errorf("repli ANSI : %q", r)
	}
	// The console input page comes before ANSI.
	if r := decodeInput([]byte(alreadyCP850), []int{850, 1252}); r != alreadyUTF8 {
		t.Errorf("console d'abord : %q", r)
	}
}

func TestWithoutCodePageLike(t *testing.T) {
	// Linux and macOS (no page) or unknown pages: previous behaviour.
	for _, pages := range [][]int{nil, {932}, {65001}} {
		if r := decodeInput([]byte("d\xe9j"), pages); r != "d�j" {
			t.Errorf("pages %v : %q", pages, r)
		}
	}
}

func TestPlatformCodePages(t *testing.T) {
	// Only Windows has pages; elsewhere nothing changes.
	if p := entryPages(); runtime.GOOS == "windows" == (len(p) == 0) {
		t.Errorf("pagesEntree : %v", p)
	}
}

func TestFileText(t *testing.T) {
	d := t.TempDir()
	write := func(name, contents string) string {
		p := filepath.Join(d, name)
		if err := os.WriteFile(p, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	cases := map[string]struct{ contents, expected string }{
		"utf8":    {alreadyUTF8 + "\n", alreadyUTF8 + "\n"},
		"bom":     {"\xef\xbb\xbf" + alreadyUTF8, alreadyUTF8},
		"utf16":   {string(utf16le("\ufeff" + alreadyUTF8)), alreadyUTF8},
		"vide":    {"", ""},
		"1252":    {alreadyCP1252, alreadyUTF8},
		"mauvais": {"a\xffb", "a�b"},
	}
	for name, c := range cases {
		pages := []int(nil)
		if name == "1252" {
			pages = []int{1252}
		}
		got, err := readTextFile(write(name, c.contents), 1000, pages)
		if err != nil || got != c.expected {
			t.Errorf("%s : %q, %v (attendu %q)", name, got, err, c.expected)
		}
	}
	if _, err := readTextFile(filepath.Join(d, "absent"), 1000, nil); err == nil ||
		!strings.Contains(err.Error(), "absent") {
		t.Errorf("fichier absent : %v", err)
	}
	if _, err := readTextFile(write("gros", strings.Repeat("x", 11)), 10, nil); err == nil ||
		!strings.Contains(err.Error(), "too long") {
		t.Errorf("trop long : %v", err)
	}
	if _, err := readTextFile(d, 10, nil); err == nil {
		t.Errorf("dossier accepté")
	}
}

func utf16le(s string) []byte {
	var b []byte
	for _, u := range utf16.Encode([]rune(s)) {
		b = append(b, byte(u), byte(u>>8))
	}
	return b
}

// The option that reads the text from a file belongs to the commands that
// read their text from standard input; not to the others.
func TestFileInGrammar(t *testing.T) {
	g, err := grammar.Embedded()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"request", "ask", "deposit", "attach", "handoff-note", "spawn", "open"} {
		if !commandHasTextFileFlag(g, name) {
			t.Errorf("%s: no option for the text's file", name)
		}
	}
	if r, err := g.Parse([]string{"write", "35", "--file", "m.txt"}); err != nil {
		t.Errorf("parse: %+v %v", r, err)
	} else if files, ok := r.Args["file"].([]any); !ok || len(files) != 1 || files[0] != "m.txt" {
		t.Errorf("parse write --file: %+v", r.Args["file"])
	}
	if _, err := g.Parse([]string{"threads", "--file", "m.txt"}); err == nil {
		t.Errorf("threads accepts --file")
	}
}

// `block` keeps its file: it is the deposited attachment, never read as the
// text, under either of the command's names. The comparison is on the
// canonical name (it read "bloc" once the names went English: the attachment
// was lost, read as the text).
func TestBlockKeepsItsFile(t *testing.T) {
	g, err := grammar.Embedded()
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "piece.pdf")
	if err := os.WriteFile(p, []byte("the attachment's content"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, argv := range [][]string{{"block", "add", "88", "4", "--file", p}, {"bloc", "ajouter", "88", "4", "--fichier", p}} {
		r, err := g.Parse(argv)
		if err != nil {
			t.Fatalf("%q: %v", argv, err)
		}
		text, err := readText(g, g.Command(r.Command), nil, r.Args)
		if err != nil || text != nil || r.Args["file"] != p {
			t.Errorf("%q: file %v, text %v, err %v (the attachment must stay the file, never the text)", argv, r.Args["file"], text, err)
		}
	}
	// `write` keeps --file as attachments too: without a text, it is refused, and
	// says so; its text comes from --text-file, not sent to the connector.
	rWrite, err := g.Parse([]string{"write", "88", "--file", p})
	if err != nil {
		t.Fatal(err)
	}
	text, err := readText(g, g.Command("write"), nil, rWrite.Args)
	if err == nil || text != nil || !strings.Contains(err.Error(), "agora write 88 --text-file "+p) {
		t.Errorf("write --file without text: text %v, err %v", text, err)
	}
	if files, ok := rWrite.Args["file"].([]any); !ok || len(files) != 1 || files[0] != p {
		t.Errorf("write: --file lost from sent arguments: %v", rWrite.Args)
	}
	if rWrite, err = g.Parse([]string{"write", "88", "--text-file", p}); err != nil {
		t.Fatal(err)
	}
	text, err = readText(g, g.Command("write"), nil, rWrite.Args)
	if err != nil || text == nil || *text != "the attachment's content" {
		t.Errorf("write --text-file: text %v, err %v", text, err)
	}
	if _, sent := rWrite.Args["text_file"]; sent {
		t.Errorf("write: --text-file stays in the sent arguments: %v", rWrite.Args)
	}
	// A command that reads its text from a file (`request`): there the file is
	// the text, and the option is not sent.
	r, err := g.Parse([]string{"request", "88", "--file", p})
	if err != nil {
		t.Fatal(err)
	}
	text, err = readText(g, g.Command("request"), nil, r.Args)
	if err != nil || text == nil || *text != "the attachment's content" {
		t.Errorf("request: text %v, err %v", text, err)
	}
	if _, sent := r.Args["file"]; sent {
		t.Errorf("request: the file stays in the sent arguments: %v", r.Args)
	}
}

// The whole command: the text comes from the file, standard input is not
// read.
func TestReadTextFromFile(t *testing.T) {
	g, _ := grammar.Embedded()
	p := filepath.Join(t.TempDir(), "m.txt")
	os.WriteFile(p, []byte("\xef\xbb\xbf"+alreadyUTF8), 0o600)
	r, err := g.Parse([]string{"demander", "35", "--fichier", p})
	if err != nil {
		t.Fatal(err)
	}
	text, err := readText(g, g.Command("demander"), nil, r.Args)
	if err != nil || text == nil || *text != alreadyUTF8 {
		t.Fatalf("texte %v, %v", text, err)
	}
	if _, present := r.Args["file"]; present {
		t.Errorf("fichier reste dans les arguments envoyés : %v", r.Args)
	}
	// Empty file, text required: usage refusal.
	empty := filepath.Join(t.TempDir(), "v.txt")
	os.WriteFile(empty, nil, 0o600)
	if _, err := readText(g, g.Command("demander"), nil, map[string]any{"file": empty}); err == nil {
		t.Errorf("fichier vide accepté")
	}
}

// commandHasTextFileFlag: the command reads its text (standard input) and
// can take it from a file instead. Judged on the structure, never on the
// wording of the grammar.
func commandHasTextFileFlag(g *grammar.Grammar, name string) bool {
	c := g.Command(name)
	if c.Text == "" {
		return false
	}
	for _, o := range c.Opts {
		if o.Name == "file" && o.Type == grammar.TypeString && !o.Required {
			return true
		}
	}
	return false
}
