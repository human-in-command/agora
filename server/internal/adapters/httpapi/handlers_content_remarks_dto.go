package httpapi

import (
	"encoding/json"
	"time"

	"odea/server/internal/domain"
)

// Wire shapes of the remark routes. Fields follow the sorted JSON names, the
// order the former map encoder used, so the bytes on the wire do not change.
// Lists: every []string and item list below is built non-nil and goes out as
// [], never null.

// remarkResponse is the remark wire shape, on a deck and inside a block.
// anchor is the remark's own JSON, returned as stored (storedJSON).
// secret_like is always empty: remarks are not scanned for secrets.
type remarkResponse struct {
	Anchor        json.RawMessage           `json:"anchor"`
	AnchorState   *domain.RemarkAnchorState `json:"anchor_state"`
	AnchorVersion *int                      `json:"anchor_version"`
	At            string                    `json:"at"`
	Author        actorIdentityResponse     `json:"author"`
	Block         *int64                    `json:"block"`
	BlockID       *int64                    `json:"block_id"`
	Body          string                    `json:"body"`
	By            actorIdentityResponse     `json:"by"`
	CreatedAt     string                    `json:"created_at"`
	ID            int64                     `json:"id"`
	ReplyTo       *int64                    `json:"reply_to"`
	ResolvedAt    *string                   `json:"resolved_at"`
	ResolvedBy    *string                   `json:"resolved_by"`
	Round         int                       `json:"round"`
	SecretLike    []json.RawMessage         `json:"secret_like"`
}

// deckRemarkItem is one remark in the remark list of a deck. resolved_by is the
// resolver's name, "" (never null) while the remark is open.
type deckRemarkItem struct {
	Anchor        json.RawMessage           `json:"anchor"`
	AnchorState   *domain.RemarkAnchorState `json:"anchor_state"`
	AnchorVersion *int                      `json:"anchor_version"`
	Author        actorIdentityResponse     `json:"author"`
	Block         *int64                    `json:"block"`
	BlockID       *int64                    `json:"block_id"`
	Body          string                    `json:"body"`
	CreatedAt     string                    `json:"created_at"`
	ID            int64                     `json:"id"`
	ResolvedAt    *string                   `json:"resolved_at"`
	ResolvedBy    string                    `json:"resolved_by"`
	ThreadID      int64                     `json:"thread_id"`
}

// deckRemarkListResponse is GET .../decks/{id}/remarks. next_cursor is null on
// the last page; refs is present only when a body names a visible target.
type deckRemarkListResponse struct {
	HasMore    bool              `json:"has_more"`
	Items      []deckRemarkItem  `json:"items"`
	NextCursor *string           `json:"next_cursor"`
	Refs       *textRefsResponse `json:"refs,omitempty"`
	Total      int               `json:"total"`
}

// globalRemarkResponse is a remark on the whole deck, just written: no block, no
// anchor, not resolved, so those keys are always null.
type globalRemarkResponse struct {
	Anchor        json.RawMessage           `json:"anchor"`
	AnchorState   *domain.RemarkAnchorState `json:"anchor_state"`
	AnchorVersion *int                      `json:"anchor_version"`
	At            string                    `json:"at"`
	Author        actorIdentityResponse     `json:"author"`
	Block         *int64                    `json:"block"`
	BlockID       *int64                    `json:"block_id"`
	Body          string                    `json:"body"`
	By            actorIdentityResponse     `json:"by"`
	CreatedAt     string                    `json:"created_at"`
	ID            int64                     `json:"id"`
	ResolvedAt    *string                   `json:"resolved_at"`
	ResolvedBy    *string                   `json:"resolved_by"`
	Round         int                       `json:"round"`
}

// globalRemarkCreatedResponse is POST .../decks/{id}/remarks.
type globalRemarkCreatedResponse struct {
	DocumentID int64                `json:"document_id"`
	Remark     globalRemarkResponse `json:"remark"`
	Woken      []string             `json:"woken"`
}

// blockRemarkCreatedResponse is POST .../blocks/{id}/remarks. anchor_resumed and
// replies_to are present only on a reply.
type blockRemarkCreatedResponse struct {
	AnchorResumed *bool          `json:"anchor_resumed,omitempty"`
	BlockID       int64          `json:"block_id"`
	Remark        remarkResponse `json:"remark"`
	RepliesTo     *int64         `json:"replies_to,omitempty"`
	Woken         []string       `json:"woken"`
}

// remarkResolutionResponse is POST .../remarks/{id}/resolve and /reopen.
type remarkResolutionResponse struct {
	Already bool           `json:"already"`
	Remark  remarkResponse `json:"remark"`
}

func remarkToJSON(rm domain.BlockRemark) remarkResponse {
	return remarkToJSONWithBlockContext(rm, 0, "")
}

func remarkToJSONWithBlockContext(rm domain.BlockRemark, blockVersion int, blockText string) remarkResponse {
	anchor := storedJSON(rm.Anchor)
	var anchorState *domain.RemarkAnchorState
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
		anchorState = ptrOf(domain.RemarkAnchorState(state))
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
		SecretLike:    []json.RawMessage{},
	}
}

// deckRemarkAnchor reads the stored anchor of a remark in a deck's remark list.
// Its state is "modified" when the block moved on from the version the anchor
// was made on, "intact" otherwise. Without a parsable, non-empty JSON object
// both are nil.
func deckRemarkAnchor(anchorRaw []byte, anchorVer, blockVersion *int) (json.RawMessage, *domain.RemarkAnchorState) {
	var fields map[string]json.RawMessage
	if len(anchorRaw) == 0 || json.Unmarshal(anchorRaw, &fields) != nil || len(fields) == 0 {
		return nil, nil
	}
	state := domain.RemarkAnchorState(domain.AnchorStateIntact)
	if anchorVer != nil && blockVersion != nil && *anchorVer != *blockVersion {
		state = domain.AnchorStateModified
	}
	return storedJSON(anchorRaw), &state
}
