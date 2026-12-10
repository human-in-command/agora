package domain

import "testing"

func TestAwaitedDecisionsCountPanels(t *testing.T) {
	kept := "kept"
	human := []BlockRemark{{Author: ActorIdentity{AgentType: "human"}}}
	choices := DefaultDeckChoices()
	first, third := int64(1), int64(3)
	blocks := []Block{
		{ID: 1, Choices: choices},
		{ID: 2, PanelID: &first},
		{ID: 3, Choices: choices},
		{ID: 4, PanelID: &third, Remarks: human}, // answers its whole panel
		{ID: 5, Choices: choices, Status: &kept},
		{ID: 6},
	}
	if got := AwaitedDecisions(blocks); got != 1 {
		t.Errorf("awaited decisions: %d, want 1", got)
	}
	if got := DecisionTally(blocks); got != "1 kept, 1 commented, 1 to review" {
		t.Errorf("tally: %q", got)
	}
}

func TestCheckPanelOpen(t *testing.T) {
	kept, text := "kept", "Body"
	first := int64(1)
	blocks := []Block{
		{ID: 1, Type: "text", Content: &text},
		{ID: 2, Type: "attachment", PanelID: &first},
		{ID: 3, Type: "section", Content: &text},
		{ID: 4, Type: "text", Content: &text, Status: &kept},
		{ID: 5, Type: "text", Content: &text, ArchivedAt: archivedAt()},
	}
	for id, ok := range map[int64]bool{1: true, 2: false, 3: false, 4: false, 5: false, 6: false} {
		if ref := CheckPanelOpen(blocks, id); (ref == nil) != ok {
			t.Errorf("panel %d: accepted %v, want %v", id, ref == nil, ok)
		}
	}
}

func TestCheckPanelContent(t *testing.T) {
	if CheckPanelContent("attachment", false, false, false) != nil {
		t.Error("an image must be accepted")
	}
	for name, ref := range map[string]*Refusal{
		"section": CheckPanelContent("section", false, false, false),
		"choices": CheckPanelContent("text", true, false, false),
		"beside":  CheckPanelContent("text", false, true, false),
		"after":   CheckPanelContent("text", false, false, true),
	} {
		if ref == nil {
			t.Errorf("%s must be refused", name)
		}
	}
}

func TestPanelContentsDoNotCountAsPanels(t *testing.T) {
	no, yes := false, true
	heading, body := "## C", "Body"
	first := int64(1)
	blocks := []Block{
		{ID: 1, Position: 1, Type: "text", Content: &heading, Beside: &no, HasContents: true},
		{ID: 2, Position: 2, Type: "attachment", PanelID: &first, Beside: &no},
		{ID: 3, Position: 3, Type: "attachment", PanelID: &first, Beside: &no},
		{ID: 4, Position: 4, Type: "text", Content: &body, Beside: &yes},
	}
	if HeadingOnly(blocks[0]) {
		t.Error("the title of a panel with contents is not a chapter title")
	}
	if ref := CheckBeside(blocks); ref != nil {
		t.Errorf("a row of two panels has room for a third: %v", ref)
	}
	if ref := CheckBeside(blocks[:3]); ref != nil {
		t.Errorf("a panel with contents can have a neighbor: %v", ref)
	}
	if got := PanelEnd(blocks, blocks[0]); got != 3 {
		t.Errorf("the panel ends at %d, want 3", got)
	}
	if got := PanelEnd(blocks, blocks[3]); got != 4 {
		t.Errorf("a panel alone ends at %d, want 4", got)
	}
}
