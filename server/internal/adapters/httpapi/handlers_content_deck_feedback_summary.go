package httpapi

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"odea/server/internal/domain"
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

	shortParts := make([]string, 0, 2)
	detailLines := make([]string, 0, 16)

	if deck.Nature == "decide" {
		if tally, lines := decisionTallySummary(liveBlocks); tally != "" {
			shortParts = append(shortParts, tally)
			detailLines = append(detailLines, lines...)
		}
	}
	if len(remarks) > 0 {
		shortParts = append(shortParts, remarkCountLabel(len(remarks)))
		detailLines = append(detailLines, remarkSummaryLines(deck.ThreadID, remarks, byID)...)
	}

	return strings.Join(shortParts, " · "), strings.Join(detailLines, "\n")
}

// decisionTallySummary counts the decisions taken on the live blocks, by status.
// It returns the tally ("2 yes, 1 no") and the detail lines, or an empty tally
// when no block has a decision yet.
func decisionTallySummary(liveBlocks []domain.Block) (string, []string) {
	choices := domain.DeckChoicesOf(liveBlocks)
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
	if len(counts) == 0 {
		return "", nil
	}
	order := make([]string, 0, len(counts))
	seen := make(map[string]bool, len(counts))
	for _, c := range choices {
		if counts[c.Key] > 0 {
			order = append(order, c.Key)
			seen[c.Key] = true
		}
	}
	// Statuses no choice names keep a stable order: sorted by key, after the
	// known statuses, so the tally never depends on map iteration order.
	var unknown []string
	for k := range counts {
		if !seen[k] {
			unknown = append(unknown, k)
		}
	}
	sort.Strings(unknown)
	order = append(order, unknown...)
	tallyParts := make([]string, 0, len(order))
	for _, k := range order {
		lbl := strings.ToLower(choiceLabelFor(k, choices))
		tallyParts = append(tallyParts, fmt.Sprintf("%d %s", counts[k], lbl))
	}
	tally := strings.Join(tallyParts, ", ")
	lines := []string{"- **Decisions**: " + tally}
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
		lines = append(lines, fmt.Sprintf("  - **%s** (%d): %s%s", choiceLabelFor(k, choices), len(xs), strings.Join(shown, ", "), suffix))
	}
	return tally, lines
}

func remarkCountLabel(n int) string {
	if n == 1 {
		return "1 remark"
	}
	return fmt.Sprintf("%d remarks", n)
}

// remarkSummaryLines lists the first 25 remarks, on their block when they have
// one, and says how many more the document holds.
func remarkSummaryLines(threadID int64, remarks []domain.BlockRemark, byID map[int64]domain.Block) []string {
	lines := []string{fmt.Sprintf("- **Remarks (%d)**:", len(remarks))}
	limit := len(remarks)
	if limit > 25 {
		limit = 25
	}
	for _, rm := range remarks[:limit] {
		txt := truncateText(strings.Join(strings.Fields(rm.Body), " "), 260)
		if rm.BlockID == nil {
			lines = append(lines, fmt.Sprintf("  - Global: %s", txt))
			continue
		}
		target := fmt.Sprintf("`#%d`", *rm.BlockID)
		if blk, ok := byID[*rm.BlockID]; ok {
			target += " · " + blockExcerptText(blk, 36)
		}
		target += remarkAnchorSuffix(rm.Anchor)
		lines = append(lines, fmt.Sprintf("  - On %s (`odea block read %d %d`): %s", target, threadID, *rm.BlockID, txt))
	}
	if len(remarks) > 25 {
		lines = append(lines, fmt.Sprintf("  - *… and %d more remark(s) in the document.*", len(remarks)-25))
	}
	return lines
}

type remarkAnchorQuote struct {
	Citation json.RawMessage `json:"citation"`
	Quote    json.RawMessage `json:"quote"`
}

// remarkAnchorSuffix quotes the text a remark is anchored to, or returns nothing
// when the anchor holds no usable quote or citation.
func remarkAnchorSuffix(anchor []byte) string {
	if len(anchor) == 0 {
		return ""
	}
	var parsed remarkAnchorQuote
	if json.Unmarshal(anchor, &parsed) != nil {
		return ""
	}
	for _, raw := range []json.RawMessage{parsed.Quote, parsed.Citation} {
		var q string
		if len(raw) > 0 && json.Unmarshal(raw, &q) == nil && strings.TrimSpace(q) != "" {
			return fmt.Sprintf(" (\"*%s*\")", truncateText(q, 70))
		}
	}
	return ""
}
