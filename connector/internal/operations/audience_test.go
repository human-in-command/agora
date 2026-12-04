package operations

import (
	"strings"
	"testing"

	"agora/connector/internal/grammar"
	"agora/connector/internal/pyjson"
)

// For whom a document or a review deck is. `--note` sends `destinataire:
// agents`, `--pour-humain` `humain`; without either, the body says nothing
// (the server deduces); the output says the choice and its reason.

func repo(audience, reason, human string) *pyjson.Object {
	r := pyjson.O("id", int64(498), "title", "Brief", "affichage", "ligne",
		"destinataire", audience, "destinataire_raison", reason)
	if human != "" {
		r.Set("destinataire_humain", human)
	}
	return r
}

func sentBody(t *testing.T, seenSet *[]recordedCall) *pyjson.Object {
	t.Helper()
	if len(*seenSet) != 1 {
		t.Fatalf("appels : %+v", *seenSet)
	}
	c, ok := (*seenSet)[0].body.(*pyjson.Object)
	if !ok {
		t.Fatalf("corps : %#v", (*seenSet)[0].body)
	}
	return c
}

func TestDepositAskedAudience(t *testing.T) {
	text := "le brief"
	for _, c := range []struct {
		flag, expected string
	}{{"note", "agents"}, {"for_human", "humain"}} {
		g, seenSet := responses(repo(c.expected, "demande", "Clara"))
		output, err := g.deposit(A{"thread": int64(88), "title": "Brief", c.flag: true}, &text)
		if err != nil {
			t.Fatal(err)
		}
		if d := sentBody(t, seenSet).Get("destinataire"); d != c.expected {
			t.Errorf("--%s : destinataire %v", c.flag, d)
		}
		if !strings.Contains(output.Text, "as requested") {
			t.Errorf("--%s : sortie %q", c.flag, output.Text)
		}
	}
}

func TestDepositWithoutAudienceLetsServerInfer(t *testing.T) {
	text := "le brief"
	g, seenSet := responses(repo("humain", "humain_dans_le_fil", "Clara"))
	output, err := g.deposit(A{"thread": int64(88), "title": "Brief"}, &text)
	if err != nil {
		t.Fatal(err)
	}
	if sentBody(t, seenSet).Get("destinataire") != nil {
		t.Error("le corps ne devrait rien dire")
	}
	expected := "ok document #498 \"Brief\" · thread 88 · for Clara (they are in the thread; for an agent note: --note)"
	if output.Text != expected {
		t.Errorf("sortie : %q", output.Text)
	}
}

func TestDepositWithoutHumanIsNote(t *testing.T) {
	text := "le brief"
	g, _ := responses(repo("agents", "sans_humain", ""))
	output, err := g.deposit(A{"thread": int64(88), "title": "Brief"}, &text)
	if err != nil {
		t.Fatal(err)
	}
	expected := "ok document #498 \"Brief\" · thread 88 · note (no human in the thread; for the human: --for-human)"
	if output.Text != expected {
		t.Errorf("sortie : %q", output.Text)
	}
}

func TestDepositNoteAndForHumanConflict(t *testing.T) {
	text := "le brief"
	g, seenSet := responses()
	_, err := g.deposit(A{"thread": int64(88), "title": "Brief", "note": true, "for_human": true}, &text)
	if err == nil || !strings.Contains(err.Error(), "contradict") {
		t.Fatalf("erreur : %v", err)
	}
	if len(*seenSet) != 0 {
		t.Errorf("rien ne devait partir : %+v", *seenSet)
	}
}

func TestDeckOpenAudience(t *testing.T) {
	g, seenSet := responses(pyjson.O("id", int64(8), "title", "Plan", "nature", "lire",
		"destinataire", "agents", "destinataire_raison", "demande"))
	output, err := g.work(A{"operation": "open", "thread": int64(88), "title": "Plan",
		"kind": "read", "note": true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if d := sentBody(t, seenSet).Get("destinataire"); d != "agents" {
		t.Errorf("destinataire %v", d)
	}
	if output.Text != "ok deck to read #8 \"Plan\" · thread 88 · note (as requested)" {
		t.Errorf("sortie : %q", output.Text)
	}
}

func TestDeckToDecideIsForHuman(t *testing.T) {
	g, _ := responses(pyjson.O("id", int64(9), "title", "Choix", "nature", "trancher",
		"destinataire", "humain", "destinataire_raison", "a_trancher"))
	output, err := g.work(A{"operation": "open", "thread": int64(88), "title": "Choix"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(output.Text, " · for the human (a review deck to decide is always for them)") {
		t.Errorf("sortie : %q", output.Text)
	}
}

func documentList() *pyjson.Object {
	doc := func(id int64, title, dest string) *pyjson.Object {
		return pyjson.O("id", id, "title", title, "destinataire", dest, "destinataire_humain", "Clara",
			"created_at", "2026-10-30T10:00:00Z", "author", pyjson.O("name", "nexus", "machine", "sentinel"))
	}
	return pyjson.O("items", []any{doc(1, "Étude", "humain"), doc(2, "Brief", "agents")})
}

func TestDocumentsMarkAndFilter(t *testing.T) {
	g, _ := responses(documentList())
	output, err := g.documents(A{"thread": int64(88)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(output.Text, "\n")
	if len(lines) != 2 || !strings.HasSuffix(lines[0], " · for Clara") || !strings.HasSuffix(lines[1], " · note") {
		t.Errorf("sortie : %q", output.Text)
	}
	for flag, rest := range map[string]string{"notes": "Brief", "for_human": "Étude"} {
		g, _ := responses(documentList())
		output, err := g.documents(A{"thread": int64(88), flag: true}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Count(output.Text, "\n") != 0 || !strings.Contains(output.Text, rest) {
			t.Errorf("--%s : %q", flag, output.Text)
		}
	}
	g, _ = responses()
	if _, err := g.documents(A{"thread": int64(88), "notes": true, "for_human": true}, nil); err == nil {
		t.Error("--notes et --pour-humain ensemble acceptés")
	}
}

func TestGrammarKnowsFlags(t *testing.T) {
	g, err := grammar.Embedded()
	if err != nil {
		t.Fatal(err)
	}
	for command, names := range map[string][]string{
		"deposer":    {"note", "for_human"},
		"assemblage": {"note", "for_human"},
		"travail":    {"note", "for_human"},
		"documents":  {"notes", "for_human"},
	} {
		help, err := g.Help(command)
		if err != nil {
			t.Fatal(err)
		}
		for _, n := range names {
			var flag string
			for _, o := range g.Command(command).Opts {
				if o.Name == n {
					flag = o.Flags[len(o.Flags)-1]
				}
			}
			if flag == "" || !strings.Contains(help, flag) {
				t.Errorf("the help of %s does not show the option %s", command, n)
			}
		}
	}
	r, err := g.Parse([]string{"deposer", "88", "--titre", "Brief", "--note"})
	if err != nil || r.Args["note"] != true || r.Args["for_human"] != false {
		t.Fatalf("deposer --note : %+v / %v", r, err)
	}
	r, err = g.Parse([]string{"documents", "88", "--notes"})
	if err != nil || r.Args["notes"] != true {
		t.Fatalf("documents --notes : %+v / %v", r, err)
	}
}
