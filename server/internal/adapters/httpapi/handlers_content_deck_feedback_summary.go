package httpapi

import (
	"encoding/json"
	"fmt"
	"strings"

	"agora/server/internal/domain"
)

func truncateText(s string, maxLen int) string {
	s = strings.TrimSpace(s)
	runes := []rune(s)
	if len(runes) <= maxLen {
		return s
	}
	if maxLen <= 1 {
		return "…"
	}
	return strings.TrimSpace(string(runes[:maxLen-1])) + "…"
}

func blockExcerptText(b domain.Block, maxLen int) string {
	if b.Type == "attachment" {
		if b.Caption != nil && strings.TrimSpace(*b.Caption) != "" {
			return truncateText(*b.Caption, maxLen)
		}
		if b.Attachment != nil && b.Attachment.Name != "" {
			return truncateText(b.Attachment.Name, maxLen)
		}
		return fmt.Sprintf("block #%d", b.ID)
	}
	if b.Content == nil {
		return fmt.Sprintf("block #%d", b.ID)
	}
	for _, line := range strings.Split(*b.Content, "\n") {
		clean := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), "#"))
		if clean != "" {
			return truncateText(clean, maxLen)
		}
	}
	return fmt.Sprintf("block #%d", b.ID)
}

func choiceLabelFor(status string, choices []domain.DeckChoice) string {
	for _, c := range choices {
		if c.Key == status && c.Label != "" {
			return c.Label
		}
	}
	return status
}

func buildFeedbackSummaries(deck domain.Deck, blocks []domain.Block, remarks []domain.BlockRemark) (shortSummary, detail string) {
	liveBlocks := make([]domain.Block, 0, len(blocks))
	byID := make(map[int64]domain.Block, len(blocks))
	for _, b := range blocks {
		if b.ArchivedAt != nil {
			continue
		}
		liveBlocks = append(liveBlocks, b)
		byID[b.ID] = b
	}
	choices := domain.DeckChoicesOf(liveBlocks)

	shortParts := make([]string, 0, 2)
	detailLines := make([]string, 0, 16)

	if deck.Nature == "decide" {
		counts := make(map[string]int)
		byStatus := make(map[string][]string)
		for _, b := range liveBlocks {
			if b.Type == "section" {
				continue
			}
			st := "to_review"
			if b.Status != nil && strings.TrimSpace(*b.Status) != "" {
				st = strings.TrimSpace(*b.Status)
			}
			if st != "to_review" && st != "a_voir" {
				counts[st]++
				byStatus[st] = append(byStatus[st], fmt.Sprintf("`#%d` (%s)", b.ID, blockExcerptText(b, 44)))
			}
		}
		if len(counts) > 0 {
			order := make([]string, 0, len(counts))
			seen := make(map[string]bool, len(counts))
			for _, c := range choices {
				if counts[c.Key] > 0 {
					order = append(order, c.Key)
					seen[c.Key] = true
				}
			}
			for k := range counts {
				if !seen[k] {
					order = append(order, k)
				}
			}
			tallyParts := make([]string, 0, len(order))
			for _, k := range order {
				lbl := strings.ToLower(choiceLabelFor(k, choices))
				tallyParts = append(tallyParts, fmt.Sprintf("%d %s", counts[k], lbl))
			}
			shortParts = append(shortParts, strings.Join(tallyParts, ", "))
			detailLines = append(detailLines, "- **Decisions**: "+strings.Join(tallyParts, ", "))
			for _, k := range order {
				xs := byStatus[k]
				if len(xs) == 0 {
					continue
				}
				shown := xs
				suffix := ""
				if len(xs) > 8 {
					shown = xs[:8]
					suffix = fmt.Sprintf(" +%d", len(xs)-8)
				}
				detailLines = append(detailLines, fmt.Sprintf("  - **%s** (%d): %s%s", choiceLabelFor(k, choices), len(xs), strings.Join(shown, ", "), suffix))
			}
		}
	}

	if len(remarks) > 0 {
		if len(remarks) == 1 {
			shortParts = append(shortParts, "1 remark")
		} else {
			shortParts = append(shortParts, fmt.Sprintf("%d remarks", len(remarks)))
		}
		detailLines = append(detailLines, fmt.Sprintf("- **Remarks (%d)**:", len(remarks)))
		limit := len(remarks)
		if limit > 25 {
			limit = 25
		}
		for _, rm := range remarks[:limit] {
			txt := truncateText(strings.Join(strings.Fields(rm.Body), " "), 260)
			if rm.BlockID != nil {
				target := fmt.Sprintf("`#%d`", *rm.BlockID)
				if blk, ok := byID[*rm.BlockID]; ok {
					target += " · " + blockExcerptText(blk, 36)
				}
				if len(rm.Anchor) > 0 {
					var anchorMap map[string]any
					if json.Unmarshal(rm.Anchor, &anchorMap) == nil {
						if q, ok := anchorMap["quote"].(string); ok && strings.TrimSpace(q) != "" {
							target += fmt.Sprintf(" (\"*%s*\")", truncateText(q, 70))
						} else if q, ok := anchorMap["citation"].(string); ok && strings.TrimSpace(q) != "" {
							target += fmt.Sprintf(" (\"*%s*\")", truncateText(q, 70))
						}
					}
				}
				detailLines = append(detailLines, fmt.Sprintf("  - On %s (`odea block read %d %d`): %s", target, deck.ThreadID, *rm.BlockID, txt))
			} else {
				detailLines = append(detailLines, fmt.Sprintf("  - Global: %s", txt))
			}
		}
		if len(remarks) > 25 {
			detailLines = append(detailLines, fmt.Sprintf("  - *… and %d more remark(s) in the document.*", len(remarks)-25))
		}
	}

	return strings.Join(shortParts, " · "), strings.Join(detailLines, "\n")
}
