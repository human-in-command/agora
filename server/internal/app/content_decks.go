package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"odea/server/internal/domain"
	"odea/server/internal/ports"
	"odea/shared/apiv3"
)

// Review deck creation, listing, reading and readiness.

// CreateDeckInput carries parameters for creating a review deck.
type CreateDeckInput struct {
	Title    string
	Audience string
	State    string
	Pinned   bool
}

// SetDeckReadyResult returns the updated deck and block/file counts after a
// ready or withdraw transition.
type SetDeckReadyResult struct {
	Deck   domain.Deck
	Round  int
	Blocks int
	Files  int
}

// --- Review Decks, Blocks, Remarks & Proposals ---

// CreateDeck creates a new review deck inside threadID. It opens to read; it becomes to
// decide with its first block that offers choices.
func (s *ContentService) CreateDeck(ctx context.Context, actor domain.Actor, threadID int64, in CreateDeckInput) (domain.Deck, error) {
	_, agentID, sessionID, err := s.requireThreadWriter(ctx, actor, threadID)
	if err != nil {
		return domain.Deck{}, err
	}
	title, ref := domain.ValidateDocumentTitle(in.Title)
	if ref != nil {
		return domain.Deck{}, ref
	}
	audience, ref := domain.NormalizeAudience(in.Audience)
	if ref != nil {
		return domain.Deck{}, ref
	}
	state, ref := domain.NormalizeDeckState(in.State, audience)
	if ref != nil {
		return domain.Deck{}, ref
	}

	now := s.clock.Now().UTC()
	var deck domain.Deck
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		created, err := s.repo.CreateDeck(txCtx, domain.Deck{
			ThreadID:       threadID,
			Title:          title,
			OwnerAgent:     agentID,
			CreatedSession: sessionID,
			Nature:         "read",
			Audience:       audience,
			State:          state,
			Round:          1,
		}, in.Pinned, actor.Handle(), now)
		if err != nil {
			return err
		}
		deck = created
		return nil
	})
	if err != nil {
		return domain.Deck{}, err
	}
	return deck, nil
}

// ListDecks returns review decks attached to threadID.
func (s *ContentService) ListDecks(ctx context.Context, actor domain.Actor, threadID int64, includeArchived bool, limit int) ([]domain.Deck, error) {
	if _, err := s.requireThreadReadable(ctx, actor, threadID); err != nil {
		return nil, err
	}
	decks, err := s.repo.ListDecks(ctx, threadID, includeArchived, clampLimit(limit))
	if err != nil {
		return nil, err
	}
	now := s.clock.Now().UTC()
	gwCache := make(map[int64]bool, len(decks))
	var candidateTIDs []int64
	for i := range decks {
		for _, l := range decks[i].AttachedThreads {
			candidateTIDs = append(candidateTIDs, l.ThreadID)
		}
	}
	readable, err := s.FilterReadableThreadIDs(ctx, actor, threadID, candidateTIDs)
	if err != nil {
		return nil, err
	}
	for i := range decks {
		originID := decks[i].OriginThreadID
		if originID <= 0 {
			originID = decks[i].ThreadID
			decks[i].OriginThreadID = originID
		}
		hasGW, ok := gwCache[originID]
		if !ok {
			if pol, pErr := s.repo.GetThreadDeckPolicy(ctx, originID, now); pErr == nil {
				hasGW = pol.HasActiveGateway
			}
			gwCache[originID] = hasGW
		}
		decks[i].OriginHasActiveGateway = hasGW
		decks[i].AttachedThreads = filterDeckThreadsForActor(actor, threadID, decks[i].IsOrigin, decks[i].AttachedThreads, readable)
	}
	return decks, nil
}

// GetDeck returns a review deck with its ordered blocks, remarks, and proposals.
func (s *ContentService) GetDeck(ctx context.Context, actor domain.Actor, threadID, deckID int64, includeArchived bool) (domain.Deck, error) {
	if _, err := s.requireThreadReadable(ctx, actor, threadID); err != nil {
		return domain.Deck{}, err
	}
	deck, err := s.getDeckResolvingLegacy(ctx, threadID, deckID, includeArchived)
	if err != nil {
		return domain.Deck{}, err
	}
	if err := s.enrichDeckForActor(ctx, actor, threadID, &deck); err != nil {
		return domain.Deck{}, err
	}
	return deck, nil
}

// GetDeckForRound returns a review deck projected to a specific round (or the
// current round when round <= 0) along with the summary of all rounds.
func (s *ContentService) GetDeckForRound(ctx context.Context, actor domain.Actor, threadID, deckID int64, includeArchived bool, round int) (domain.Deck, []domain.DeckRoundSummary, error) {
	if _, err := s.requireThreadReadable(ctx, actor, threadID); err != nil {
		return domain.Deck{}, nil, err
	}
	deck, rounds, err := s.repo.GetDeckForRound(ctx, threadID, deckID, includeArchived, round)
	if errors.Is(err, domain.ErrNotFound) {
		if resolved, rErr := s.repo.ResolveLegacyDocumentDeckID(ctx, deckID); rErr == nil && resolved != deckID {
			deck, rounds, err = s.repo.GetDeckForRound(ctx, threadID, resolved, includeArchived, round)
		}
	}
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.Deck{}, nil, domain.NotFound(apiv3.CodeNotFound, "Deck not found.", "Verify the deck ID.")
		}
		return domain.Deck{}, nil, err
	}
	if err := s.enrichDeckForActor(ctx, actor, threadID, &deck); err != nil {
		return domain.Deck{}, nil, err
	}
	return deck, rounds, nil
}

func (s *ContentService) getDeckResolvingLegacy(ctx context.Context, threadID, deckID int64, includeArchived bool) (domain.Deck, error) {
	deck, err := s.repo.GetDeck(ctx, threadID, deckID, includeArchived)
	if errors.Is(err, domain.ErrNotFound) {
		if resolved, rErr := s.repo.ResolveLegacyDocumentDeckID(ctx, deckID); rErr == nil && resolved != deckID {
			deck, err = s.repo.GetDeck(ctx, threadID, resolved, includeArchived)
		}
	}
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.Deck{}, domain.NotFound(apiv3.CodeNotFound, "Deck not found.", "Verify the deck ID.")
		}
		return domain.Deck{}, err
	}
	return deck, nil
}

func (s *ContentService) enrichDeckForActor(ctx context.Context, actor domain.Actor, threadID int64, deck *domain.Deck) error {
	if deck == nil {
		return nil
	}
	if deck.OriginThreadID <= 0 {
		deck.OriginThreadID = deck.ThreadID
	}
	if pol, err := s.repo.GetThreadDeckPolicy(ctx, deck.OriginThreadID, s.clock.Now().UTC()); err == nil {
		deck.OriginHasActiveGateway = pol.HasActiveGateway
	}
	candidateTIDs := make([]int64, 0, len(deck.AttachedThreads)+len(deck.GlobalRemarks))
	for _, l := range deck.AttachedThreads {
		candidateTIDs = append(candidateTIDs, l.ThreadID)
	}
	for _, rm := range deck.GlobalRemarks {
		candidateTIDs = append(candidateTIDs, rm.ThreadID)
	}
	for i := range deck.Blocks {
		for _, rm := range deck.Blocks[i].Remarks {
			candidateTIDs = append(candidateTIDs, rm.ThreadID)
		}
		for _, p := range deck.Blocks[i].OpenProposals {
			candidateTIDs = append(candidateTIDs, p.ThreadID)
		}
	}
	readable, err := s.FilterReadableThreadIDs(ctx, actor, threadID, candidateTIDs)
	if err != nil {
		return err
	}
	deck.AttachedThreads = filterDeckThreadsForActor(actor, threadID, deck.IsOrigin, deck.AttachedThreads, readable)
	deck.GlobalRemarks = domain.FilterDeckRemarksByReadableThreads(deck.GlobalRemarks, readable)
	for i := range deck.Blocks {
		deck.Blocks[i].Remarks = domain.FilterDeckRemarksByReadableThreads(deck.Blocks[i].Remarks, readable)
		deck.Blocks[i].OpenProposals = domain.FilterBlockProposalsByReadableThreads(deck.Blocks[i].OpenProposals, readable)
	}
	return nil
}

func filterDeckThreadsForActor(actor domain.Actor, threadID int64, isOrigin bool, links []domain.DeckThreadLink, readable map[int64]bool) []domain.DeckThreadLink {
	if len(links) == 0 || len(readable) == 0 {
		return nil
	}
	out := make([]domain.DeckThreadLink, 0, len(links))
	for _, l := range links {
		if !readable[l.ThreadID] {
			continue
		}
		if actor.Kind != domain.ActorOperator && !isOrigin && !l.IsOrigin && l.ThreadID != threadID {
			continue
		}
		out = append(out, l)
	}
	return out
}

// SetDeckReady transitions a document between draft and ready states.
// Marking ready requires at least one active block in the current round and
// emits one system pill without waking agents. Withdrawing back to draft is
// refused with 409 review_started once review activity has occurred.
func (s *ContentService) SetDeckReady(ctx context.Context, actor domain.Actor, threadID, deckID int64, withdraw bool) (SetDeckReadyResult, error) {
	thread, agentID, sessionID, err := s.requireThreadWriter(ctx, actor, threadID)
	if err != nil {
		return SetDeckReadyResult{}, err
	}
	whoName := actor.Handle()
	par := "agent"
	if actor.Kind == domain.ActorOperator {
		par = "humain"
		if actor.UserLogin != "" {
			whoName = actor.UserLogin
		}
	}
	now := s.clock.Now().UTC()
	var res SetDeckReadyResult
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		cur, err := s.getDeckResolvingLegacy(txCtx, threadID, deckID, true)
		if err != nil {
			return err
		}
		deckID = cur.ID
		if err := s.checkDeckEditableInThreadTx(txCtx, actor, threadID, deckID, false); err != nil {
			return err
		}
		if withdraw {
			res, err = s.withdrawDeckReady(txCtx, threadID, deckID)
			return err
		}
		res, err = s.markDeckReadyAndAnnounce(txCtx, thread, actor, threadID, deckID, agentID, sessionID, whoName, par, now)
		return err
	})
	if err != nil {
		return SetDeckReadyResult{}, err
	}
	return res, nil
}

// withdrawDeckReady withdraws a readiness marking and returns its result.
func (s *ContentService) withdrawDeckReady(ctx context.Context, threadID, deckID int64) (SetDeckReadyResult, error) {
	updated, blocks, files, err := s.repo.WithdrawDeckReady(ctx, threadID, deckID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return SetDeckReadyResult{}, domain.NotFound(apiv3.CodeNotFound, "Deck not found.", "Verify the deck ID.")
		}
		return SetDeckReadyResult{}, err
	}
	return SetDeckReadyResult{
		Deck:   updated,
		Round:  updated.Round,
		Blocks: blocks,
		Files:  files,
	}, nil
}

// markDeckReadyAndAnnounce marks the deck ready for review and records the
// system announcement line of the new round.
func (s *ContentService) markDeckReadyAndAnnounce(ctx context.Context, thread domain.ThreadSummary, actor domain.Actor, threadID, deckID, agentID int64, sessionID *int64, whoName, par string, now time.Time) (SetDeckReadyResult, error) {
	updated, blocks, files, err := s.repo.MarkDeckReady(ctx, threadID, deckID, agentID, sessionID, now)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return SetDeckReadyResult{}, domain.NotFound(apiv3.CodeNotFound, "Deck not found.", "Verify the deck ID.")
		}
		return SetDeckReadyResult{}, err
	}
	eventData := map[string]any{
		"action":   "ready",
		"document": updated.ID,
		"titre":    updated.Title,
		"round":    updated.Round,
		"blocs":    blocks,
		"fichiers": files,
		"nature":   updated.Nature,
		"qui":      whoName,
		"par":      par,
	}
	content := fmt.Sprintf("%s marked %q ready for review", whoName, updated.Title)
	if updated.Round > 1 {
		content = fmt.Sprintf("%s marked %q ready for review (round %d)", whoName, updated.Title, updated.Round)
	}
	rawEventData, err := marshalEventDataMap(eventData)
	if err != nil {
		return SetDeckReadyResult{}, err
	}
	if _, err := s.repo.AppendThreadSystemMessage(
		ctx, thread, &agentID, sessionID, content, "document", rawEventData, now,
	); err != nil {
		return SetDeckReadyResult{}, err
	}
	return SetDeckReadyResult{
		Deck:   updated,
		Round:  updated.Round,
		Blocks: blocks,
		Files:  files,
	}, nil
}

// --- Access helpers ---

// CanEditDeck enforces collaborative same-account editing permissions on a
// document or review deck: human operators and admins may always edit, while
// participating agents may edit only when their machine owner matches the
// document owner's machine owner.
func (s *ContentService) CanEditDeck(ctx context.Context, actor domain.Actor, ownerAgentID int64) error {
	if actor.Kind == domain.ActorOperator || actor.CanAdmin() {
		return nil
	}
	deckOwnerUserID, err := s.repo.GetAgentOwnerUserID(ctx, ownerAgentID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.Forbidden(
				apiv3.CodeNotSameAccount,
				"Only agents belonging to the same account or an operator can edit this document.",
				"Leave a remark instead using `odea doc reply <thread> <doc>.<block>`.",
			)
		}
		return err
	}
	actorOwnerUserID := actor.UserID
	if actorOwnerUserID <= 0 && actor.AgentID > 0 {
		actorOwnerUserID, err = s.repo.GetAgentOwnerUserID(ctx, actor.AgentID)
		if err != nil {
			return err
		}
	}
	if deckOwnerUserID <= 0 || actorOwnerUserID <= 0 || deckOwnerUserID != actorOwnerUserID {
		return domain.Forbidden(
			apiv3.CodeNotSameAccount,
			"Only agents belonging to the same account or an operator can edit this document.",
			"Leave a remark instead using `odea doc reply <thread> <doc>.<block>`.",
		)
	}
	return nil
}

// CanEditDeckInThread enforces both collaborative same-account ownership and
// multi-thread attachment edit rules (read-only attachment or active guest on
// the origin thread).
func (s *ContentService) CanEditDeckInThread(ctx context.Context, actor domain.Actor, deck domain.Deck) error {
	if err := s.CanEditDeck(ctx, actor, deck.OwnerAgent); err != nil {
		return err
	}
	originID := deck.OriginThreadID
	if originID <= 0 {
		originID = deck.ThreadID
	}
	if ref := domain.CanEditAttachedDeck(domain.EditAttachedDeckInput{
		IsOrigin:               deck.IsOrigin,
		AccessMode:             deck.AccessMode,
		OriginThreadID:         originID,
		OriginHasActiveGateway: deck.OriginHasActiveGateway,
	}); ref != nil {
		return ref
	}
	return nil
}

// RefreshDeckNature says again whether a deck is to decide or to read, after a change
// to the choices its blocks offer.
func (s *ContentService) RefreshDeckNature(ctx context.Context, deckID int64) error {
	return s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		return s.repo.RefreshDeckNature(txCtx, deckID)
	})
}

// GetBlockDetail returns a block with author, section, remarks and open
// proposals filtered to threads readable by actor. Callers must have authorised
// thread access beforehand.
func (s *ContentService) GetBlockDetail(ctx context.Context, actor domain.Actor, threadID, blockID int64) (domain.Block, error) {
	b, err := s.repo.GetBlockDetail(ctx, threadID, blockID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.Block{}, domain.NotFound(apiv3.CodeNotFound, "Block not found.", "Verify the block ID.")
		}
		return domain.Block{}, err
	}
	candidateTIDs := make([]int64, 0, len(b.Remarks)+len(b.OpenProposals))
	for _, rm := range b.Remarks {
		candidateTIDs = append(candidateTIDs, rm.ThreadID)
	}
	for _, p := range b.OpenProposals {
		candidateTIDs = append(candidateTIDs, p.ThreadID)
	}
	readable, err := s.FilterReadableThreadIDs(ctx, actor, threadID, candidateTIDs)
	if err != nil {
		return domain.Block{}, err
	}
	b.Remarks = domain.FilterDeckRemarksByReadableThreads(b.Remarks, readable)
	b.OpenProposals = domain.FilterBlockProposalsByReadableThreads(b.OpenProposals, readable)
	return b, nil
}

// --- Reading state, aggregates and lifecycle gestures ---

// DeckSystemEvent describes the system message that records a deck gesture,
// passed next to the write it documents so both share one transaction.
type DeckSystemEvent struct {
	CausedByAgent int64
	Content       string
	EventData     json.RawMessage
	Now           time.Time
}

// DeckReadState returns what one human has done with one deck; the second result
// is false when they have no read row at all.
func (s *ContentService) DeckReadState(ctx context.Context, userID, deckID int64) (ports.DeckReadState, bool, error) {
	return s.repo.GetDeckReadState(ctx, userID, deckID)
}

// DeckReadStates returns the read states of several decks in one query.
func (s *ContentService) DeckReadStates(ctx context.Context, userID int64, deckIDs []int64) (map[int64]ports.DeckReadState, error) {
	return s.repo.ListDeckReadStates(ctx, userID, deckIDs)
}

// DeckBlockStats returns the block aggregates of several decks.
func (s *ContentService) DeckBlockStats(ctx context.Context, deckIDs []int64) (map[int64]ports.DeckBlockStats, error) {
	return s.repo.LoadDeckBlockStats(ctx, deckIDs)
}

// DeckRemarkCounts returns how many remarks each deck carries.
func (s *ContentService) DeckRemarkCounts(ctx context.Context, deckIDs []int64) (map[int64]int, error) {
	return s.repo.CountDeckRemarks(ctx, deckIDs)
}

// RecordDeckVisit marks the deck as seen and opened by the human at now.
func (s *ContentService) RecordDeckVisit(ctx context.Context, userID, deckID, threadID int64, now time.Time) error {
	found, err := s.repo.RecordDeckVisit(ctx, userID, deckID, threadID, now)
	if err != nil {
		return err
	}
	if !found {
		return domain.NotFound(apiv3.CodeNotFound, "Deck not found.", "Verify the deck ID and thread ID.")
	}
	return nil
}

// ArchiveDeck writes the archive markers of a deck and records the matching system
// message in the same transaction. A nil archivedAt restores it.
func (s *ContentService) ArchiveDeck(
	ctx context.Context,
	threadID, deckID int64,
	archivedAt *time.Time,
	archivedBy *string,
	msg DeckSystemEvent,
) (int64, error) {
	var msgID int64
	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		if err := s.repo.SetDeckArchived(txCtx, deckID, archivedAt, archivedBy); err != nil {
			return err
		}
		thread, err := s.repo.GetThreadSummary(txCtx, threadID)
		if err != nil {
			return err
		}
		causedByAgent := msg.CausedByAgent
		id, err := s.repo.AppendThreadSystemMessage(txCtx, thread, &causedByAgent, nil, msg.Content, "document", msg.EventData, msg.Now)
		if err != nil {
			return err
		}
		msgID = id
		return nil
	})
	if err != nil {
		return 0, err
	}
	return msgID, nil
}

// PinDeck pins or unpins a deck on its link to one thread and on the deck itself,
// and records the matching system message, all in one transaction.
func (s *ContentService) PinDeck(
	ctx context.Context,
	deckID, threadID int64,
	pinnedAt *time.Time,
	pinnedBy *string,
	msg DeckSystemEvent,
) (int64, error) {
	var msgID int64
	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		if err := s.repo.SetDeckPinnedForThread(txCtx, deckID, threadID, pinnedAt, pinnedBy); err != nil {
			return err
		}
		thread, err := s.repo.GetThreadSummary(txCtx, threadID)
		if err != nil {
			return err
		}
		causedByAgent := msg.CausedByAgent
		id, err := s.repo.AppendThreadSystemMessage(txCtx, thread, &causedByAgent, nil, msg.Content, "document", msg.EventData, msg.Now)
		if err != nil {
			return err
		}
		msgID = id
		return nil
	})
	if err != nil {
		return 0, err
	}
	return msgID, nil
}

// SetDeckAudience reclassifies a deck; it reports whether the stored value moved.
func (s *ContentService) SetDeckAudience(ctx context.Context, deckID int64, audience string) (bool, error) {
	return s.repo.UpdateDeckAudience(ctx, deckID, audience)
}
