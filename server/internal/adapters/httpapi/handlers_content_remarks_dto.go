package httpapi

import (
	"time"

	"agora/server/internal/domain"
)

func remarkToJSON(rm domain.BlockRemark) map[string]any {
	return remarkToJSONWithBlockContext(rm, 0, "")
}

func remarkToJSONWithBlockContext(rm domain.BlockRemark, blockVersion int, blockText string) map[string]any {
	anchor := parseRawJSONOrNil(rm.Anchor)
	var anchorState any
	if anchor != nil {
		quote := domain.ExtractAnchorQuote(rm.Anchor)
		if quote != "" && rm.AnchorVersion != nil {
			anchorState = domain.AnchorState(rm.AnchorVersion, blockVersion, quote, blockText)
		} else if blockVersion > 0 && rm.AnchorVersion != nil && *rm.AnchorVersion != blockVersion {
			anchorState = domain.AnchorStateModified
		} else {
			anchorState = domain.AnchorStateIntact
		}
	}
	return map[string]any{
		"id":             rm.ID,
		"block":          rm.BlockID,
		"block_id":       rm.BlockID,
		"round":          rm.Round,
		"reply_to":       rm.ReplyTo,
		"body":           rm.Body,
		"by":             actorIdentityToJSON(rm.Author),
		"author":         actorIdentityToJSON(rm.Author),
		"at":             rm.At.UTC().Format(time.RFC3339Nano),
		"created_at":     rm.At.UTC().Format(time.RFC3339Nano),
		"anchor":         anchor,
		"anchor_version": rm.AnchorVersion,
		"anchor_state":   anchorState,
		"resolved_at":    formatTimePtr(rm.ResolvedAt),
		"resolved_by":    emptyToNil(rm.ResolvedBy),
		"secret_like":    []any{},
	}
}
