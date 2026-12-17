package installation

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"agora/connector/internal/machine"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/tools"
)

func load(t *testing.T, s string) *pyjson.Object {
	t.Helper()
	v, err := pyjson.Load([]byte(s))
	if err != nil {
		t.Fatal(err)
	}
	return pyjson.Obj(v)
}

func testDetection() *Detection {
	return &Detection{MachineName: "poste", Items: []Item{
		{ID: "outil:claude-code", Kind: KindTool, Key: "claude-code", Checked: true},
		{ID: "outil:zcode", Kind: KindTool, Key: "zcode", Checked: true},
		{ID: "racine:0", Kind: KindRoot, Key: "/home/l", Checked: true},
		{ID: "compte:0", Kind: KindAccount, Key: "anthropic:a:b", Checked: true},
		{ID: "compte:1", Kind: KindAccount, Key: "zai:machine:poste", Checked: true},
		{ID: "env:0", Kind: KindEnvironment, Key: "/home/alice/.local/share/docker", Checked: true},
	}}
}

func TestTextPrompt(t *testing.T) {
	d := testDetection()
	dc := DefaultDecisions(d)
	dc, done, err := Prompt(d, dc, "2, 3")
	if err != nil || done || dc.IsChecked("outil:zcode") || dc.IsChecked("racine:0") || !dc.IsChecked("compte:0") {
		t.Fatalf("décocher 2 et 3 : %v %v %v", err, done, dc.Checked)
	}
	if _, _, err := Prompt(d, dc, "4"); err == nil {
		t.Fatal("numéro hors liste accepté")
	}
	if _, _, err := Prompt(d, dc, "rm -rf"); err == nil {
		t.Fatal("saisie illisible acceptée")
	}
	dc, _, _ = Prompt(d, dc, "nom autre-poste")
	if dc.MachineName != "autre-poste" {
		t.Fatal("nom")
	}
	if _, _, err := Prompt(d, dc, "nom Pas_Bon"); err == nil {
		t.Fatal("nom invalide accepté")
	}
	if _, done, _ := Prompt(d, dc, ""); !done {
		t.Fatal("Entrée valide")
	}
	body := ChoicesBody(d, dc)
	if body["outils"]["zcode"] != "exclu" || body["racines"]["/home/l"] != "exclu" || body["comptes"]["zai:machine:poste"] != "confirme" ||
		body["outils"]["claude-code"] != "confirme" || body["racines"]["/home/alice/.local/share/docker"] != "exclu" {
		t.Fatalf("corps : %v", body)
	}
	if !strings.Contains(List(d, dc), " 2 [ ]") || !strings.Contains(List(d, dc), " 1 [x]") {
		t.Fatalf("liste :\n%s", List(d, dc))
	}
	if _, err := Uncheck(d, []string{"inconnu"}, ""); err == nil {
		t.Fatal("identifiant inconnu accepté")
	}
}

func TestExclusions(t *testing.T) {
	conf := load(t, `{"url": "http://x"}`)
	if !AddExclusions(conf, []string{"/h/docker"}) || AddExclusions(conf, []string{"/h/docker"}) {
		t.Fatal("ajout puis idempotence")
	}
	l := pyjson.List(pyjson.Obj(conf.Get("decouverte")).Get("exclusions"))
	if l[0] != "node_modules" || l[len(l)-1] != "/h/docker" {
		t.Fatalf("%v", l)
	}
}

// -- the page: its checks, without a server -------------------------------

type response struct {
	h      http.Header
	status int
	body   strings.Builder
}

func (r *response) Header() http.Header         { return r.h }
func (r *response) Write(b []byte) (int, error) { return r.body.Write(b) }
func (r *response) WriteHeader(s int)           { r.status = s }

func call(p *Page, method, target, host, origin, cookie string) *response {
	u, _ := url.Parse(target)
	req := &http.Request{Method: method, URL: u, Host: host, Header: http.Header{}}
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	if cookie != "" {
		req.Header.Set("Cookie", cookie)
	}
	r := &response{h: http.Header{}, status: 200}
	p.ServeHTTP(r, req)
	return r
}

func TestPageSecurity(t *testing.T) {
	p := &Page{Detection: testDetection()}
	p.code, p.token, p.host, p.origin, p.cookie = "c0de", "j3t0n", "127.0.0.1:4242", "http://127.0.0.1:4242", "agora_installation_4242"
	p.Progress = &Progress{}
	ck := p.cookie + "=" + p.token
	if r := call(p, "GET", "/api/detection", "127.0.0.1:4242", "", ""); r.status != 403 {
		t.Fatalf("sans cookie : %d", r.status)
	}
	if r := call(p, "GET", "/api/detection", "evil.example:4242", "", ck); r.status != 403 {
		t.Fatalf("autre Host : %d", r.status)
	}
	if r := call(p, "GET", "/api/detection", "localhost:4242", "", ck); r.status != 403 {
		t.Fatalf("localhost : %d", r.status)
	}
	if r := call(p, "GET", "/?c=mauvais", "127.0.0.1:4242", "", ""); r.status != 403 {
		t.Fatalf("mauvais code : %d", r.status)
	}
	r := call(p, "GET", "/?c=c0de", "127.0.0.1:4242", "", "")
	if r.status != http.StatusSeeOther || !strings.Contains(r.h.Get("Set-Cookie"), "HttpOnly") || !strings.Contains(r.h.Get("Set-Cookie"), "SameSite=Strict") {
		t.Fatalf("échange du code : %d %q", r.status, r.h.Get("Set-Cookie"))
	}
	if r := call(p, "GET", "/?c=c0de", "127.0.0.1:4242", "", ""); r.status != 403 {
		t.Fatalf("code réutilisé : %d", r.status)
	}
	r = call(p, "GET", "/api/detection", "127.0.0.1:4242", "", ck)
	if r.status != 200 || strings.Contains(r.body.String(), "anthropic:a:b") {
		t.Fatalf("détection : %d, et jamais la clé d'un compte : %s", r.status, r.body.String())
	}
	if r := call(p, "POST", "/api/valider", "127.0.0.1:4242", "http://evil.example", ck); r.status != 403 {
		t.Fatalf("POST d'une autre origine : %d", r.status)
	}
	if r := call(p, "POST", "/api/valider", "127.0.0.1:4242", "", ck); r.status != 403 {
		t.Fatalf("POST sans origine : %d", r.status)
	}
}

// No tool on the machine: the list names those Odea connects, each once.
func TestListNoTool(t *testing.T) {
	names := knownTools(tools.All(machine.LocalePath(), pyjson.New(), func(string) {}))
	all := strings.Join(names, ", ")
	for _, n := range []string{"Claude Code", "Codex", "Cursor", "Gemini"} {
		if strings.Count(all+",", n+",") != 1 {
			t.Errorf("%s once in %q", n, all)
		}
	}
	if strings.Contains(all, "(") {
		t.Errorf("the names alone: %q", all)
	}
	d := &Detection{MachineName: "poste", KnownTools: names}
	if l := List(d, DefaultDecisions(d)); !strings.Contains(l, "no tool found") || !strings.Contains(l, "Codex") {
		t.Fatalf("list:\n%s", l)
	}
	if d = testDetection(); strings.Contains(List(d, DefaultDecisions(d)), "no tool found") {
		t.Fatal("a tool is there")
	}
}
