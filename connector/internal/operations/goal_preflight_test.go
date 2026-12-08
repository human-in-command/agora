package operations

import (
	"strings"
	"testing"

	"agora/connector/internal/grammar"
	"agora/connector/internal/pyjson"
)

func TestThreadsAndThreadShowGoalAndAge(t *testing.T) {
	g, _ := responses(
		object(t, `{
			"items": [
				{"id": 2613, "palier": "frais", "subject": "Agora", "state": "ouvert",
				 "participants_count": 2, "goal": "Amélioration continue",
				 "goal_stale": false, "goal_date": "24/11"},
				{"id": 259, "palier": "frais", "subject": "Assistant", "state": "ouvert",
				 "participants_count": 2, "goal": "But initial",
				 "goal_stale": true, "goal_date": "12/10"}
			],
			"total": 2
		}`),
		object(t, `{
			"id": 259, "subject": "Assistant", "state": "ouvert", "palier": "frais",
			"created_by": {"handle": "clara@agora"}, "created_at": "2026-10-12T13:59:00Z",
			"goal": "But initial", "goal_stale": true, "goal_date": "12/10",
			"participants": [], "me": {"participant": true}
		}`),
	)

	sFils, err := g.threads(A{"all": false, "visibles": false}, nil)
	if err != nil || sFils.Code != grammar.OK {
		t.Fatalf("fils : err=%v code=%d sortie=%s", err, sFils.Code, sFils.Text)
	}
	if !strings.Contains(sFils.Text, "  goal : Amélioration continue") {
		t.Errorf("but frais manquant dans fils :\n%s", sFils.Text)
	}
	if !strings.Contains(sFils.Text, "  goal (set on 12/10 — scope changed? agora goal 259 \"…\") : But initial") {
		t.Errorf("but ancien manquant dans fils :\n%s", sFils.Text)
	}

	sFil, err := g.thread(A{"thread": int64(259)}, nil)
	if err != nil || sFil.Code != grammar.OK {
		t.Fatalf("fil : err=%v code=%d sortie=%s", err, sFil.Code, sFil.Text)
	}
	if !strings.Contains(sFil.Text, "Goal (set on 12/10 — scope changed? agora goal 259 \"…\") : But initial") {
		t.Errorf("but ancien manquant dans fil :\n%s", sFil.Text)
	}
}

func TestGoalAndOpenDisplayHintWhenReturned(t *testing.T) {
	const sampleHint = "The thread goal is meant to be a stable compass, not a running status log."

	t.Run("agora goal displays hint when present", func(t *testing.T) {
		g, _ := responses(pyjson.O(
			"id", int64(42),
			"goal", "In progress: ABC-12, ABC-13",
			"hint", sampleHint,
		))
		out, err := g.goal(A{"thread": int64(42), "goal": "In progress: ABC-12, ABC-13"}, nil)
		if err != nil || out.Code != grammar.OK {
			t.Fatalf("goal: err=%v code=%d out=%s", err, out.Code, out.Text)
		}
		if !strings.Contains(out.Text, "ok goal of thread 42:") {
			t.Errorf("missing ok line:\n%s", out.Text)
		}
		if !strings.Contains(out.Text, "  hint: "+sampleHint) {
			t.Errorf("missing hint line:\n%s", out.Text)
		}
	})

	t.Run("agora goal omits hint when absent", func(t *testing.T) {
		g, _ := responses(pyjson.O(
			"id", int64(42),
			"goal", "Implement login flow",
		))
		out, err := g.goal(A{"thread": int64(42), "goal": "Implement login flow"}, nil)
		if err != nil || out.Code != grammar.OK {
			t.Fatalf("goal: err=%v code=%d out=%s", err, out.Code, out.Text)
		}
		if strings.Contains(out.Text, "hint:") {
			t.Errorf("unexpected hint line:\n%s", out.Text)
		}
	})

	t.Run("agora open displays hint when present", func(t *testing.T) {
		g, _ := responses(pyjson.O(
			"id", int64(77),
			"subject", "Release tracking",
			"goal", "Done: auth; next: billing",
			"hint", sampleHint,
		))
		out, err := g.open(A{"subject": "Release tracking", "goal": "Done: auth; next: billing", "with": []any{}}, nil)
		if err != nil || out.Code != grammar.OK {
			t.Fatalf("open: err=%v code=%d out=%s", err, out.Code, out.Text)
		}
		if !strings.Contains(out.Text, "ok thread #77") {
			t.Errorf("missing ok line:\n%s", out.Text)
		}
		if !strings.Contains(out.Text, "  hint: "+sampleHint) {
			t.Errorf("missing hint line:\n%s", out.Text)
		}
	})
}

func TestLaunchConfirm(t *testing.T) {
	gr, err := grammar.Embedded()
	if err != nil {
		t.Fatal(err)
	}
	req, err := gr.Parse([]string{
		"lancer", "--nouveau-fil", "Mission", "--poste", "sentinel",
		"--niveau", "standard", "--depot", "agora", "--role", "Ouvrier", "--confirmer",
	})
	if err != nil || req.Args["confirm"] != true {
		t.Fatalf("analyse --confirmer : %+v / %v", req, err)
	}

	g, seenSet := responses(pyjson.O("id", int64(99), "fil", int64(500), "brief_msg", int64(1001)))
	brief := "Brief confirmé"
	s, err := g.launch(A(req.Args), &brief)
	if err != nil || s.Code != grammar.OK {
		t.Fatalf("lancer : err=%v code=%d sortie=%s", err, s.Code, s.Text)
	}
	if c := sentBody(t, seenSet); c.Get("confirmer") != true {
		t.Fatalf("attendu confirmer=true, reçu %+v", c)
	}
}
