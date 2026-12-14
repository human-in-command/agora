package app

import (
	"context"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

// UIDeckNews summarizes unread block and remark activity on a deck for a user.
type UIDeckNews struct {
	Added    int
	Modified int
	Remarks  int
	Replies  int
}

func normalizeDeckInboxRow(row ports.DeckInboxQueryRow) ports.DeckInboxQueryRow {
	if row.Nature != "decide" {
		row.Nature = "read"
	}
	if row.Audience != "agents" {
		row.Audience = "human"
	}
	if normMode, ref := domain.NormalizeDeckAccessMode(row.AccessMode); ref == nil {
		row.AccessMode = normMode
	} else {
		row.AccessMode = domain.DeckAccessModeEdit
	}
	return row
}

// ListHumanSelfAgentIDs returns the set of human agent IDs owned by userID.
func (s *ContentService) ListHumanSelfAgentIDs(ctx context.Context, userID int64) (map[int64]struct{}, error) {
	if userID <= 0 {
		return map[int64]struct{}{}, nil
	}
	return s.repo.ListHumanSelfAgentIDs(ctx, userID)
}

// ListDeckInboxRows returns visible deck inbox rows with normalized nature, audience, and access mode.
func (s *ContentService) ListDeckInboxRows(
	ctx context.Context,
	userID int64,
	threadID *int64,
	onlyIDs []int64,
) ([]ports.DeckInboxQueryRow, error) {
	rows, err := s.repo.ListDeckInboxRows(ctx, userID, threadID, onlyIDs)
	if err != nil {
		return nil, err
	}
	for i := range rows {
		rows[i] = normalizeDeckInboxRow(rows[i])
	}
	return rows, nil
}

// ListDeckToReviewCounts counts, per deck, the blocks that still await a human decision.
func (s *ContentService) ListDeckToReviewCounts(ctx context.Context, deckIDs []int64) (map[int64]int, error) {
	out := make(map[int64]int, len(deckIDs))
	if len(deckIDs) == 0 {
		return out, nil
	}
	rows, err := s.repo.ListDeckToReviewBlocks(ctx, deckIDs)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		b := domain.Block{
			DeckID:  r.DeckID,
			Type:    r.BlockType,
			Status:  r.Status,
			Content: r.Content,
			Choices: domain.BlockChoices(
				r.BlockType,
				r.Content,
				r.ChoicesJSON,
				r.DeckNature,
				domain.ParseDeckChoices(r.DeckChoicesJSON),
			),
		}
		if domain.BlockAwaitsDecision(b) {
			out[r.DeckID]++
		}
	}
	return out, nil
}

func collectAddedDeckBlocks(
	refs []ports.DeckBlockAuthorRef,
	selfIDs map[int64]struct{},
) map[int64]map[int64]struct{} {
	addedByDeck := make(map[int64]map[int64]struct{})
	for _, ref := range refs {
		if _, isSelf := selfIDs[ref.ActorAgentID]; isSelf {
			continue
		}
		set := addedByDeck[ref.DeckID]
		if set == nil {
			set = make(map[int64]struct{})
			addedByDeck[ref.DeckID] = set
		}
		set[ref.BlockID] = struct{}{}
	}
	return addedByDeck
}

func collectModifiedDeckBlocks(
	refs []ports.DeckBlockAuthorRef,
	selfIDs map[int64]struct{},
	addedByDeck map[int64]map[int64]struct{},
) map[int64]map[int64]struct{} {
	modifiedByDeck := make(map[int64]map[int64]struct{})
	for _, ref := range refs {
		if _, isSelf := selfIDs[ref.ActorAgentID]; isSelf {
			continue
		}
		if addedSet := addedByDeck[ref.DeckID]; addedSet != nil {
			if _, alreadyAdded := addedSet[ref.BlockID]; alreadyAdded {
				continue
			}
		}
		set := modifiedByDeck[ref.DeckID]
		if set == nil {
			set = make(map[int64]struct{})
			modifiedByDeck[ref.DeckID] = set
		}
		set[ref.BlockID] = struct{}{}
	}
	return modifiedByDeck
}

func accumulateDeckRemarkNews(
	out map[int64]UIDeckNews,
	refs []ports.DeckRemarkNewsRef,
	selfIDs map[int64]struct{},
) {
	for _, ref := range refs {
		if _, isSelf := selfIDs[ref.ByAgent]; isSelf {
			continue
		}
		n := out[ref.DeckID]
		if ref.IsHuman {
			n.Remarks++
		} else {
			n.Replies++
		}
		out[ref.DeckID] = n
	}
}

// LoadDeckNewsBulk aggregates unread block additions, modifications, and remarks per deck.
func (s *ContentService) LoadDeckNewsBulk(
	ctx context.Context,
	userID int64,
	deckIDs []int64,
	selfIDs map[int64]struct{},
) (map[int64]UIDeckNews, error) {
	out := make(map[int64]UIDeckNews, len(deckIDs))
	if len(deckIDs) == 0 {
		return out, nil
	}
	addedRefs, err := s.repo.ListAddedDeckBlockRefs(ctx, userID, deckIDs)
	if err != nil {
		return nil, err
	}
	addedByDeck := collectAddedDeckBlocks(addedRefs, selfIDs)

	modifiedRefs, err := s.repo.ListModifiedDeckVersionRefs(ctx, userID, deckIDs)
	if err != nil {
		return nil, err
	}
	modifiedByDeck := collectModifiedDeckBlocks(modifiedRefs, selfIDs, addedByDeck)

	for deckID, set := range addedByDeck {
		n := out[deckID]
		n.Added = len(set)
		out[deckID] = n
	}
	for deckID, set := range modifiedByDeck {
		n := out[deckID]
		n.Modified = len(set)
		out[deckID] = n
	}

	remarkRefs, err := s.repo.ListNewDeckRemarkRefs(ctx, userID, deckIDs)
	if err != nil {
		return nil, err
	}
	accumulateDeckRemarkNews(out, remarkRefs, selfIDs)
	return out, nil
}

// ListDeckPreviewBlocks returns non-archived blocks ordered for building deck previews.
func (s *ContentService) ListDeckPreviewBlocks(ctx context.Context, deckIDs []int64) ([]ports.DeckPreviewBlockRow, error) {
	if len(deckIDs) == 0 {
		return nil, nil
	}
	return s.repo.ListDeckPreviewBlocks(ctx, deckIDs)
}

// ListAttachmentParentDecks returns the first parent deck for each attachment ID.
func (s *ContentService) ListAttachmentParentDecks(ctx context.Context, attachmentIDs []int64) (map[int64]ports.AttachmentDeckInfo, error) {
	if len(attachmentIDs) == 0 {
		return map[int64]ports.AttachmentDeckInfo{}, nil
	}
	return s.repo.ListAttachmentParentDecks(ctx, attachmentIDs)
}
