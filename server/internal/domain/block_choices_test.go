package domain

import (
	"strings"
	"testing"
)

func choiceKeys(choices []DeckChoice) string {
	keys := make([]string, 0, len(choices))
	for _, c := range choices {
		keys = append(keys, c.Key)
	}
	return strings.Join(keys, " ")
}

func TestBlockChoices(t *testing.T) {
	text, heading := "Body", "## Heading\nshort"
	own := []byte(`[{"key":"yes","label":"Yes"},{"key":"no","label":"No","resume":true}]`)
	deck := []DeckChoice{{Key: "a", Label: "A"}, {Key: "b", Label: "B"}}
	cases := []struct {
		name, blockType string
		content         *string
		stored          []byte
		nature          string
		deck            []DeckChoice
		want            string
	}{
		{"own choices", "text", &text, own, "read", nil, "yes no"},
		{"own choices on a heading", "text", &heading, own, "decide", deck, "yes no"},
		{"explicitly none in a deck to decide", "text", &text, []byte(`[]`), "decide", deck, ""},
		{"a section never has any", "section", &text, own, "decide", deck, ""},
		{"older block takes the deck's", "text", &text, nil, "decide", deck, "a b"},
		{"older block of a deck with no choices", "attachment", nil, nil, "decide", nil, "kept to_redo discarded"},
		{"older heading", "text", &heading, nil, "decide", deck, ""},
		{"older block of a deck to read", "text", &text, nil, "read", deck, ""},
	}
	for _, c := range cases {
		if got := choiceKeys(BlockChoices(c.blockType, c.content, c.stored, c.nature, c.deck)); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestBlockAwaitsDecision(t *testing.T) {
	kept, review := "kept", "to_review"
	choices := DefaultDeckChoices()
	human := []BlockRemark{{Author: ActorIdentity{AgentType: "human"}}}
	agent := []BlockRemark{{Author: ActorIdentity{AgentType: "ai"}}}
	cases := []struct {
		name string
		b    Block
		want bool
	}{
		{"to review", Block{Choices: choices, Status: &review}, true},
		{"no status yet", Block{Choices: choices}, true},
		{"an agent's remark answers nothing", Block{Choices: choices, Remarks: agent}, true},
		{"decided", Block{Choices: choices, Status: &kept}, false},
		{"commented", Block{Choices: choices, Remarks: human}, false},
		{"no choices", Block{Status: &review}, false},
		{"archived", Block{Choices: choices, ArchivedAt: archivedAt()}, false},
	}
	for _, c := range cases {
		if got := BlockAwaitsDecision(c.b); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

func TestDeckChoicesOf(t *testing.T) {
	a := []DeckChoice{{Key: "keep"}, {Key: "redo"}}
	b := []DeckChoice{{Key: "redo"}, {Key: "drop"}}
	got := choiceKeys(DeckChoicesOf([]Block{{}, {Choices: a}, {Choices: b}, {Choices: []DeckChoice{{Key: "gone"}}, ArchivedAt: archivedAt()}}))
	if got != "keep redo drop" {
		t.Fatalf("union = %q", got)
	}
}

func TestEncodeBlockChoicesIsNeverNull(t *testing.T) {
	raw, err := EncodeBlockChoices(nil)
	if err != nil || string(raw) != "[]" {
		t.Fatalf("no choices encode to %q, %v", raw, err)
	}
	raw, err = EncodeBlockChoices([]DeckChoice{{Key: "yes", Label: "Yes"}, {Key: "no", Label: "No", Resume: true}})
	if err != nil {
		t.Fatal(err)
	}
	if back := ParseDeckChoices(raw); len(back) != 2 || back[1] != (DeckChoice{Key: "no", Label: "No", Resume: true}) {
		t.Fatalf("round trip = %+v", back)
	}
}

func TestBlockChoicesRefusals(t *testing.T) {
	two := []DeckChoice{{Label: "Yes"}, {Label: "No"}}
	if _, ref := ValidateBlockChoices("section", two); ref == nil {
		t.Error("a section takes no choices")
	}
	if got, ref := ValidateBlockChoices("text", two); ref != nil || choiceKeys(got) != "yes no" {
		t.Errorf("text choices = %v, %v", got, ref)
	}
	if CheckChoicesAudience(two, "agents") == nil {
		t.Error("a deck for agents asks no decision")
	}
	if CheckChoicesAudience(two, "human") != nil || CheckChoicesAudience(nil, "agents") != nil {
		t.Error("unexpected refusal")
	}
}

func TestChoiceResumes(t *testing.T) {
	choices := []DeckChoice{{Key: "ok"}, {Key: "again", Resume: true}}
	for status, want := range map[string]bool{"ok": false, "again": true, "to_redo": true, "a_refaire": true, "to_review": false} {
		if got := ChoiceResumes(status, choices); got != want {
			t.Errorf("%s resumes: %v, want %v", status, got, want)
		}
	}
}

func TestIsBlockHeader(t *testing.T) {
	cases := []struct {
		blockType, content string
		want               bool
	}{
		{"text", "\n# Section Title\nShort intro line.", true},
		{"attachment", "# Section Title", false},
		{"text", "# Title\n| col1 | col2 |", false},
		{"text", "# Title\n```\ncode\n```", false},
		{"text", "# Title\n## Subheading", false},
		{"text", "# Title\n" + strings.Repeat("a", 401), false},
	}
	for _, c := range cases {
		if got := IsBlockHeader(c.blockType, &c.content); got != c.want {
			t.Errorf("%s %q: %v, want %v", c.blockType, c.content, got, c.want)
		}
	}
}
