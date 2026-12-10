package operations

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"agora/connector/internal/grammar"
	"agora/connector/internal/pyjson"
)

func keepRedo() []any {
	return []any{
		pyjson.O("key", "keep", "label", "Keep", "resume", false),
		pyjson.O("key", "redo", "label", "Redo", "resume", true),
	}
}

func imagePanel(id, position int64, name, caption string, choices []any) *pyjson.Object {
	return pyjson.O("id", id, "position", position, "type", "attachment", "caption", caption, "choices", choices,
		"attachment", pyjson.O("id", id+500, "name", name, "type", "image/png"))
}

func TestPanelSummary(t *testing.T) {
	decided := imagePanel(14, 5, "c.png", "", keepRedo())
	decided.Set("status", "redo")
	d := pyjson.O("id", int64(1700), "title", "Winter theme", "state", "draft", "blocks", []any{
		pyjson.O("id", int64(10), "position", int64(1), "type", "section", "heading", "Palettes"),
		pyjson.O("id", int64(11), "position", int64(2), "type", "text", "content", "## Two palettes\nsame screen", "choices", []any{}),
		imagePanel(12, 3, "a.png", "A", keepRedo()),
		pyjson.O("id", int64(13), "position", int64(4), "type", "attachment",
			"attachment", pyjson.O("id", int64(9), "name", "notes.pdf", "type", "application/pdf")),
		decided,
		pyjson.O("id", int64(15), "position", int64(6), "type", "text", "content", "gone", "archived", true, "choices", keepRedo()),
		pyjson.O("id", int64(16), "position", int64(7), "type", "text", "content", "## C", "choices", keepRedo()),
		imagePanel(17, 8, "c1.png", "", []any{}),
		imagePanel(18, 9, "c2.png", "", []any{}),
	})
	for _, x := range iterable(d.Get("blocks"))[7:] {
		pyjson.Obj(x).Set("panel", int64(16))
	}
	want := strings.Join([]string{
		`What the human will see · "Winter theme" · draft, not delivered · 3 decisions`,
		`  Palettes`,
		`  1700.2  text "Two palettes" · no choices`,
		`  1700.3  image a.png "A" · choices: Keep | Redo*`,
		`  1700.4  file notes.pdf · no choices`,
		`  1700.5  image c.png · choices: Keep | Redo* · decided: Redo`,
		`  1700.7  text "C" · choices: Keep | Redo*`,
		`    + 1700.8  image c1.png`,
		`    + 1700.9  image c2.png`,
	}, "\n")
	if got := attached(panelSummary(d, "88", panelSummaryMax)); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

func TestPanelSummaryWithoutDecisionNorPanel(t *testing.T) {
	d := pyjson.O("id", int64(7), "title", "T", "state", "ready", "blocks", []any{})
	if got := attached(panelSummary(d, "88", panelSummaryMax)); got !=
		"What the human will see · \"T\" · delivered · no decision asked\n  (no panel yet)" {
		t.Errorf("got %q", got)
	}
	d.Set("audience", "agents")
	if got := panelSummary(d, "88", panelSummaryMax)[0]; !strings.HasPrefix(got, "For agents, not for the human") {
		t.Errorf("got %q", got)
	}
}

func TestPanelSummaryKeepsTheLastPanels(t *testing.T) {
	var blocks []any
	for i := int64(1); i <= 40; i++ {
		blocks = append(blocks, imagePanel(i, i, "p.png", "", keepRedo()))
	}
	d := pyjson.O("id", int64(7), "title", "T", "state", "draft", "blocks", blocks)
	lines := panelSummary(d, "88", 30)
	if len(lines) != 32 || !strings.Contains(lines[0], "40 decisions") || lines[1] != "  … 10 more above (agora doc 88 7)" ||
		!strings.Contains(lines[31], "7.40  image") {
		t.Errorf("%d lines: %q … %q", len(lines), lines[:2], lines[len(lines)-1])
	}
	if lines := panelSummary(d, "88", 0); len(lines) != 41 {
		t.Errorf("without a limit: %d lines", len(lines))
	}
}

func TestPanelDepositRefusals(t *testing.T) {
	text := "some text"
	for name, c := range map[string]struct {
		a    A
		text *string
		why  string
	}{
		"text with --each":          {A{"file": []any{"a.png"}, "each": true, "choices": "Yes|No"}, &text, "the text would belong to none"},
		"--each without a file":     {A{"each": true, "choices": "Yes|No"}, nil, "--each needs files"},
		"choices without a content": {A{"choices": "Yes|No", "section": "S"}, nil, "needs something to decide on"},
		"title without a content":   {A{"title": "C", "choices": "Yes|No"}, nil, "--title names a panel"},
		"title with --each":         {A{"title": "C", "file": []any{"a.png"}, "each": true}, nil, "the title would belong to none"},
		"beside nothing":            {A{"section": "S", "beside": true}, nil, "it needs text or --file"},
		"beside a chapter":          {A{"section": "S", "beside": true}, &text, "the first panel of a chapter"},
		"four files side by side":   {A{"file": []any{"a", "b", "c", "d"}, "each": true, "beside": true}, nil, "3 panels at most"},
		"--below on a new panel":    {A{"below": true}, &text, "goes with doc edit"},
		"a single choice":           {A{"file": []any{"a.png"}, "choices": "Yes"}, nil, "2 to 4 entries"},
	} {
		if _, err := readPanelDeposit(c.a, c.text, "agora doc add 88 7"); err == nil || !strings.Contains(err.Error(), c.why) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// several contents make one panel, with choices or without.
	path := filepath.Join(t.TempDir(), "a.png")
	if err := os.WriteFile(path, []byte("A"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, choices := range []any{nil, "none"} {
		p, err := readPanelDeposit(A{"file": []any{path, path}, "choices": choices}, &text, "agora doc add 88 7")
		if err != nil || len(p.files) != 2 || p.text != text || p.choices != nil {
			t.Errorf("choices %v: %+v / %v", choices, p, err)
		}
	}
	for name, c := range map[string]struct {
		text *string
		want string
	}{
		"title and text": {&text, "## Option C\n\nsome text"},
		"title alone":    {nil, "## Option C"},
	} {
		p, err := readPanelDeposit(A{"file": []any{path}, "title": "Option C", "choices": "Yes|No"}, c.text, "agora doc add 88 7")
		if err != nil || p.text != c.want || len(p.choices) != 2 {
			t.Errorf("%s: %+v / %v", name, p, err)
		}
	}
}

func TestDocPanelsCarryTheirChoices(t *testing.T) {
	tmp := t.TempDir()
	a, b := filepath.Join(tmp, "a.png"), filepath.Join(tmp, "b.png")
	_ = os.WriteFile(a, []byte("A"), 0o600)
	_ = os.WriteFile(b, []byte("B"), 0o600)
	position := 0
	sv, seen := mockService(t, func(rec recordedHTTP, _ *http.Request) *http.Response {
		base := "/api/v3/threads/42/decks"
		switch {
		case rec.Method == "POST" && rec.Path == base:
			return jsonResp(201, map[string]any{"id": 7, "title": rec.Body["title"], "state": rec.Body["state"], "round": 1})
		case rec.Method == "POST" && rec.Path == base+"/7/blocks":
			position++
			return jsonResp(201, map[string]any{"id": 70 + position, "version": 1, "position": position, "type": rec.Body["type"]})
		case rec.Method == "POST" && rec.Path == base+"/7/files":
			position++
			return jsonResp(201, map[string]any{"round": 1, "block": map[string]any{"id": 70 + position, "version": 1, "position": position}})
		case rec.Method == "PATCH" && rec.Path == "/api/v3/threads/42/blocks/71":
			return jsonResp(200, map[string]any{"id": 71, "version": 2})
		case rec.Method == "POST" && rec.Path == base+"/7/ready":
			return jsonResp(200, map[string]any{"deck": 7, "round": 1})
		case rec.Method == "GET" && rec.Path == base+"/7":
			return jsonResp(200, map[string]any{"id": 7, "title": "Winter", "state": "draft", "blocks": []any{
				map[string]any{"id": 71, "position": 1, "version": 1, "type": "attachment", "caption": "A",
					"attachment": map[string]any{"id": 9, "name": "a.png", "type": "image/png"},
					"choices": []any{map[string]any{"key": "keep", "label": "Keep", "resume": false},
						map[string]any{"key": "redo", "label": "Redo", "resume": true}}},
			}})
		}
		t.Errorf("unexpected HTTP call: %s %s", rec.Method, rec.Path)
		return jsonResp(404, map[string]any{"error": "not_found"})
	})
	run := func(text *string, argv ...string) string {
		t.Helper()
		*seen = nil
		r := runCLI(t, sv, argv, text)
		if code, _ := pyjson.Int(r.Get("code")); code != grammar.OK {
			t.Fatalf("%v: %s", argv, r.Get("output"))
		}
		return s(r.Get("output"))
	}
	choicesOf := func(rec recordedHTTP) string {
		q, _ := url.ParseQuery(rec.Query)
		return q.Get("choices")
	}
	const wire = `[{"key": "keep", "label": "Keep", "resume": false}, {"key": "redo", "label": "Redo", "resume": true}]`

	// the first panel comes with the deck, whose own body asks nothing
	out := run(nil, "doc", "new", "42", "Winter", "--file", a, "--caption", "A", "--choices", "Keep|Redo*")
	if _, sent := (*seen)[0].Body["choices"]; sent {
		t.Errorf("deck body: %+v", (*seen)[0].Body)
	}
	if got := choicesOf((*seen)[1]); got != wire {
		t.Errorf("choices of the file: %s", got)
	}
	for _, want := range []string{`ok doc #7 "Winter" · draft · added 7.1 (a.png) · thread 42`,
		"What the human will see · \"Winter\" · draft, not delivered · 1 decision",
		`  7.1  image a.png "A" · choices: Keep | Redo*`} {
		if !strings.Contains(out, want) {
			t.Errorf("%q missing from\n%s", want, out)
		}
	}

	// --section: the heading, then the text as the panel below it, with the choices
	text := "Two palettes."
	run(&text, "doc", "add", "42", "7", "--section", "Palettes", "--choices", "Keep|Redo*")
	if (*seen)[0].Body["type"] != "section" || (*seen)[0].Body["content"] != "## Palettes" || (*seen)[0].Body["choices"] != nil {
		t.Errorf("section: %+v", (*seen)[0].Body)
	}
	if l, _ := (*seen)[1].Body["choices"].([]any); (*seen)[1].Body["content"] != text || len(l) != 2 {
		t.Errorf("text panel: %+v", (*seen)[1].Body)
	}

	// --each: the same choices on each file
	run(nil, "doc", "add", "42", "7", "--file", a, "--file", b, "--each", "--choices", "Keep|Redo*")
	if choicesOf((*seen)[0]) != wire || choicesOf((*seen)[1]) != wire {
		t.Errorf("--each: %q / %q", (*seen)[0].Query, (*seen)[1].Query)
	}

	// --beside: one panel beside the previous one; with --each, the files side by side
	besideOf := func(rec recordedHTTP) string {
		q, _ := url.ParseQuery(rec.Query)
		return q.Get("beside")
	}
	run(nil, "doc", "add", "42", "7", "--file", a, "--beside")
	if besideOf((*seen)[0]) != "true" {
		t.Errorf("--beside: %q", (*seen)[0].Query)
	}
	run(nil, "doc", "add", "42", "7", "--file", a, "--file", b, "--each", "--beside")
	if besideOf((*seen)[0]) != "" || besideOf((*seen)[1]) != "true" {
		t.Errorf("--each --beside: %q / %q", (*seen)[0].Query, (*seen)[1].Query)
	}
	// a title, text and two files: one panel, whose first block carries the choices and the place
	run(&text, "doc", "add", "42", "7", "--title", "Option C", "--file", a, "--file", b, "--choices", "Keep|Redo*", "--beside")
	if l, _ := (*seen)[0].Body["choices"].([]any); (*seen)[0].Body["content"] != "## Option C\n\n"+text || len(l) != 2 || (*seen)[0].Body["beside"] != true {
		t.Errorf("opening block: %+v", (*seen)[0].Body)
	}
	for _, rec := range (*seen)[1:3] {
		if q, _ := url.ParseQuery(rec.Query); q.Get("panel") != strconv.Itoa(70+position-2) || q.Get("choices") != "" || q.Get("beside") != "" {
			t.Errorf("content of the panel: %q", rec.Query)
		}
	}
	// two files without text: the first one opens the panel
	run(nil, "doc", "add", "42", "7", "--file", a, "--file", b, "--choices", "Keep|Redo*")
	if q, _ := url.ParseQuery((*seen)[1].Query); choicesOf((*seen)[0]) != wire || q.Get("panel") != strconv.Itoa(70+position-1) || q.Get("choices") != "" {
		t.Errorf("two files: %q / %q", (*seen)[0].Query, (*seen)[1].Query)
	}

	run(&text, "doc", "add", "42", "7", "--beside")
	if (*seen)[0].Body["beside"] != true {
		t.Errorf("text --beside: %+v", (*seen)[0].Body)
	}
	for flag, want := range map[string]bool{"--beside": true, "--below": false} {
		run(nil, "doc", "edit", "42", "7.1", flag)
		if (*seen)[0].Body["beside"] != want {
			t.Errorf("edit %s: %+v", flag, (*seen)[0].Body)
		}
	}
	if r := runCLI(t, sv, []string{"doc", "new", "42", "Winter", "--file", a, "--beside"}, nil); !strings.Contains(s(r.Get("output")), "has no panel to stand beside") {
		t.Errorf("first panel beside: %s", r.Get("output"))
	}

	// edit: new choices, or none
	run(nil, "doc", "edit", "42", "7.1", "--choices", "Yes|No")
	if l, _ := (*seen)[0].Body["choices"].([]any); len(l) != 2 {
		t.Errorf("edit: %+v", (*seen)[0].Body)
	}
	run(nil, "doc", "edit", "42", "7.1", "--choices", "none")
	if l, ok := (*seen)[0].Body["choices"].([]any); !ok || len(l) != 0 {
		t.Errorf("edit none: %+v", (*seen)[0].Body)
	}

	// --ready delivers after the panels
	run(&text, "doc", "new", "42", "Winter", "--ready")
	paths := []string{}
	for _, rec := range *seen {
		paths = append(paths, rec.Method+" "+filepath.Base(rec.Path))
	}
	if got := strings.Join(paths, ", "); got != "POST decks, POST blocks, POST ready, GET "+strconv.Itoa(7) {
		t.Errorf("calls: %s", got)
	}
}

func TestBlockAddChoices(t *testing.T) {
	g, seenSet := fakeOperations(block(412, 1), nil)
	text := "Which one?"
	if _, err := g.block(A{"operation": "add", "thread": int64(88), "n": int64(7), "choices": "Yes|No*"}, &text); err != nil {
		t.Fatal(err)
	}
	if got := jsonBody((*seenSet)[0].body); !strings.Contains(got, `{"key": "no", "label": "No", "resume": true}`) {
		t.Errorf("body: %s", got)
	}
	if _, err := g.block(A{"operation": "add", "thread": int64(88), "n": int64(7), "section": "S", "choices": "Yes|No"}, nil); err == nil {
		t.Error("choices accepted on a section")
	}
}
