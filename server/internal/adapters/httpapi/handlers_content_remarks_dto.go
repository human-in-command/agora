package httpapi

import (
	"time"

	"agora/server/internal/domain"
)

// remarkResponse is the remark wire shape, on a deck and inside a block. Fields
// follow the sorted JSON names, the order the former map encoder used.
// anchor stays untyped: it is the remark's own JSON, returned as stored.
type remarkResponse struct {
	Anchor        any                   `json:"anchor"`
	AnchorState   *string               `json:"anchor_state"`
	AnchorVersion *int                  `json:"anchor_version"`
	At            string                `json:"at"`
	Author        actorIdentityResponse `json:"author"`
	Block         *int64                `json:"block"`
	BlockID       *int64                `json:"block_id"`
	Body          string                `json:"body"`
	By            actorIdentityResponse `json:"by"`
	CreatedAt     string                `json:"created_at"`
	ID            int64                 `json:"id"`
	ReplyTo       *int64                `json:"reply_to"`
	ResolvedAt    *string               `json:"resolved_at"`
	ResolvedBy    *string               `json:"resolved_by"`
	Round         int                   `json:"round"`
	SecretLike    []any                 `json:"secret_like"`
}

func remarkToJSON(rm domain.BlockRemark) remarkResponse {
	return remarkToJSONWithBlockContext(rm, 0, "")
}

func remarkToJSONWithBlockContext(rm domain.BlockRemark, blockVersion int, blockText string) remarkResponse {
	anchor := parseRawJSONOrNil(rm.Anchor)
	var anchorState *string
	if anchor != nil {
		quote := domain.ExtractAnchorQuote(rm.Anchor)
		var state string
		if quote != "" && rm.AnchorVersion != nil {
			state = domain.AnchorState(rm.AnchorVersion, blockVersion, quote, blockText)
		} else if blockVersion > 0 && rm.AnchorVersion != nil && *rm.AnchorVersion != blockVersion {
			state = domain.AnchorStateModified
		} else {
			state = domain.AnchorStateIntact
		}
		anchorState = &state
	}
	at := rm.At.UTC().Format(time.RFC3339Nano)
	return remarkResponse{
		ID:            rm.ID,
		Block:         rm.BlockID,
		BlockID:       rm.BlockID,
		Round:         rm.Round,
		ReplyTo:       rm.ReplyTo,
		Body:          rm.Body,
		By:            actorIdentityToJSON(rm.Author),
		Author:        actorIdentityToJSON(rm.Author),
		At:            at,
		CreatedAt:     at,
		Anchor:        anchor,
		AnchorVersion: rm.AnchorVersion,
		AnchorState:   anchorState,
		ResolvedAt:    optionalTimeString(rm.ResolvedAt),
		ResolvedBy:    optionalString(rm.ResolvedBy),
		SecretLike:    []any{},
	}
}
