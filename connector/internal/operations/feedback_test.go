package operations

import (
	"testing"

	"agora/connector/internal/grammar"
	"agora/connector/internal/pyjson"
)

func TestFeedbackSubmitWithDetailAndOptions(t *testing.T) {
	var gotMethod, gotPath string
	var gotBody *pyjson.Object
	g := testOps(t, func(method, path string, body any) (any, error) {
		gotMethod = method
		gotPath = path
		gotBody, _ = body.(*pyjson.Object)
		return pyjson.O(
			"id", int64(19),
			"category", "friction",
			"title", "Clarify spawn refusal",
			"status", "open",
		), nil
	})
	detail := "Hit a confusing error when spawning with an unknown model."
	out, err := Table["feedback"](g, A{
		"category": "friction",
		"title":    "Clarify spawn refusal",
		"command":  "agora spawn",
		"thread":   int64(42),
	}, &detail)
	if err != nil {
		t.Fatalf("feedback operation failed: %v", err)
	}
	want := `ok feedback #19 [friction] "Clarify spawn refusal" recorded`
	if out.Text != want {
		t.Fatalf("output text = %q, want %q", out.Text, want)
	}
	if gotMethod != "POST" || gotPath != "/api/v3/feedback" {
		t.Fatalf("unexpected request: %s %s", gotMethod, gotPath)
	}
	if gotBody == nil {
		t.Fatal("expected non-nil request body")
	}
	if gotBody.Get("category") != "friction" ||
		gotBody.Get("title") != "Clarify spawn refusal" ||
		gotBody.Get("detail") != detail ||
		gotBody.Get("command") != "agora spawn" ||
		gotBody.Get("thread_id") != int64(42) {
		t.Fatalf("unexpected request body: %v", gotBody)
	}
}

func TestFeedbackSubmitMinimalWithoutStdin(t *testing.T) {
	var gotBody *pyjson.Object
	g := testOps(t, func(method, path string, body any) (any, error) {
		gotBody, _ = body.(*pyjson.Object)
		return pyjson.O(
			"id", int64(20),
			"category", "bug",
			"title", "Short title",
		), nil
	})
	out, err := Table["feedback"](g, A{
		"category": "bug",
		"title":    "Short title",
	}, nil)
	if err != nil {
		t.Fatalf("feedback operation failed: %v", err)
	}
	if out.Text != `ok feedback #20 [bug] "Short title" recorded` {
		t.Fatalf("unexpected output: %q", out.Text)
	}
	if gotBody == nil || gotBody.Has("detail") || gotBody.Has("command") || gotBody.Has("thread_id") {
		t.Fatalf("expected optional fields omitted when absent, got: %v", gotBody)
	}
}

func TestFeedbackEmptyTitleRefused(t *testing.T) {
	called := false
	g := testOps(t, func(method, path string, body any) (any, error) {
		called = true
		return pyjson.O(), nil
	})
	if _, err := Table["feedback"](g, A{"category": "ux", "title": "   "}, nil); err == nil {
		t.Fatal("expected usage error for blank title")
	}
	if called {
		t.Fatal("expected 0 HTTP calls on blank title")
	}
}

func TestFeedbackGrammarParsing(t *testing.T) {
	g, err := grammar.Embedded()
	if err != nil {
		t.Fatalf("Embedded grammar: %v", err)
	}
	res, err := g.Parse([]string{
		"feedback",
		"--category", "missing",
		"--title", "Add batch export",
		"--command", "agora doc",
		"--thread", "123",
	})
	if err != nil {
		t.Fatalf("Parse feedback: %v", err)
	}
	if res.Command != "feedback" ||
		res.Args["category"] != "missing" ||
		res.Args["title"] != "Add batch export" ||
		res.Args["command"] != "agora doc" ||
		res.Args["thread"] != int64(123) {
		t.Fatalf("unexpected parsed args: %+v", res)
	}
	if _, err := g.Parse([]string{"feedback", "--category", "invalid", "--title", "Bad cat"}); err == nil {
		t.Fatal("expected usage error for invalid category")
	}
	if _, err := g.Parse([]string{"feedback", "--category", "bug"}); err == nil {
		t.Fatal("expected usage error when --title is missing")
	}
}
