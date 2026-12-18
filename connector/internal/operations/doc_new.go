package operations

import (
	"fmt"
	"path/filepath"
	"strings"
	"unicode"

	"agora/connector/internal/pyjson"
)

// -- choice parsing --

var accentFold = map[rune]rune{
	'à': 'a', 'á': 'a', 'â': 'a', 'ã': 'a', 'ä': 'a', 'å': 'a',
	'ç': 'c',
	'è': 'e', 'é': 'e', 'ê': 'e', 'ë': 'e',
	'ì': 'i', 'í': 'i', 'î': 'i', 'ï': 'i',
	'ñ': 'n',
	'ò': 'o', 'ó': 'o', 'ô': 'o', 'õ': 'o', 'ö': 'o',
	'ù': 'u', 'ú': 'u', 'û': 'u', 'ü': 'u',
	'ý': 'y', 'ÿ': 'y',
}

func slugifyChoiceKey(label string) string {
	var b strings.Builder
	prevUnderscore := false
	for _, r := range strings.ToLower(strings.TrimSpace(label)) {
		if mapped, ok := accentFold[r]; ok {
			r = mapped
		}
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
			prevUnderscore = false
		case r == '_' || r == '-' || unicode.IsSpace(r):
			if b.Len() > 0 && !prevUnderscore {
				b.WriteByte('_')
				prevUnderscore = true
			}
		}
		if b.Len() >= 40 {
			break
		}
	}
	key := strings.Trim(b.String(), "_")
	switch key {
	case "retenu":
		return "kept"
	case "a_refaire":
		return "to_redo"
	case "ecarte":
		return "discarded"
	case "a_voir":
		return "to_review"
	default:
		return key
	}
}

// parseDocChoices parses `--choices "A|B*|C"` into canonical choice objects
// `[{"key","label","resume"}]`, enforcing 2..4 distinct entries.
func parseDocChoices(raw string) ([]any, error) {
	parts := strings.Split(raw, "|")
	if len(parts) < 2 || len(parts) > 4 {
		return nil, usage("--choices requires 2 to 4 entries separated by |",
			"--choices \"Keep|Redo*|Discard\" (the * marks a choice that sends the panel back to you)")
	}
	seen := map[string]bool{}
	out := make([]any, 0, len(parts))
	for _, p := range parts {
		label := strings.TrimSpace(p)
		resume := false
		if strings.HasSuffix(label, "*") {
			resume = true
			label = strings.TrimSpace(strings.TrimSuffix(label, "*"))
		}
		if label == "" || len([]rune(label)) > 40 {
			return nil, usage("each choice label must be 1 to 40 characters",
				"--choices \"Keep|Redo*|Discard\"")
		}
		key := slugifyChoiceKey(label)
		if key == "" || key == "to_review" {
			return nil, usage("invalid choice key for "+label, "choose another label (to_review is reserved)")
		}
		if seen[key] {
			return nil, usage("duplicate choice key "+key, "every choice must have a distinct key")
		}
		seen[key] = true
		out = append(out, pyjson.O("key", key, "label", label, "resume", resume))
	}
	return out, nil
}

// -- doc new --

type preReadFile struct {
	name    string
	caption string
	data    []byte
}

func preReadDocFiles(a A) ([]preReadFile, error) {
	files := pyjson.List(a.v("file"))
	if len(files) == 0 {
		return nil, nil
	}
	captions := pyjson.List(a.v("caption"))
	out := make([]preReadFile, 0, len(files))
	for i, f := range files {
		path := s(f)
		data, err := ReadFile(path, MaxAttachment)
		if err != nil {
			return nil, err
		}
		capText := ""
		if i < len(captions) {
			capText = s(captions[i])
		}
		out = append(out, preReadFile{name: filepath.Base(path), caption: capText, data: data})
	}
	return out, nil
}

func (g *Operations) docNew(a A, rest []string, text *string) (Output, error) {
	if len(rest) < 2 || !isPositiveInt(rest[0]) {
		return Output{}, usage("doc new requires <thread> and \"<title>\"",
			"odea doc new <thread> \"Title\" [--section \"T\"] [--title \"C\"] [--file F [--caption L]]... [--choices \"A|B*|C\"] [--each [--beside]] [--for agents] [--ready]")
	}
	thread := rest[0]
	title := strings.TrimSpace(strings.Join(rest[1:], " "))
	if title == "" {
		return Output{}, usage("doc new requires a non-empty title", "odea doc new "+thread+" \"Title\"")
	}
	panel, err := readPanelDeposit(a, text, "odea doc new "+thread+" \"Title\"")
	if err != nil {
		return Output{}, err
	}
	if panel.beside && (!panel.each || len(panel.files) < 2) {
		return Output{}, usage("--beside: the first panel of a document has no panel to stand beside",
			"drop --beside, then place the next panel beside this one")
	}
	audience := a.s("for")
	if audience == "agents" && panel.choices != nil {
		return Output{}, usage("--choices on a document for agents: only the human takes decisions",
			"drop --choices, or drop --for agents")
	}
	deliver := a.b("ready") && audience != "agents"
	if deliver && panel.empty() {
		return Output{}, usage("--ready delivers the document: it has no panel yet",
			"add its panels with odea doc add, then odea doc ready "+thread+" <n>")
	}
	if len(panel.files) > 0 && g.depositFile == nil {
		return Output{}, &OperationError{"DepotIndisponible"}
	}
	state := "draft"
	if audience == "agents" {
		state = "ready"
	}
	body := pyjson.O("title", title, "state", state)
	if audience != "" {
		body.Set("audience", audience)
	}
	r, raw, err := g.sending("POST", "/api/v3/threads/"+thread+"/decks", body)
	if err != nil {
		return Output{}, err
	}
	docID := s(r.Get("id"))
	added, err := g.depositPanels(thread, docID, panel)
	if err != nil {
		return Output{}, err
	}
	if deliver {
		// delivered once its panels are there: the thread announces what it really asks.
		if _, _, err := g.sending("POST", "/api/v3/threads/"+thread+"/decks/"+docID+"/ready",
			pyjson.O("withdraw", false)); err != nil {
			return Output{}, err
		}
		state = "ready"
	}
	line := "ok doc #" + docID + " \"" + OneLine(r.Get("title"), 100) + "\" · " + state
	if len(added.labels) > 0 {
		line += " · added " + strings.Join(added.labels, ", ")
	}
	line += " · thread " + thread
	if panel.contents() == 1 {
		g.rememberOnlyBlock(thread, docID, added)
	}
	return Output{Text: g.seenByHuman(line, thread, docID, false), Raw: raw}, nil
}

// -- doc add --

func (g *Operations) docAdd(a A, rest []string, text *string) (Output, error) {
	if len(rest) != 2 || !isPositiveInt(rest[0]) || !isPositiveInt(rest[1]) {
		return Output{}, usage("doc add requires <thread> <n>, and the text on standard input",
			"odea doc add <thread> <n> [--section \"T\"] [--title \"C\"] [--file F [--caption L]]... [--choices \"A|B*|C\"] [--each] [--beside]")
	}
	thread, docID := rest[0], rest[1]
	panel, err := readPanelDeposit(a, text, "odea doc add "+thread+" "+docID)
	if err != nil {
		return Output{}, err
	}
	if panel.empty() {
		return Output{}, usage("doc add requires text on standard input, --file, or --section",
			"odea doc add "+thread+" "+docID+" --file a.png --caption \"…\"")
	}
	if len(panel.files) > 0 && g.depositFile == nil {
		return Output{}, &OperationError{"DepotIndisponible"}
	}
	added, err := g.depositPanels(thread, docID, panel)
	if err != nil {
		return Output{}, err
	}
	line := "ok added " + strings.Join(added.labels, ", ") + " to doc #" + docID
	if added.round > 0 {
		line += fmt.Sprintf(" · round %d", added.round)
	}
	line += " · thread " + thread
	return Output{Text: g.seenByHuman(line, thread, docID, false), Raw: added.raw}, nil
}
