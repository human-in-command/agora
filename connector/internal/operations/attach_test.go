package operations

import (
	"agora/connector/internal/v3fake"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agora/connector/internal/api"
	"agora/connector/internal/grammar"
	"agora/connector/internal/local"
	"agora/connector/internal/pyjson"
)

// `agora joindre <fil> <chemin> [--nom <nom>] [+ message]`. Neither server
// nor socket: the deposit and the call are injected functions; the file is
// read in a test folder. The contract with the server
// (`testdata/contrat_joindre.json`) is also read by test_joindre_516.py.

type seenSend struct {
	path      string
	bytesList []byte
}

type seenCall struct {
	method, path string
	body         any
}

func attachContract(t *testing.T) *pyjson.Object {
	t.Helper()
	b, err := os.ReadFile("testdata/contrat_joindre.json")
	if err != nil {
		t.Fatal(err)
	}
	v, err := pyjson.Load(b)
	if err != nil {
		t.Fatal(err)
	}
	return pyjson.Obj(v)
}

func attachOperations(t *testing.T, c *pyjson.Object, repoRefusal, refusalMessage error) (*Operations, *[]seenSend, *[]seenCall) {
	t.Helper()
	sends, calls := &[]seenSend{}, &[]seenCall{}
	g := &Operations{
		depositFile: v3fake.Deposit(t, func(path string, bytesList []byte) (any, error) {
			*sends = append(*sends, seenSend{path, bytesList})
			if repoRefusal != nil {
				return nil, repoRefusal
			}
			return c.Get("reponse_depot"), nil
		}),
		call: v3fake.Call(t, func(method, path string, body any) (any, error) {
			*calls = append(*calls, seenCall{method, path, body})
			if refusalMessage != nil {
				return nil, refusalMessage
			}
			return c.Get("reponse_message"), nil
		}),
	}
	return g, sends, calls
}

func testFilePath(t *testing.T, name, contents string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// The operation sends exactly the contract: path and parameters of the
// deposit, the bytes of the file as they are, then the text as an ordinary
// message.
func TestAttachFollowsContract(t *testing.T) {
	c := attachContract(t)
	cmd := pyjson.Obj(c.Get("commande"))
	path := testFilePath(t, pyjson.Str(cmd.Get("chemin")), "PK\x03\x04-octets")
	g, sends, calls := attachOperations(t, c, nil, nil)
	text := pyjson.Str(cmd.Get("texte"))
	s, err := g.joinPath(A{"thread": cmd.Get("fil"), "path": path, "secret_ok": true}, &text)
	if err != nil {
		t.Fatal(err)
	}
	repo := pyjson.Obj(c.Get("depot"))
	if len(*sends) != 1 || (*sends)[0].path != pyjson.Str(repo.Get("chemin")) ||
		string((*sends)[0].bytesList) != "PK\x03\x04-octets" {
		t.Fatalf("dépôt : %+v", *sends)
	}
	msg := pyjson.Obj(c.Get("message"))
	if len(*calls) != 1 || (*calls)[0].method != pyjson.Str(msg.Get("methode")) ||
		(*calls)[0].path != pyjson.Str(msg.Get("chemin")) ||
		pyjson.Dumps((*calls)[0].body, -1) != pyjson.Dumps(msg.Get("corps"), -1) {
		t.Fatalf("message : %+v", *calls)
	}
	if s.Code != grammar.OK {
		t.Errorf("code %d", s.Code)
	}
	for _, expected := range []string{"ok attachment #13", "rapport.docx", "18 KB", "application/zip",
		"thread 88", "#7740", "message #7741"} {
		if !strings.Contains(s.Text, expected) {
			t.Errorf("sortie sans %q : %s", expected, s.Text)
		}
	}
}

// The Content-Type of the deposit is that of the contract (the server reads
// the type from the bytes, never from the header).
func TestAttachContentType(t *testing.T) {
	c := attachContract(t)
	if RepositoryType != pyjson.Str(pyjson.Obj(c.Get("depot")).Get("content_type")) {
		t.Errorf("TypeDepot = %q", RepositoryType)
	}
}

func TestAttachWithoutTextOrSecret(t *testing.T) {
	c := attachContract(t)
	path := testFilePath(t, "capture.png", "\x89PNG")
	g, sends, calls := attachOperations(t, c, nil, nil)
	empty := "  \n"
	if _, err := g.joinPath(A{"thread": int64(88), "path": path}, &empty); err != nil {
		t.Fatal(err)
	}
	if (*sends)[0].path != "/v2/threads/88/pieces?nom=capture.png" || len(*calls) != 0 {
		t.Errorf("%+v %+v", *sends, *calls)
	}
}

func TestAttachGivenName(t *testing.T) {
	c := attachContract(t)
	path := testFilePath(t, "x.pdf", "%PDF-")
	g, sends, _ := attachOperations(t, c, nil, nil)
	if _, err := g.joinPath(A{"thread": int64(88), "path": path, "name": "Compte rendu.pdf"}, nil); err != nil {
		t.Fatal(err)
	}
	if (*sends)[0].path != "/v2/threads/88/pieces?nom=Compte+rendu.pdf" {
		t.Errorf("%s", (*sends)[0].path)
	}
}

// An Agora refusal on the deposit comes back as is; the text does not leave.
func TestAttachDepositRefusal(t *testing.T) {
	c := attachContract(t)
	path := testFilePath(t, "notes.png", "du texte")
	refusal := api.NewRefusal(415, map[string]any{"error": "type_refuse", "why": "pas une image"})
	g, _, calls := attachOperations(t, c, refusal, nil)
	text := "regarde"
	_, err := g.joinPath(A{"thread": int64(88), "path": path}, &text)
	var ra *api.Refusal
	if !errors.As(err, &ra) || ra.ErrorName != "type_refuse" || len(*calls) != 0 {
		t.Errorf("%v %+v", err, *calls)
	}
}

// The attachment is dropped, the text refused: the output says both, as a
// refusal.
func TestAttachTextRefused(t *testing.T) {
	c := attachContract(t)
	path := testFilePath(t, "rapport.docx", "PK\x03\x04")
	refusal := api.NewRefusal(409, map[string]any{"error": "non_recus", "why": "2 messages non reçus"})
	g, _, _ := attachOperations(t, c, nil, refusal)
	text := "voici"
	s, err := g.joinPath(A{"thread": int64(88), "path": path}, &text)
	if err != nil {
		t.Fatal(err)
	}
	if s.Code != grammar.REFUSAL || !strings.Contains(s.Text, "ok attachment #13") ||
		!strings.Contains(s.Text, "refusal not_received") || !strings.Contains(s.Text, "agora read 88 --new") {
		t.Errorf("%d %s", s.Code, s.Text)
	}
}

func TestReadFileLocalRefusals(t *testing.T) {
	folder := t.TempDir()
	big := testFilePath(t, "gros.zip", strings.Repeat("x", 2048))
	for _, c := range []struct{ path, code string }{
		{filepath.Join(folder, "absent.png"), "introuvable"},
		{folder, "pas_un_fichier"},
		{big, "piece_trop_grosse"},
		{"relatif.png", "usage"},
	} {
		_, err := ReadFile(c.path, 1024)
		var rl *local.LocalRefusal
		if !errors.As(err, &rl) || rl.Code != c.code {
			t.Errorf("%s : %v (attendu %s)", c.path, err, c.code)
		}
	}
	if os.Geteuid() != 0 {
		unreadable := testFilePath(t, "secret.pdf", "%PDF-")
		os.Chmod(unreadable, 0)
		_, err := ReadFile(unreadable, 1024)
		var rl *local.LocalRefusal
		if !errors.As(err, &rl) || rl.Code != "illisible" {
			t.Errorf("illisible : %v", err)
		}
	}
	b, err := ReadFile(testFilePath(t, "ok.png", "\x89PNG"), 1024)
	if err != nil || string(b) != "\x89PNG" {
		t.Errorf("%q %v", b, err)
	}
}

// Without a deposit function (old service), the command says so.
func TestAttachUnavailable(t *testing.T) {
	g := &Operations{}
	_, err := g.joinPath(A{"thread": int64(88), "path": "/tmp/x"}, nil)
	var eg *OperationError
	if !errors.As(err, &eg) {
		t.Errorf("%v", err)
	}
}
