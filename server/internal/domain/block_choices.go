package domain

import (
	"encoding/json"
	"fmt"
	"strings"

	"agora/shared/apiv3"
)

// BlockChoices resolves the choices the human has on a block. `stored` is the block's
// own list, nil when the block predates per-panel choices: the deck's nature and
// choices then apply, except to a short heading. An empty result asks no decision.
func BlockChoices(blockType string, content *string, stored []byte, deckNature string, deckChoices []DeckChoice) []DeckChoice {
	if blockType == "section" {
		return nil
	}
	if stored != nil {
		return ParseDeckChoices(stored)
	}
	if deckNature != "decide" || IsBlockHeader(blockType, content) {
		return nil
	}
	if len(deckChoices) == 0 {
		return DefaultDeckChoices()
	}
	return deckChoices
}

// ParseDeckChoices decodes a stored list of choices; nil when empty or unreadable.
func ParseDeckChoices(stored []byte) []DeckChoice {
	if len(stored) == 0 {
		return nil
	}
	var out []DeckChoice
	if err := json.Unmarshal(stored, &out); err != nil || len(out) == 0 {
		return nil
	}
	return out
}

// EncodeBlockChoices is the stored form of a block's own choices: never NULL, so that
// the deck's nature never applies to a block that stated its choices.
func EncodeBlockChoices(choices []DeckChoice) ([]byte, error) {
	if len(choices) == 0 {
		return []byte("[]"), nil
	}
	return json.Marshal(choices)
}

// UndecidedBlockStatus is the status of a block nobody has decided yet: to review when
// it offers choices, none otherwise.
func UndecidedBlockStatus(choices []DeckChoice) *string {
	if len(choices) == 0 {
		return nil
	}
	st := "to_review"
	return &st
}

// ChoiceResumes reports whether a verdict sends the block back to its author.
func ChoiceResumes(status string, choices []DeckChoice) bool {
	key := NormalizeDeckChoiceKey(status)
	if key == "to_redo" {
		return true
	}
	for _, c := range choices {
		if c.Resume && NormalizeDeckChoiceKey(c.Key) == key {
			return true
		}
	}
	return false
}

// BlockAsksDecision reports whether a block offers choices to the human.
func BlockAsksDecision(b Block) bool {
	return b.ArchivedAt == nil && len(b.Choices) > 0
}

// BlockCommentedByHuman reports whether a human left a remark on the block.
func BlockCommentedByHuman(b Block) bool {
	for _, rm := range b.Remarks {
		if strings.EqualFold(rm.Author.AgentType, "human") {
			return true
		}
	}
	return false
}

// BlockAwaitsDecision reports whether a block still waits for the human: it offers
// choices, none is taken, and no human remark answers it.
func BlockAwaitsDecision(b Block) bool {
	return BlockAsksDecision(b) && !IsBlockDecided(b.Status) && !BlockCommentedByHuman(b)
}

// DeckChoicesOf is the union of the choices of a deck's live blocks, in order of first
// appearance.
func DeckChoicesOf(blocks []Block) []DeckChoice {
	var out []DeckChoice
	seen := map[string]bool{}
	for _, b := range blocks {
		if !BlockAsksDecision(b) {
			continue
		}
		for _, c := range b.Choices {
			if !seen[c.Key] {
				seen[c.Key] = true
				out = append(out, c)
			}
		}
	}
	return out
}

// ValidateBlockChoices checks the choices given to a block; a section never has any.
func ValidateBlockChoices(blockType string, raw []DeckChoice) ([]DeckChoice, *Refusal) {
	if blockType == "section" && len(raw) > 0 {
		return nil, InvalidInput(
			apiv3.CodeInvalidChoices,
			"A section asks no decision.",
			"Put the choices on a panel below the section.",
			apiv3.FieldProblem{Name: "choices", Problem: "not supported on sections"},
		)
	}
	return ValidateDeckChoices(raw)
}

// CheckChoicesAudience refuses choices on a deck the human does not read.
func CheckChoicesAudience(choices []DeckChoice, audience string) *Refusal {
	if len(choices) == 0 || audience != "agents" {
		return nil
	}
	return InvalidInput(
		apiv3.CodeInvalidChoices,
		"Only the human takes decisions, and this deck is for agents.",
		"Drop the choices, or put the panel in a deck for the human.",
		apiv3.FieldProblem{Name: "choices", Problem: "not supported on a deck for agents"},
	)
}

// DeckDoneTally is what the end-of-review line says the human left: the open
// human remarks first, so that truncation never drops them, then the decisions
// of a decide deck. It is nil for a deck read without any remark.
func DeckDoneTally(d Deck) *string {
	open := 0
	count := func(remarks []BlockRemark) {
		for _, rm := range remarks {
			if rm.ResolvedAt == nil && strings.EqualFold(rm.Author.AgentType, "human") {
				open++
			}
		}
	}
	count(d.GlobalRemarks)
	for _, b := range d.Blocks {
		count(b.Remarks)
	}
	var parts []string
	switch {
	case open == 1:
		parts = append(parts, "1 remark")
	case open > 1:
		parts = append(parts, fmt.Sprintf("%d remarks", open))
	}
	if d.Nature != "read" {
		parts = append(parts, DecisionTally(d.Blocks))
	}
	if len(parts) == 0 {
		return nil
	}
	tally := strings.Join(parts, ", ")
	return &tally
}
