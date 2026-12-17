package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

// Review deck blocks: detail, addition, status, remarks and proposals.

// AddBlockInput carries parameters for adding a block to a review deck.
type AddBlockInput struct {
	Type         string
	Content      string
	AttachmentID *int64
	Caption      string
	Choices      []domain.DeckChoice
	Beside       bool   // beside the panel before it, below otherwise
	Panel        *int64 // the block that opens the panel this one joins; nil: a panel of its own
	After        *int64
	Confirm      bool
}

// SetBlockStatusInput carries parameters for setting an operator verdict on a block.
type SetBlockStatusInput struct {
	Status  *string
	Version int
}

// AddBlockRemarkInput carries parameters for posting a remark on a block.
type AddBlockRemarkInput struct {
	Body          string
	Anchor        []byte
	AnchorVersion *int
	ReplyTo       *int64
}

// CreateBlockProposalInput carries parameters for opening a proposal on a block.
type CreateBlockProposalInput struct {
	Operation   string
	Content     *string
	Caption     *string
	Reason      *string
	VersionBase int
}

// AddBlock appends a new block to an existing review deck.
func (s *ContentService) AddBlock(ctx context.Context, actor domain.Actor, threadID, deckID int64, in AddBlockInput) (domain.Block, error) {
	_, agentID, sessionID, err := s.requireThreadWriter(ctx, actor, threadID)
	if err != nil {
		return domain.Block{}, err
	}
	blockType, ref := domain.NormalizeBlockType(in.Type)
	if ref != nil {
		return domain.Block{}, ref
	}
	contentPtr, captionPtr, attIDPtr, ref := blockPayloadFromInput(blockType, in)
	if ref != nil {
		return domain.Block{}, ref
	}

	choices, ref := domain.ValidateBlockChoices(blockType, in.Choices)
	if ref != nil {
		return domain.Block{}, ref
	}
	if in.Panel != nil {
		if ref := domain.CheckPanelContent(blockType, len(choices) > 0, in.Beside, in.After != nil); ref != nil {
			return domain.Block{}, ref
		}
	}
	if in.Beside {
		if ref := domain.CheckBesideType(blockType); ref != nil {
			return domain.Block{}, ref
		}
	}

	now := s.clock.Now().UTC()
	var created domain.Block
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		created, err = s.addBlockInTx(txCtx, actor, threadID, deckID, in, blockType, choices, contentPtr, captionPtr, attIDPtr, agentID, sessionID, now)
		return err
	})
	if err != nil {
		return domain.Block{}, err
	}
	return created, nil
}

// addBlockInTx runs the transactional part of AddBlock: deck checks, round,
// anchor resolution, block creation and nature refresh.
func (s *ContentService) addBlockInTx(ctx context.Context, actor domain.Actor, threadID, deckID int64, in AddBlockInput, blockType string, choices []domain.DeckChoice, contentPtr, captionPtr *string, attIDPtr *int64, agentID int64, sessionID *int64, now time.Time) (domain.Block, error) {
	deck, err := s.addBlockDeck(ctx, actor, threadID, &deckID, in, choices)
	if err != nil {
		return domain.Block{}, err
	}
	blockRound, err := s.addBlockRound(ctx, deck)
	if err != nil {
		return domain.Block{}, err
	}
	if err := s.ensureAddBlockAttachment(ctx, threadID, attIDPtr); err != nil {
		return domain.Block{}, err
	}
	after := in.After
	if in.Panel != nil {
		if ref := domain.CheckPanelOpen(deck.Blocks, *in.Panel); ref != nil {
			return domain.Block{}, ref
		}
		after = in.Panel
	}
	targetPos, err := s.addBlockTargetPosition(ctx, threadID, deckID, after, deck.Blocks)
	if err != nil {
		return domain.Block{}, err
	}
	b, err := s.repo.CreateBlock(ctx, domain.Block{
		Status:         domain.UndecidedBlockStatus(choices),
		Choices:        choices,
		Beside:         &in.Beside,
		PanelID:        in.Panel,
		DeckID:         deckID,
		ThreadID:       deck.OriginThreadID,
		Position:       targetPos,
		Round:          blockRound,
		Type:           blockType,
		Content:        contentPtr,
		AttachmentID:   attIDPtr,
		Caption:        captionPtr,
		CreatedBy:      agentID,
		CreatedSession: sessionID,
		OwnerAgent:     agentID,
	}, now)
	if err != nil {
		return domain.Block{}, err
	}
	if err := s.repo.RefreshDeckNature(ctx, deckID); err != nil {
		return domain.Block{}, err
	}
	return b, nil
}

// normalizeBlockStatusInput trims a status and maps its legacy French spellings.
func normalizeBlockStatusInput(raw *string) *string {
	if raw == nil {
		return nil
	}
	st := strings.TrimSpace(*raw)
	switch st {
	case "retenu":
		st = "kept"
	case "a_refaire":
		st = "to_redo"
	case "ecarte":
		st = "discarded"
	case "a_voir":
		st = "to_review"
	}
	if st == "" {
		return nil
	}
	return &st
}

// blockForVerdict loads the block and its deck, refusing archived material.
func (s *ContentService) blockForVerdict(ctx context.Context, threadID, blockID int64) (domain.Block, domain.Deck, error) {
	blk, err := s.repo.GetBlock(ctx, threadID, blockID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.Block{}, domain.Deck{}, domain.NotFound(apiv3.CodeNotFound, "Block not found.", "Verify the block ID.")
		}
		return domain.Block{}, domain.Deck{}, err
	}
	deck, err := s.repo.GetDeck(ctx, threadID, blk.DeckID, true)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.Block{}, domain.Deck{}, domain.NotFound(apiv3.CodeNotFound, "Deck not found.", "Verify the deck ID.")
		}
		return domain.Block{}, domain.Deck{}, err
	}
	if deck.ArchivedAt != nil {
		return domain.Block{}, domain.Deck{}, domain.Conflict(apiv3.CodeDocumentArchived, "Cannot set verdict on a block in an archived deck.", "Restore the deck first.")
	}
	if blk.ArchivedAt != nil {
		return domain.Block{}, domain.Deck{}, domain.Conflict(apiv3.CodeBlockArchived, "Cannot set verdict on an archived block.", "Restore the block first.")
	}
	return blk, deck, nil
}

// checkBlockVerdictAllowed verifies the block accepts the requested verdict.
func checkBlockVerdictAllowed(blk domain.Block, statusPtr *string) error {
	if blk.Type == "section" {
		return domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Section blocks do not have a verdict status.",
			"Set verdicts on text or attachment blocks instead.",
			apiv3.FieldProblem{Name: "block_id", Problem: "section blocks do not have a status"},
		)
	}
	if statusPtr == nil {
		return nil
	}
	if len(blk.Choices) == 0 {
		return domain.InvalidInput(
			apiv3.CodeInvalidField,
			"This panel asks no decision.",
			"Leave a remark on it instead.",
			apiv3.FieldProblem{Name: "status", Problem: "this panel has no choices"},
		)
	}
	if *statusPtr != "to_review" && !blockChoiceAllowed(blk.Choices, *statusPtr) {
		return domain.InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("Verdict %q is not among this panel's choices.", *statusPtr),
			"Pick one of the panel's choice keys.",
			apiv3.FieldProblem{Name: "status", Problem: "unknown choice key"},
		)
	}
	return nil
}

// blockChoiceAllowed reports whether the verdict matches a panel choice key.
func blockChoiceAllowed(choices []domain.DeckChoice, status string) bool {
	for _, c := range choices {
		if c.Key == status || domain.NormalizeDeckChoiceKey(c.Key) == status {
			return true
		}
	}
	return false
}

// SetBlockStatus records a human operator verdict on a review deck block.
// Agents are strictly refused with 403 Forbidden.
func (s *ContentService) SetBlockStatus(ctx context.Context, actor domain.Actor, threadID, blockID int64, in SetBlockStatusInput) (domain.Block, error) {
	if actor.Kind != domain.ActorOperator {
		return domain.Block{}, domain.Forbidden(
			apiv3.CodeHumanOnly,
			"Only a human operator can set a verdict on a review deck block.",
			"Use the operator UI endpoint with human operator authentication.",
		)
	}
	thread, err := s.requireThreadReadable(ctx, actor, threadID)
	if err != nil {
		return domain.Block{}, err
	}
	if thread.State == "closed" {
		return domain.Block{}, domain.Conflict(apiv3.CodeThreadClosed, "Thread is closed.", "Reopen the thread first.")
	}
	if thread.State == "archived" {
		return domain.Block{}, domain.Conflict(apiv3.CodeThreadArchived, "Thread is archived.", "Archived threads are read-only.")
	}

	statusPtr := normalizeBlockStatusInput(in.Status)

	now := s.clock.Now().UTC()
	var updated domain.Block
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		humanAgentID, err := s.repo.EnsureHumanAgent(txCtx, actor.UserID, actor.UserLogin, now)
		if err != nil {
			return err
		}
		blk, _, err := s.blockForVerdict(txCtx, threadID, blockID)
		if err != nil {
			return err
		}
		if err := checkBlockVerdictAllowed(blk, statusPtr); err != nil {
			return err
		}
		b, err := s.repo.UpdateBlockStatus(txCtx, threadID, blockID, statusPtr, in.Version, humanAgentID, nil, now)
		if err != nil {
			return err
		}
		updated = b
		return nil
	})
	if err != nil {
		return domain.Block{}, err
	}
	return updated, nil
}

// checkRemarkReplyTo verifies a remark reply target lives in the same deck.
func (s *ContentService) checkRemarkReplyTo(ctx context.Context, replyTo *int64, deckID int64) error {
	if replyTo == nil {
		return nil
	}
	if *replyTo <= 0 {
		return domain.InvalidInput(
			apiv3.CodeUnknownReplyTo,
			"Remark reply_to must be a positive remark ID.",
			"Provide a valid remark ID from the same document.",
			apiv3.FieldProblem{Name: "reply_to", Problem: "must be a positive integer"},
		)
	}
	parentDeckID, err := s.repo.GetRemarkDeckID(ctx, *replyTo)
	if err != nil || parentDeckID != deckID {
		return domain.InvalidInput(
			apiv3.CodeUnknownReplyTo,
			fmt.Sprintf("Remark %d does not belong to this document.", *replyTo),
			"Reply to a remark in the same document.",
			apiv3.FieldProblem{Name: "reply_to", Problem: "must belong to the same document"},
		)
	}
	return nil
}

// remarkRound returns the round a remark is attached to, preferring the deck's
// current round and defaulting to 1.
func (s *ContentService) remarkRound(ctx context.Context, threadID int64, blk domain.Block) (int, error) {
	remarkRound := blk.Round
	if dk, dkErr := s.repo.GetDeck(ctx, threadID, blk.DeckID, true); dkErr == nil && dk.Round > 0 {
		remarkRound = dk.Round
	}
	if remarkRound <= 0 {
		remarkRound = 1
	}
	return remarkRound, nil
}

// remarkAuthor builds the identity shown on a block remark.
func remarkAuthor(actor domain.Actor, agentID int64, sessionID *int64) domain.ActorIdentity {
	author := domain.ActorIdentity{
		AgentID:     agentID,
		Name:        actor.AgentName,
		Machine:     actor.MachineName,
		AgentType:   actor.AgentType,
		Repo:        actor.Repo,
		SessionID:   sessionID,
		SessionCode: actor.SessionCode,
	}
	if actor.Kind == domain.ActorOperator {
		author.Name = actor.UserLogin
		author.Machine = "agora"
		author.AgentType = "human"
	}
	return author
}

// AddBlockRemark attaches a remark to a review deck block.
func (s *ContentService) AddBlockRemark(ctx context.Context, actor domain.Actor, threadID, blockID int64, in AddBlockRemarkInput) (domain.BlockRemark, error) {
	_, agentID, sessionID, err := s.requireThreadWriter(ctx, actor, threadID)
	if err != nil {
		return domain.BlockRemark{}, err
	}
	body := strings.TrimSpace(in.Body)
	bodyRunes := utf8.RuneCountInString(body)
	if bodyRunes < domain.RemarkBodyMinLen || bodyRunes > domain.RemarkBodyMaxLen {
		return domain.BlockRemark{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Remark body must be between 1 and 200,000 characters.",
			"Provide a non-empty remark up to 200,000 characters.",
			apiv3.FieldProblem{Name: "body", Problem: "must be between 1 and 200,000 characters"},
		)
	}

	now := s.clock.Now().UTC()
	var created domain.BlockRemark
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		blk, err := s.repo.GetBlock(txCtx, threadID, blockID)
		if err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				return domain.NotFound(apiv3.CodeNotFound, "Block not found.", "Verify the block ID.")
			}
			return err
		}
		if err := s.checkRemarkReplyTo(txCtx, in.ReplyTo, blk.DeckID); err != nil {
			return err
		}
		remarkRound, err := s.remarkRound(txCtx, threadID, blk)
		if err != nil {
			return err
		}
		bID := blk.ID
		anchorVersion := in.AnchorVersion
		if len(in.Anchor) > 0 && anchorVersion == nil && blk.Version > 0 {
			v := blk.Version
			anchorVersion = &v
		}
		rm, err := s.repo.CreateBlockRemark(txCtx, domain.BlockRemark{
			BlockID:       &bID,
			DeckID:        blk.DeckID,
			ThreadID:      threadID,
			Round:         remarkRound,
			ReplyTo:       in.ReplyTo,
			Body:          body,
			ByAgent:       agentID,
			BySession:     sessionID,
			Anchor:        in.Anchor,
			AnchorVersion: anchorVersion,
		}, now)
		if err != nil {
			return err
		}
		rm.Author = remarkAuthor(actor, agentID, sessionID)
		created = rm
		return nil
	})
	if err != nil {
		return domain.BlockRemark{}, err
	}
	return created, nil
}

// blockProposalPayload normalizes the editable payload of a block proposal:
// content and caption on edit operations, and the optional reason.
func blockProposalPayload(op string, in CreateBlockProposalInput) (*string, *string, *string, *domain.Refusal) {
	var contentPtr, captionPtr, reasonPtr *string
	if op == "edit" {
		if in.Content != nil {
			c, ref := domain.ValidateDocumentContent(*in.Content)
			if ref != nil {
				return nil, nil, nil, ref
			}
			contentPtr = &c
		}
		if in.Caption != nil {
			cap := strings.TrimSpace(*in.Caption)
			if len(cap) > domain.BlockCaptionMaxLen {
				return nil, nil, nil, domain.InvalidInput(apiv3.CodeInvalidField, "Caption exceeds 500 characters.", "Shorten the caption.")
			}
			if cap != "" {
				captionPtr = &cap
			}
		}
	}
	if in.Reason != nil {
		r := strings.TrimSpace(*in.Reason)
		if len(r) > domain.ProposalReasonMax {
			return nil, nil, nil, domain.InvalidInput(apiv3.CodeInvalidField, "Reason exceeds 500 characters.", "Shorten the reason.")
		}
		if r != "" {
			reasonPtr = &r
		}
	}
	return contentPtr, captionPtr, reasonPtr, nil
}

// CreateBlockProposal opens an edit or archive proposal on a block.
func (s *ContentService) CreateBlockProposal(ctx context.Context, actor domain.Actor, threadID, blockID int64, in CreateBlockProposalInput) (domain.BlockProposal, error) {
	_, agentID, sessionID, err := s.requireThreadWriter(ctx, actor, threadID)
	if err != nil {
		return domain.BlockProposal{}, err
	}
	op := strings.ToLower(strings.TrimSpace(in.Operation))
	if op == "" {
		op = "edit"
	}
	if op != "edit" && op != "archive" {
		return domain.BlockProposal{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Proposal operation must be 'edit' or 'archive'.",
			"Specify 'edit' or 'archive'.",
			apiv3.FieldProblem{Name: "operation", Problem: "must be edit or archive"},
		)
	}
	contentPtr, captionPtr, reasonPtr, ref := blockProposalPayload(op, in)
	if ref != nil {
		return domain.BlockProposal{}, ref
	}

	now := s.clock.Now().UTC()
	var created domain.BlockProposal
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		blk, err := s.repo.GetBlock(txCtx, threadID, blockID)
		if err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				return domain.NotFound(apiv3.CodeNotFound, "Block not found.", "Verify the block ID.")
			}
			return err
		}
		if op == "edit" && blk.Type == "section" && contentPtr != nil {
			c, ref := domain.ValidateSectionContent(*contentPtr)
			if ref != nil {
				return ref
			}
			contentPtr = &c
		}
		verBase := in.VersionBase
		if verBase <= 0 {
			verBase = blk.Version
		}
		prop, err := s.repo.CreateBlockProposal(txCtx, domain.BlockProposal{
			BlockID:     blk.ID,
			DeckID:      blk.DeckID,
			ThreadID:    threadID,
			Operation:   op,
			Content:     contentPtr,
			Caption:     captionPtr,
			Reason:      reasonPtr,
			VersionBase: verBase,
			ByAgent:     agentID,
			BySession:   sessionID,
		}, now)
		if err != nil {
			return err
		}
		created = prop
		return nil
	})
	if err != nil {
		return domain.BlockProposal{}, err
	}
	return created, nil
}

// ListBlockProposals returns proposals attached to a block, filtered to
// threads readable by actor.
func (s *ContentService) ListBlockProposals(ctx context.Context, actor domain.Actor, threadID, blockID int64) ([]domain.BlockProposal, error) {
	if _, err := s.requireThreadReadable(ctx, actor, threadID); err != nil {
		return nil, err
	}
	props, err := s.repo.ListBlockProposals(ctx, threadID, blockID)
	if err != nil {
		return nil, err
	}
	candidateTIDs := make([]int64, 0, len(props))
	for _, p := range props {
		candidateTIDs = append(candidateTIDs, p.ThreadID)
	}
	readable, err := s.FilterReadableThreadIDs(ctx, actor, threadID, candidateTIDs)
	if err != nil {
		return nil, err
	}
	return domain.FilterBlockProposalsByReadableThreads(props, readable), nil
}
