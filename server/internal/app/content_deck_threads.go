package app

import (
	"context"
	"errors"
	"fmt"

	"time"

	"odea/server/internal/domain"
	"odea/server/internal/ports"
	"odea/shared/apiv3"
)

// Deck thread visibility, access modes and editability checks.

// ResolveDeckIDInThread resolves rawDocID (decks.id or legacy documents.id)
// within the context of threadID, preferring a deck actually attached to threadID.
func (s *ContentService) ResolveDeckIDInThread(ctx context.Context, actor domain.Actor, threadID, rawDocID int64) (int64, error) {
	if _, err := s.requireThreadReadable(ctx, actor, threadID); err != nil {
		return 0, err
	}
	deckID, err := s.resolveDeckIDForThread(ctx, threadID, rawDocID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return 0, domain.NotFound(apiv3.CodeNotFound, "Deck not found.", "Verify the deck ID.")
		}
		return 0, err
	}
	return deckID, nil
}

func (s *ContentService) resolveDeckIDForThread(ctx context.Context, threadID, rawDocID int64) (int64, error) {
	if _, err := s.repo.GetDeckThreadLink(ctx, rawDocID, threadID); err == nil {
		return rawDocID, nil
	} else if !errors.Is(err, domain.ErrNotFound) {
		return 0, err
	}
	resolved, err := s.repo.ResolveLegacyDocumentDeckID(ctx, rawDocID)
	if err != nil {
		return 0, err
	}
	if _, err := s.repo.GetDeckThreadLink(ctx, resolved, threadID); err != nil {
		return 0, err
	}
	return resolved, nil
}

// ListDeckThreads lists the threads attached to a deck, filtered according to
// the caller's role (origin thread participants and operators see all links;
// attached-thread sessions see only the origin and their own thread).
func (s *ContentService) ListDeckThreads(ctx context.Context, actor domain.Actor, threadID, rawDocID int64) ([]domain.DeckThreadLink, error) {
	if _, err := s.requireThreadReadable(ctx, actor, threadID); err != nil {
		return nil, err
	}
	deckID, err := s.resolveDeckIDForThread(ctx, threadID, rawDocID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return nil, domain.NotFound(apiv3.CodeNotFound, "Deck not found.", "Verify the deck ID.")
		}
		return nil, err
	}
	curLink, err := s.repo.GetDeckThreadLink(ctx, deckID, threadID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return nil, domain.NotFound(apiv3.CodeNotFound, "Deck not found.", "Verify the deck ID.")
		}
		return nil, err
	}
	links, err := s.repo.ListDeckThreads(ctx, deckID)
	if err != nil {
		return nil, err
	}
	candidateTIDs := make([]int64, 0, len(links))
	for _, l := range links {
		candidateTIDs = append(candidateTIDs, l.ThreadID)
	}
	readable, err := s.FilterReadableThreadIDs(ctx, actor, threadID, candidateTIDs)
	if err != nil {
		return nil, err
	}
	return filterDeckThreadsForActor(actor, threadID, curLink.IsOrigin, links, readable), nil
}

// SetDeckAccessModeResult summarizes changing an attached thread's access mode.
type SetDeckAccessModeResult struct {
	DeckID              int64
	Title               string
	OriginThreadID      int64
	TargetThreadID      int64
	AccessMode          string
	EffectiveAccessMode string
	Changed             bool
	MessageID           int64
}

// SetDeckAttachmentAccessMode changes the access_mode ("edit" or "read") of an
// existing non-origin attachment. Only actors allowed to edit from the origin
// thread (or human operators in scope) may perform this action.
func (s *ContentService) SetDeckAttachmentAccessMode(ctx context.Context, actor domain.Actor, pathThreadID, rawDocID, targetThreadID int64, accessModeRaw string) (SetDeckAccessModeResult, error) {
	accessMode, ref := domain.NormalizeDeckAccessMode(accessModeRaw)
	if ref != nil {
		return SetDeckAccessModeResult{}, ref
	}
	if _, err := s.requireThreadReadable(ctx, actor, pathThreadID); err != nil {
		return SetDeckAccessModeResult{}, err
	}
	now := s.clock.Now().UTC()
	var res SetDeckAccessModeResult
	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		var txErr error
		res, txErr = s.setDeckAccessModeInTx(txCtx, actor, pathThreadID, rawDocID, targetThreadID, accessMode, now)
		return txErr
	})
	if err != nil {
		return SetDeckAccessModeResult{}, err
	}
	return res, nil
}

// setDeckAccessModeInTx runs the transactional part of an access-mode change:
// policy load, permission decision, update and announcement.
func (s *ContentService) setDeckAccessModeInTx(ctx context.Context, actor domain.Actor, pathThreadID, rawDocID, targetThreadID int64, accessMode string, now time.Time) (SetDeckAccessModeResult, error) {
	deckID, err := s.resolveDeckIDForThread(ctx, pathThreadID, rawDocID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return SetDeckAccessModeResult{}, domain.NotFound(apiv3.CodeNotFound, "Document not found.", "Verify the document ID.")
		}
		return SetDeckAccessModeResult{}, err
	}
	info, err := s.repo.GetDeckPolicyInfo(ctx, deckID, now)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return SetDeckAccessModeResult{}, domain.NotFound(apiv3.CodeNotFound, "Document not found.", "Verify the document ID.")
		}
		return SetDeckAccessModeResult{}, err
	}
	link, err := s.repo.GetDeckThreadLinkForUpdate(ctx, deckID, targetThreadID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return SetDeckAccessModeResult{}, domain.NotFound(apiv3.CodeNotFound, "Document is not attached to this thread.", "Verify the target thread and document IDs.")
		}
		return SetDeckAccessModeResult{}, err
	}
	targetPol, err := s.repo.GetThreadDeckPolicy(ctx, targetThreadID, now)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return SetDeckAccessModeResult{}, domain.NotFound(apiv3.CodeNotFound, "Thread not found.", "Verify the target thread ID.")
		}
		return SetDeckAccessModeResult{}, err
	}
	inOriginScope, err := s.actorInThreadPolicyScope(ctx, actor, info.OriginThread)
	if err != nil {
		return SetDeckAccessModeResult{}, err
	}
	inOrigin, isOriginCreator, canEditDeck, err := s.accessModeActorFlags(ctx, actor, info)
	if err != nil {
		return SetDeckAccessModeResult{}, err
	}
	if ref := domain.CanChangeDeckAttachmentAccessMode(domain.ChangeDeckAccessModeInput{
		Actor:                        actor,
		OriginThread:                 info.OriginThread,
		TargetIsOrigin:               link.IsOrigin,
		TargetThreadHasActiveGateway: targetPol.HasActiveGateway,
		NewAccessMode:                accessMode,
		DeckArchived:                 info.ArchivedAt != nil,
		ActorInOriginScope:           inOriginScope,
		ActorInOrigin:                inOrigin,
		ActorIsOriginCreator:         isOriginCreator,
		ActorCanEditDeck:             canEditDeck,
	}); ref != nil {
		return SetDeckAccessModeResult{}, ref
	}
	changed, err := s.repo.UpdateDeckThreadAccessMode(ctx, deckID, targetThreadID, accessMode)
	if err != nil {
		return SetDeckAccessModeResult{}, err
	}
	effectiveMode := domain.EffectiveDeckAccessMode(false, accessMode, info.OriginThread.HasActiveGateway)
	msgID, err := s.announceDeckAccessMode(ctx, actor, targetThreadID, deckID, info, accessMode, effectiveMode, now, changed)
	if err != nil {
		return SetDeckAccessModeResult{}, err
	}
	return SetDeckAccessModeResult{
		DeckID:              deckID,
		Title:               info.Title,
		OriginThreadID:      info.OriginThread.ID,
		TargetThreadID:      targetThreadID,
		AccessMode:          accessMode,
		EffectiveAccessMode: effectiveMode,
		Changed:             changed,
		MessageID:           msgID,
	}, nil
}

// accessModeActorFlags gathers the actor's origin flags and deck editability
// for an access-mode change decision.
func (s *ContentService) accessModeActorFlags(ctx context.Context, actor domain.Actor, info ports.DeckPolicyInfo) (bool, bool, bool, error) {
	if actor.Kind == domain.ActorOperator {
		return false, false, true, nil
	}
	if actor.Kind != domain.ActorSession || actor.AgentID <= 0 {
		return false, false, false, nil
	}
	inOrigin, err := s.repo.IsThreadParticipant(ctx, info.OriginThread.ID, actor.AgentID)
	if err != nil {
		return false, false, false, err
	}
	isOriginCreator := info.OriginThread.CreatedBy == actor.AgentID
	canEditDeck := s.CanEditDeck(ctx, actor, info.OwnerAgent) == nil
	return inOrigin, isOriginCreator, canEditDeck, nil
}

// announceDeckAccessMode records the system line of an access-mode change and
// returns its message id (0 when nothing changed).
func (s *ContentService) announceDeckAccessMode(ctx context.Context, actor domain.Actor, targetThreadID, deckID int64, info ports.DeckPolicyInfo, accessMode, effectiveMode string, now time.Time, changed bool) (int64, error) {
	if !changed {
		return 0, nil
	}
	actorAgentID, actorSessionID, whoName, par, err := s.attachDeckActorIDs(ctx, actor, now)
	if err != nil {
		return 0, err
	}
	targetSummary, err := s.repo.GetThreadSummary(ctx, targetThreadID)
	if err != nil {
		return 0, err
	}
	eventData := map[string]any{
		"action":                "access_mode",
		"document":              deckID,
		"titre":                 info.Title,
		"fil":                   targetThreadID,
		"origin_thread_id":      info.OriginThread.ID,
		"access_mode":           accessMode,
		"effective_access_mode": effectiveMode,
		"qui":                   whoName,
		"par":                   par,
		"travail":               true,
	}
	content := fmt.Sprintf("%s changed access mode on document #%d %q to %s", whoName, deckID, info.Title, accessMode)
	rawEventData, err := marshalEventDataMap(eventData)
	if err != nil {
		return 0, err
	}
	return s.repo.AppendThreadSystemMessage(
		ctx, targetSummary, actorAgentID, actorSessionID, content, "document", rawEventData, now,
	)
}

// CheckDeckEditableInThread checks write permissions for a deck in threadID
// without loading blocks or remarks.
func (s *ContentService) CheckDeckEditableInThread(ctx context.Context, actor domain.Actor, threadID, rawDocID int64) error {
	if _, err := s.requireThreadReadable(ctx, actor, threadID); err != nil {
		return err
	}
	return s.checkDeckEditableInThreadTx(ctx, actor, threadID, rawDocID, false)
}

func (s *ContentService) checkDeckEditableInThreadTx(ctx context.Context, actor domain.Actor, threadID, rawDocID int64, forUpdate bool) error {
	deckID, err := s.resolveDeckIDForThread(ctx, threadID, rawDocID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.NotFound(apiv3.CodeNotFound, "Deck not found.", "Verify the deck ID.")
		}
		return err
	}
	var link domain.DeckThreadLink
	if forUpdate {
		link, err = s.repo.GetDeckThreadLinkForUpdate(ctx, deckID, threadID)
	} else {
		link, err = s.repo.GetDeckThreadLinkForShare(ctx, deckID, threadID)
	}
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.NotFound(apiv3.CodeNotFound, "Deck not found.", "Verify the deck ID.")
		}
		return err
	}
	info, err := s.repo.GetDeckPolicyInfo(ctx, deckID, s.clock.Now().UTC())
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.NotFound(apiv3.CodeNotFound, "Deck not found.", "Verify the deck ID.")
		}
		return err
	}
	if err := s.CanEditDeck(ctx, actor, info.OwnerAgent); err != nil {
		return err
	}
	if ref := domain.CanEditAttachedDeck(domain.EditAttachedDeckInput{
		IsOrigin:               link.IsOrigin,
		AccessMode:             link.AccessMode,
		OriginHasActiveGateway: info.OriginThread.HasActiveGateway,
		OriginThreadID:         info.OriginThread.ID,
	}); ref != nil {
		return ref
	}
	return nil
}

// ThreadHasActiveGateway reports whether threadID currently has an active guest gateway.
func (s *ContentService) ThreadHasActiveGateway(ctx context.Context, threadID int64) (bool, error) {
	pol, err := s.repo.GetThreadDeckPolicy(ctx, threadID, s.clock.Now().UTC())
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return false, nil
		}
		return false, err
	}
	return pol.HasActiveGateway, nil
}

// ListVisibleDeckThreadsBulk returns visible thread attachments for each deck ID.
func (s *ContentService) ListVisibleDeckThreadsBulk(ctx context.Context, userID int64, deckIDs []int64) (map[int64][]domain.DeckThreadLink, error) {
	return s.repo.ListVisibleDeckThreadsBulk(ctx, userID, deckIDs)
}

// FilterReadableThreadIDs returns the subset of threadIDs (always including
// currentThreadID when positive) that actor is allowed to view.
func (s *ContentService) FilterReadableThreadIDs(ctx context.Context, actor domain.Actor, currentThreadID int64, threadIDs []int64) (map[int64]bool, error) {
	out := make(map[int64]bool, len(threadIDs)+1)
	if currentThreadID > 0 {
		out[currentThreadID] = true
	}
	seen := make(map[int64]bool, len(threadIDs)+1)
	if currentThreadID > 0 {
		seen[currentThreadID] = true
	}
	for _, tid := range threadIDs {
		if tid <= 0 || seen[tid] {
			continue
		}
		seen[tid] = true
		ok, err := s.isThreadVisibleToActor(ctx, actor, tid)
		if err != nil {
			return nil, err
		}
		if ok {
			out[tid] = true
		}
	}
	return out, nil
}

func (s *ContentService) isThreadVisibleToActor(ctx context.Context, actor domain.Actor, targetThreadID int64) (bool, error) {
	if s.threadReadChecker != nil {
		return s.threadReadChecker(ctx, actor, targetThreadID)
	}
	if actor.Kind == domain.ActorOperator {
		if actor.UserID <= 0 {
			return false, nil
		}
		return s.repo.IsUserThreadMember(ctx, targetThreadID, actor.UserID)
	}
	if actor.Kind == domain.ActorSession {
		return s.isThreadVisibleToSession(ctx, actor, targetThreadID)
	}
	return false, nil
}

// isThreadVisibleToSession decides a session actor's visibility of a thread:
// personal ownership, team scope, then participation and open access.
func (s *ContentService) isThreadVisibleToSession(ctx context.Context, actor domain.Actor, targetThreadID int64) (bool, error) {
	th, err := s.repo.GetThreadSummary(ctx, targetThreadID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return false, nil
		}
		return false, err
	}
	admitted, err := s.sessionAdmittedByScope(ctx, actor, th)
	if err != nil || !admitted {
		return false, err
	}
	isPart, err := s.repo.IsThreadParticipant(ctx, th.ID, actor.AgentID)
	if err != nil {
		return false, err
	}
	if isPart {
		return true, nil
	}
	if th.Scope == domain.ThreadScopeTeam && th.TeamVisibility == "participants" {
		return false, nil
	}
	return th.Access == domain.ThreadAccessFree, nil
}

// sessionAdmittedByScope reports whether the thread's scope admits the session.
func (s *ContentService) sessionAdmittedByScope(ctx context.Context, actor domain.Actor, th domain.ThreadSummary) (bool, error) {
	switch th.Scope {
	case domain.ThreadScopePersonal:
		return th.OwnerUserID != nil && actor.UserID > 0 && *th.OwnerUserID == actor.UserID, nil
	case domain.ThreadScopeTeam:
		if th.TeamID == nil || *th.TeamID <= 0 || actor.AgentID <= 0 {
			return false, nil
		}
		var sidPtr *int64
		if actor.SessionID > 0 {
			sid := actor.SessionID
			sidPtr = &sid
		}
		return s.repo.HasSessionTeamThreadScope(ctx, th.ID, *th.TeamID, actor.AgentID, sidPtr)
	}
	return false, nil
}
