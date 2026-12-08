package httpapi

import (
	"context"

	"agora/server/internal/domain"
)

// blockVersionSnapshot holds the fields of a historical block_versions row
// needed to surface a superseded verdict and previous content for inline diff.
type blockVersionSnapshot struct {
	Version int
	Status  *string
	Content *string
}

// derivePreviousVerdictAndContent inspects historical versions of a block
// (sorted newest-first) and returns:
//   - prevVerdict: {"status": ..., "version": ...} when the block's current
//     status is undecided (nil / "" / "to_review" / "a_voir") and an earlier
//     version had a recorded verdict.
//   - prevContent: the content of that previously decided version (or the most
//     recent earlier version whose content differs from currentContent) so the
//     UI can render an inline diff.
func derivePreviousVerdictAndContent(
	currentVersion int,
	currentStatus string,
	currentContent string,
	historyDesc []blockVersionSnapshot,
) (prevVerdict map[string]any, prevContent *string) {
	curStatusPtr := &currentStatus
	if currentStatus == "" {
		curStatusPtr = nil
	}
	curDecided := domain.IsBlockDecided(curStatusPtr)

	for _, h := range historyDesc {
		if h.Version >= currentVersion {
			continue
		}
		if !curDecided && prevVerdict == nil && domain.IsBlockDecided(h.Status) {
			prevVerdict = map[string]any{
				"status":  *h.Status,
				"version": h.Version,
			}
			if h.Content != nil && *h.Content != currentContent {
				cp := *h.Content
				prevContent = &cp
			}
		}
		if prevContent == nil && h.Content != nil && *h.Content != currentContent {
			cp := *h.Content
			prevContent = &cp
		}
		if (curDecided || prevVerdict != nil) && prevContent != nil {
			break
		}
	}
	return prevVerdict, prevContent
}

// enrichBlocksWithPreviousVerdicts attaches previous_verdict and
// previous_content to serialized block maps in a single batch SQL query.
func (rt *Router) enrichBlocksWithPreviousVerdicts(ctx context.Context, blocks []map[string]any) {
	if rt.deps.DB == nil || len(blocks) == 0 {
		return
	}
	var ids []int64
	for _, b := range blocks {
		ver, _ := b["version"].(int)
		if ver <= 1 {
			continue
		}
		if id, ok := b["id"].(int64); ok && id > 0 {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return
	}
	rows, err := rt.deps.DB.Query(ctx, `
		SELECT block_id, version, status, content
		FROM block_versions
		WHERE block_id = ANY($1)
		ORDER BY block_id, version DESC
	`, ids)
	if err != nil {
		return
	}
	defer rows.Close()

	byBlock := make(map[int64][]blockVersionSnapshot, len(ids))
	for rows.Next() {
		var (
			bid int64
			sn  blockVersionSnapshot
		)
		if rows.Scan(&bid, &sn.Version, &sn.Status, &sn.Content) == nil {
			byBlock[bid] = append(byBlock[bid], sn)
		}
	}
	for _, b := range blocks {
		id, ok := b["id"].(int64)
		if !ok {
			continue
		}
		hist := byBlock[id]
		if len(hist) == 0 {
			continue
		}
		ver, _ := b["version"].(int)
		curStatus := mapStringVal(b, "status")
		curContent := mapStringVal(b, "content")
		prevVerdict, prevContent := derivePreviousVerdictAndContent(ver, curStatus, curContent, hist)
		if prevVerdict != nil {
			b["previous_verdict"] = prevVerdict
		}
		if prevContent != nil {
			b["previous_content"] = *prevContent
		}
	}
}

func mapStringVal(m map[string]any, key string) string {
	switch v := m[key].(type) {
	case string:
		return v
	case *string:
		if v != nil {
			return *v
		}
	}
	return ""
}
