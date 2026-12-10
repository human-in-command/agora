package domain

import (
	"fmt"
	"strings"

	"agora/shared/apiv3"
)

// MaxPanelsPerRow bounds how many panels stand side by side.
const MaxPanelsPerRow = 3

// DeckLaidOut reports whether the agent placed the panels of a deck itself: one of
// them stands beside another, or none predates agent-made layouts. The interface
// then arranges nothing on its own.
func DeckLaidOut(blocks []Block) bool {
	placed, older := false, false
	for _, b := range blocks {
		if !isPanel(b) {
			continue
		}
		switch {
		case b.Beside == nil:
			older = true
		case *b.Beside:
			return true
		default:
			placed = true
		}
	}
	return placed && !older
}

// CheckBesideType refuses a section beside a panel: a chapter title spans the width.
func CheckBesideType(blockType string) *Refusal {
	if blockType != "section" {
		return nil
	}
	return InvalidInput(
		apiv3.CodeInvalidField,
		"A section spans the width of the deck.",
		"Place panels below it, side by side or not.",
		apiv3.FieldProblem{Name: "beside", Problem: "not supported on sections"},
	)
}

// CheckBeside refuses a panel beside nothing, or in a row already full. `before`
// holds the blocks of the deck that come before the panel, in order.
func CheckBeside(before []Block) *Refusal {
	row := 0
	for i := len(before) - 1; i >= 0; i-- {
		b := before[i]
		if b.ArchivedAt != nil || b.PanelID != nil {
			continue
		}
		if !isPanel(b) {
			break
		}
		row++
		if b.Beside == nil || !*b.Beside {
			break
		}
	}
	if row == 0 {
		return InvalidInput(
			apiv3.CodeInvalidField,
			"There is no panel to stand beside: this one opens the deck or a chapter.",
			"Place it below (without --beside), then the next one beside it.",
			apiv3.FieldProblem{Name: "beside", Problem: "no panel before this one"},
		)
	}
	if row >= MaxPanelsPerRow {
		return InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("A row holds %d panels at most.", MaxPanelsPerRow),
			"Place this panel below (without --beside): it opens the next row.",
			apiv3.FieldProblem{Name: "beside", Problem: "the row is full"},
		)
	}
	return nil
}

// BlocksBeforeInsertion returns the blocks that will come before a block inserted
// after `after`: nil at the end, 0 at the top.
func BlocksBeforeInsertion(blocks []Block, after *int64) []Block {
	if after == nil {
		return blocks
	}
	for i, b := range blocks {
		if b.ID == *after {
			return blocks[:i+1]
		}
	}
	return nil
}

// BlocksBefore returns the blocks that come before a block of the deck.
func BlocksBefore(blocks []Block, blockID int64) []Block {
	for i, b := range blocks {
		if b.ID == blockID {
			return blocks[:i]
		}
	}
	return nil
}

// isPanel: a live block the human sees as a panel, not as a chapter title nor as a
// content of another panel.
func isPanel(b Block) bool {
	return b.ArchivedAt == nil && b.Type != "section" && b.PanelID == nil &&
		!HeadingOnly(b)
}

// HeadingOnly reports whether a text block shows as the title of the blocks below it
// instead of a panel. A block whose agent placed it is a panel as soon as it says
// anything below its title, in its text or in its panel; an older one when IsBlockHeader does not take it for a title.
func HeadingOnly(b Block) bool {
	if len(b.Choices) > 0 || b.PanelID != nil || b.HasContents || !IsBlockHeader(b.Type, b.Content) {
		return false
	}
	return b.Beside == nil || !strings.Contains(strings.TrimSpace(*b.Content), "\n")
}
