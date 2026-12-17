package app

import (
	"context"
	"errors"
	"strings"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

// Helpers for adding a review deck block: per-type payload normalization,
// deck editability, round advancement and insertion position.

// blockPayloadFromInput normalizes the per-type payload of a new block: text or
// section content, optional attachment and caption.
func blockPayloadFromInput(blockType string, in AddBlockInput) (*string, *string, *int64, *domain.Refusal) {
	var (
		contentPtr *string
		captionPtr *string
		attIDPtr   *int64
	)
	switch blockType {
	case "text":
		c, ref := domain.ValidateDocumentContent(in.Content)
		if ref != nil {
			return nil, nil, nil, ref
		}
		contentPtr = &c
	case "section":
		c, ref := domain.ValidateSectionContent(in.Content)
		if ref != nil {
			return nil, nil, nil, ref
		}
		contentPtr = &c
		if in.AttachmentID != nil {
			if *in.AttachmentID <= 0 {
				return nil, nil, nil, domain.InvalidInput(
					apiv3.CodeInvalidField,
					"Attachment ID must be a positive integer.",
					"Provide a valid attachment identifier or omit it.",
					apiv3.FieldProblem{Name: "attachment", Problem: "must be a positive integer"},
				)
			}
			attIDPtr = in.AttachmentID
			capPtr, ref := blockCaptionFromInput(in.Caption)
			if ref != nil {
				return nil, nil, nil, ref
			}
			captionPtr = capPtr
		}
	case "attachment":
		if in.AttachmentID == nil || *in.AttachmentID <= 0 {
			return nil, nil, nil, domain.InvalidInput(
				apiv3.CodeInvalidField,
				"Attachment block requires an attachment ID.",
				"Provide a valid attachment identifier.",
				apiv3.FieldProblem{Name: "attachment", Problem: "must be a positive integer"},
			)
		}
		attIDPtr = in.AttachmentID
		capPtr, ref := blockCaptionFromInput(in.Caption)
		if ref != nil {
			return nil, nil, nil, ref
		}
		captionPtr = capPtr
	}
	return contentPtr, captionPtr, attIDPtr, nil
}

// blockCaptionFromInput trims and length-checks an optional block caption.
func blockCaptionFromInput(raw string) (*string, *domain.Refusal) {
	if cap := strings.TrimSpace(raw); cap != "" {
		if len(cap) > domain.BlockCaptionMaxLen {
			return nil, domain.InvalidInput(apiv3.CodeInvalidField, "Caption exceeds 500 characters.", "Shorten the caption.")
		}
		return &cap, nil
	}
	return nil, nil
}

// addBlockDeck loads the target deck, checks its editability and audience fit.
func (s *ContentService) addBlockDeck(ctx context.Context, actor domain.Actor, threadID int64, deckID *int64, in AddBlockInput, choices []domain.DeckChoice) (domain.Deck, error) {
	deck, err := s.getDeckResolvingLegacy(ctx, threadID, *deckID, true)
	if err != nil {
		return domain.Deck{}, err
	}
	*deckID = deck.ID
	if deck.ArchivedAt != nil {
		return domain.Deck{}, domain.Conflict(apiv3.CodeDocumentArchived, "Cannot add a block to an archived deck.", "Restore the deck first.")
	}
	if ref := domain.CheckChoicesAudience(choices, deck.Audience); ref != nil {
		return domain.Deck{}, ref
	}
	if err := s.checkDeckEditableInThreadTx(ctx, actor, threadID, *deckID, false); err != nil {
		return domain.Deck{}, err
	}
	if in.Beside {
		if ref := domain.CheckBeside(domain.BlocksBeforeInsertion(deck.Blocks, in.After)); ref != nil {
			return domain.Deck{}, ref
		}
	}
	return deck, nil
}

// addBlockRound returns the round a new block lands in, advancing a reviewed
// deck to its next round first.
func (s *ContentService) addBlockRound(ctx context.Context, deck domain.Deck) (int, error) {
	blockRound := deck.Round
	if blockRound <= 0 {
		blockRound = 1
	}
	if deck.State == "reviewed" {
		nextRound, err := s.repo.AdvanceDeckToNextRound(ctx, deck.ID)
		if err != nil {
			return 0, err
		}
		blockRound = nextRound
	}
	return blockRound, nil
}

// ensureAddBlockAttachment verifies that a referenced attachment exists.
func (s *ContentService) ensureAddBlockAttachment(ctx context.Context, threadID int64, attIDPtr *int64) error {
	if attIDPtr == nil {
		return nil
	}
	if _, err := s.repo.GetAttachment(ctx, threadID, *attIDPtr); err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.NotFound(apiv3.CodeAttachmentMissing, "Attachment not found in this thread.", "Verify the attachment ID.")
		}
		return err
	}
	return nil
}

// addBlockTargetPosition resolves the insertion position of a new block from
// its optional after/panel anchor.
func (s *ContentService) addBlockTargetPosition(ctx context.Context, threadID, deckID int64, after *int64, blocks []domain.Block) (int, error) {
	targetPos := 0
	if after == nil {
		return targetPos, nil
	}
	if *after < 0 {
		return 0, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Block 'after' reference must be 0 or a positive block ID.",
			"Pass 0 to insert at the top, or an existing block ID.",
			apiv3.FieldProblem{Name: "after", Problem: "must be >= 0"},
		)
	}
	if *after == 0 {
		return 1, nil
	}
	anchor, err := s.repo.GetBlock(ctx, threadID, *after)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return 0, domain.NotFound(apiv3.CodeNotFound, "Anchor block for 'after' was not found in this thread.", "Verify the block ID.")
		}
		return 0, err
	}
	if anchor.DeckID != deckID {
		return 0, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Anchor block belongs to a different deck.",
			"Choose a block within the same review deck.",
			apiv3.FieldProblem{Name: "after", Problem: "must belong to the target deck"},
		)
	}
	return domain.PanelEnd(blocks, anchor) + 1, nil
}
