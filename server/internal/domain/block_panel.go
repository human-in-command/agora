package domain

import (
	"fmt"

	"agora/shared/apiv3"
)

// A panel is the block that opens it, followed by the blocks filed in it (PanelID).
// Remarks target one of these blocks; the choices, the verdict and the place of the
// panel are those of the block that opens it.

// PanelOf returns the block that opens the panel of a block: itself, unless it is
// filed in the panel of another.
func PanelOf(b Block) int64 {
	if b.PanelID != nil {
		return *b.PanelID
	}
	return b.ID
}

// CheckPanelContent refuses to a content what belongs to its whole panel.
func CheckPanelContent(blockType string, choices, beside, after bool) *Refusal {
	switch {
	case blockType == "section":
		return InvalidInput(
			apiv3.CodeInvalidField,
			"A section is not a content of a panel: it opens a chapter.",
			"Add the section without 'panel', then panels below it.",
			apiv3.FieldProblem{Name: "panel", Problem: "not supported on sections"},
		)
	case choices:
		return InvalidInput(
			apiv3.CodeInvalidChoices,
			"The decision bears on the whole panel, not on one of its contents.",
			"Give the choices to the block that opens the panel.",
			apiv3.FieldProblem{Name: "choices", Problem: "not supported on a content of a panel"},
		)
	case beside:
		return InvalidInput(
			apiv3.CodeInvalidField,
			"A content stays inside its panel: the whole panel stands beside another.",
			"Place the block that opens the panel.",
			apiv3.FieldProblem{Name: "beside", Problem: "not supported on a content of a panel"},
		)
	case after:
		return InvalidInput(
			apiv3.CodeInvalidField,
			"A content joins the end of its panel.",
			"Drop 'after', then move the block inside its panel if needed.",
			apiv3.FieldProblem{Name: "after", Problem: "not supported with 'panel'"},
		)
	}
	return nil
}

// CheckPanelOpen refuses to file a block in something else than a panel waiting for
// its verdict. `blocks` are those of the deck.
func CheckPanelOpen(blocks []Block, panelID int64) *Refusal {
	refuse := func(why, whatToDo string) *Refusal {
		return InvalidInput(apiv3.CodeInvalidField, why, whatToDo,
			apiv3.FieldProblem{Name: "panel", Problem: "must be the block that opens a panel of this deck"})
	}
	for _, b := range blocks {
		if b.ID != panelID {
			continue
		}
		switch {
		case b.ArchivedAt != nil:
			return refuse("This panel is archived.", "Restore it first.")
		case b.Type == "section":
			return refuse("A section holds panels, not contents.", "Add a panel below it, without 'panel'.")
		case b.PanelID != nil:
			return refuse(fmt.Sprintf("Block #%d is itself a content of a panel.", b.ID),
				fmt.Sprintf("Pass the block that opens the panel: %d.", *b.PanelID))
		case IsBlockDecided(b.Status):
			return refuse("The human already decided on this panel.",
				"Edit one of its contents, which asks the decision again, or add a new panel.")
		}
		return nil
	}
	return refuse(fmt.Sprintf("There is no panel #%d in this deck.", panelID), "Read the deck again.")
}

// CheckMoveInPanel refuses to move a content out of its panel. `panelID` is the panel of
// the moved block, `target` the one of the block it would follow (0: none).
func CheckMoveInPanel(panelID, target int64) *Refusal {
	if panelID == target {
		return nil
	}
	return InvalidInput(
		apiv3.CodeInvalidField,
		"A content stays inside its panel.",
		"Move it after another content of the same panel, or move the block that opens the panel: its contents follow.",
		apiv3.FieldProblem{Name: "after", Problem: "must belong to the same panel"},
	)
}

// PanelEnd returns the position of the last block of the panel that holds a block.
func PanelEnd(blocks []Block, block Block) int {
	end := block.Position
	for _, b := range blocks {
		if PanelOf(b) == PanelOf(block) && b.Position > end {
			end = b.Position
		}
	}
	return end
}

// AwaitedDecisions counts the panels that still wait for the human: they offer choices,
// none is taken, and no human remark on any of their contents answers them.
func AwaitedDecisions(blocks []Block) int {
	commented := panelsCommentedByHuman(blocks)
	n := 0
	for _, b := range blocks {
		if BlockAwaitsDecision(b) && !commented[b.ID] {
			n++
		}
	}
	return n
}

// panelsCommentedByHuman are the panels a human left a remark in, by the block that
// opens them.
func panelsCommentedByHuman(blocks []Block) map[int64]bool {
	out := map[int64]bool{}
	for _, b := range blocks {
		if BlockCommentedByHuman(b) {
			out[PanelOf(b)] = true
		}
	}
	return out
}
