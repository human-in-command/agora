package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/shared/apiv3"
)

func (rt *Router) loadHumanSelfAgentIDs(ctx context.Context, userID int64) (map[int64]struct{}, error) {
	if rt.deps.Content == nil {
		return map[int64]struct{}{}, nil
	}
	return rt.deps.Content.ListHumanSelfAgentIDs(ctx, userID)
}

func (rt *Router) applyForeignDeckAuthors(ctx context.Context, userID int64, raw []ports.DeckInboxQueryRow) []deckInboxRow {
	type foreignDeckOwner struct {
		idx       int
		agentID   int64
		agentType string
		ownerName string
	}
	var foreignDecks []foreignDeckOwner
	var foreignDeckAgentIDs []int64
	deckRows := make([]deckInboxRow, 0, len(raw))
	for i, r := range raw {
		deckRows = append(deckRows, deckInboxRowFromPort(r))
		if r.OwnerAgent > 0 && isForeignOwner(userID, r.OwnerUserID) && !domain.IsHumanAgentType(r.OwnerAgentType) && !domain.IsGuestAgentType(r.OwnerAgentType) {
			foreignDecks = append(foreignDecks, foreignDeckOwner{
				idx:       i,
				agentID:   r.OwnerAgent,
				agentType: r.OwnerAgentType,
				ownerName: r.OwnerDisplayName,
			})
			foreignDeckAgentIDs = append(foreignDeckAgentIDs, r.OwnerAgent)
		}
	}
	if len(foreignDecks) > 0 {
		pubNames := rt.resolvePublicAgentNames(ctx, foreignDeckAgentIDs, nil)
		for _, fd := range foreignDecks {
			if pn, ok := pubNames[fd.agentID]; ok {
				deckRows[fd.idx].Author = pn.Name
			} else {
				deckRows[fd.idx].Author = domain.ResolvePublicAgentName(domain.PublicAgentNameInput{
					OwnerDisplayName: fd.ownerName,
					AgentType:        fd.agentType,
				}).Name
			}
		}
	}
	return deckRows
}

func assembleDeckInboxItems(
	deckRows []deckInboxRow,
	toReviewByDeck map[int64]int,
	newsByDeck map[int64]deckNews,
	attachedByDeck map[int64][]domain.DeckThreadLink,
	now time.Time,
) []deckInboxItem {
	items := make([]deckInboxItem, 0, len(deckRows))
	for _, r := range deckRows {
		news := newsByDeck[r.ID]
		if r.DeckState == "draft" {
			// the round being revised is not news until its author marks it ready (#130)
			news = deckNews{}
		}
		state, comment := computeDeckState(r, news, now)
		resuming := state == "filed" && r.WaitingAgent && r.ArchivedAt == nil && r.ThreadState == "open"
		items = append(items, deckInboxItem{
			row:             r,
			toReview:        toReviewByDeck[r.ID],
			news:            news,
			state:           state,
			comment:         comment,
			activityAt:      computeDeckActivityAt(r.CreatedAt, r.BlockUpdatedAt, r.RemarkAt),
			resuming:        resuming,
			attachedThreads: attachedByDeck[r.ID],
		})
	}
	return items
}

func (rt *Router) loadDeckInboxItems(
	ctx context.Context,
	userID int64,
	now time.Time,
	threadID *int64,
	onlyIDs []int64,
) ([]deckInboxItem, error) {
	if rt.deps.Content == nil {
		return nil, nil
	}
	selfIDs, err := rt.loadHumanSelfAgentIDs(ctx, userID)
	if err != nil {
		return nil, err
	}
	rawRows, err := rt.deps.Content.ListDeckInboxRows(ctx, userID, threadID, onlyIDs)
	if err != nil {
		return nil, err
	}
	if len(rawRows) == 0 {
		return nil, nil
	}

	deckRows := rt.applyForeignDeckAuthors(ctx, userID, rawRows)
	deckIDs := make([]int64, 0, len(deckRows))
	for _, r := range deckRows {
		deckIDs = append(deckIDs, r.ID)
	}

	toReviewByDeck, err := rt.loadDeckToReviewCounts(ctx, deckIDs)
	if err != nil {
		return nil, err
	}
	newsByDeck, err := rt.loadDeckNewsBulk(ctx, userID, deckIDs, selfIDs)
	if err != nil {
		return nil, err
	}
	attachedByDeck, err := rt.loadDeckAttachedThreadsBulk(ctx, userID, deckIDs)
	if err != nil {
		return nil, err
	}

	return assembleDeckInboxItems(deckRows, toReviewByDeck, newsByDeck, attachedByDeck, now), nil
}

func (rt *Router) loadDeckAttachedThreadsBulk(ctx context.Context, userID int64, deckIDs []int64) (map[int64][]domain.DeckThreadLink, error) {
	if rt.deps.Content == nil || len(deckIDs) == 0 {
		return make(map[int64][]domain.DeckThreadLink), nil
	}
	return rt.deps.Content.ListVisibleDeckThreadsBulk(ctx, userID, deckIDs)
}

func (rt *Router) loadDeckToReviewCounts(ctx context.Context, deckIDs []int64) (map[int64]int, error) {
	if rt.deps.Content == nil || len(deckIDs) == 0 {
		return make(map[int64]int), nil
	}
	return rt.deps.Content.ListDeckToReviewCounts(ctx, deckIDs)
}

func (rt *Router) loadDeckNewsBulk(
	ctx context.Context,
	userID int64,
	deckIDs []int64,
	selfIDs map[int64]struct{},
) (map[int64]deckNews, error) {
	out := make(map[int64]deckNews, len(deckIDs))
	if rt.deps.Content == nil || len(deckIDs) == 0 {
		return out, nil
	}
	raw, err := rt.deps.Content.LoadDeckNewsBulk(ctx, userID, deckIDs, selfIDs)
	if err != nil {
		return nil, err
	}
	for deckID, n := range raw {
		out[deckID] = deckNews{
			Added:    n.Added,
			Modified: n.Modified,
			Remarks:  n.Remarks,
			Replies:  n.Replies,
		}
	}
	return out, nil
}

func appendUniquePreviewImageID(p *deckPreview, attID int64) {
	if len(p.PreviewAttachmentIDs) >= deckPreviewMaxImages {
		return
	}
	for _, existing := range p.PreviewAttachmentIDs {
		if existing == attID {
			return
		}
	}
	p.PreviewAttachmentIDs = append(p.PreviewAttachmentIDs, attID)
	p.HasImages = len(p.PreviewAttachmentIDs) > 0
}

func applyDeckPreviewBlock(p *deckPreview, blk ports.DeckPreviewBlockRow) {
	if blk.AttachmentID != nil && *blk.AttachmentID > 0 {
		p.HasFiles = true
		ct := resolveAttachmentContentType(blk.AttachmentName, blk.AttachmentContentType, nil)
		if strings.HasPrefix(ct, "image/") {
			appendUniquePreviewImageID(p, *blk.AttachmentID)
		}
	}
	if blk.BlockType == "text" && strings.TrimSpace(blk.Content) != "" {
		p.HasText = true
		if p.Excerpt == "" {
			p.Excerpt = buildDeckExcerpt(blk.Content)
		}
	}
}

func (rt *Router) loadDeckPreviewsBulk(ctx context.Context, deckIDs []int64) (map[int64]deckPreview, error) {
	out := make(map[int64]deckPreview, len(deckIDs))
	if rt.deps.Content == nil || len(deckIDs) == 0 {
		return out, nil
	}
	blocks, err := rt.deps.Content.ListDeckPreviewBlocks(ctx, deckIDs)
	if err != nil {
		return nil, err
	}
	for _, blk := range blocks {
		p, exists := out[blk.DeckID]
		if !exists {
			p = deckPreview{PreviewAttachmentIDs: make([]int64, 0)}
		}
		applyDeckPreviewBlock(&p, blk)
		out[blk.DeckID] = p
	}
	return out, nil
}

func (rt *Router) loadAttachmentDecksBulk(ctx context.Context, attachmentIDs []int64) (map[int64]attachmentDeckInfo, error) {
	out := make(map[int64]attachmentDeckInfo, len(attachmentIDs))
	if rt.deps.Content == nil || len(attachmentIDs) == 0 {
		return out, nil
	}
	raw, err := rt.deps.Content.ListAttachmentParentDecks(ctx, attachmentIDs)
	if err != nil {
		return nil, err
	}
	for attID, info := range raw {
		out[attID] = attachmentDeckInfo{
			DeckID:        info.DeckID,
			DocumentTitle: info.DocumentTitle,
		}
	}
	return out, nil
}

type uiListDocumentsQuery struct {
	view         string
	offset       int
	limit        int
	threadFilter *int64
	contextMode  string
	toDecide     bool
	modified     bool
	yesterday    bool
}

func (rt *Router) parseUIListDocumentsQuery(r *http.Request) (uiListDocumentsQuery, error) {
	q := r.URL.Query()
	view := strings.TrimSpace(q.Get("view"))
	if !isValidDeckInboxView(view) {
		return uiListDocumentsQuery{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("view: unknown %q", view),
			"Use one of: for_me, to_decide, notes, filed, archived, all, or omit view.",
		)
	}
	offset, err := parseOffsetCursor(q.Get("after"))
	if err != nil {
		return uiListDocumentsQuery{}, err
	}
	limit := queryInt(r, "limit", 50)
	if limit <= 0 {
		limit = 50
	}
	if limit > deckBatchIDsMax {
		limit = deckBatchIDsMax
	}
	var threadFilter *int64
	if rawTID := strings.TrimSpace(q.Get("thread_id")); rawTID != "" {
		tid, err := parsePositiveID(rawTID, "thread_id")
		if err != nil {
			return uiListDocumentsQuery{}, err
		}
		threadFilter = &tid
	}
	contextMode, err := rt.contextModeParam(r)
	if err != nil {
		return uiListDocumentsQuery{}, err
	}
	return uiListDocumentsQuery{
		view:         view,
		offset:       offset,
		limit:        limit,
		threadFilter: threadFilter,
		contextMode:  contextMode,
		toDecide:     queryBool(r, "to_decide"),
		modified:     queryBool(r, "modified"),
		yesterday:    queryBool(r, "yesterday"),
	}, nil
}

func (rt *Router) filterDeckItemsByContext(
	ctx context.Context,
	userID int64,
	allItems []deckInboxItem,
	contextMode string,
	threadFilter *int64,
) ([]deckInboxItem, map[int64]threadContext) {
	// The work/personal context filter: a document carries the derived context of its thread
	// and leaves the list, its counts and its total when that context is the other one. A read
	// limited to one thread (`thread_id`, the documents panel of an open thread) is not a list:
	// the filter does not apply to it.
	if contextMode == domain.SpaceKeyAll || threadFilter != nil {
		return allItems, nil
	}
	threadIDs := make([]int64, 0, len(allItems))
	seen := make(map[int64]bool, len(allItems))
	for _, it := range allItems {
		if !seen[it.row.ThreadID] {
			seen[it.row.ThreadID] = true
			threadIDs = append(threadIDs, it.row.ThreadID)
		}
	}
	contexts := rt.loadThreadContexts(ctx, userID, threadIDs)
	kept := allItems[:0]
	for _, it := range allItems {
		if domain.SpaceSetVisible(contexts[it.row.ThreadID].spaces, contextMode) {
			kept = append(kept, it)
		}
	}
	return kept, contexts
}

type deckInboxPageJSON struct {
	Items      []deckInboxItemJSON `json:"items"`
	Total      int                 `json:"total"`
	HasMore    bool                `json:"has_more"`
	NextCursor any                 `json:"next_cursor"`
	Counts     deckViewCountsJSON  `json:"counts"`
}

func (rt *Router) renderDeckInboxPage(
	ctx context.Context,
	userID int64,
	allItems []deckInboxItem,
	contexts map[int64]threadContext,
	params uiListDocumentsQuery,
	now time.Time,
) (deckInboxPageJSON, error) {
	counts := countDeckViews(allItems)
	filtered := make([]deckInboxItem, 0, len(allItems))
	for _, it := range allItems {
		if keepDeckView(it, params.view) && keepDeckFilters(it, now, params.toDecide, params.modified, params.yesterday, rt.deps.Location) {
			filtered = append(filtered, it)
		}
	}
	sortDeckInboxItems(filtered)

	total := len(filtered)
	start := min(params.offset, total)
	end := min(start+params.limit, total)
	pageSlice := filtered[start:end]
	hasMore := end < total
	var nextCursor any
	if hasMore {
		nextCursor = fmt.Sprintf("o%d", end)
	}

	pageDeckIDs := make([]int64, 0, len(pageSlice))
	for _, it := range pageSlice {
		pageDeckIDs = append(pageDeckIDs, it.row.ID)
	}
	previewsByDeck, err := rt.loadDeckPreviewsBulk(ctx, pageDeckIDs)
	if err != nil {
		return deckInboxPageJSON{}, err
	}

	if contexts == nil {
		pageThreadIDs := make([]int64, 0, len(pageSlice))
		seenThreads := make(map[int64]bool, len(pageSlice))
		for _, it := range pageSlice {
			if !seenThreads[it.row.ThreadID] {
				seenThreads[it.row.ThreadID] = true
				pageThreadIDs = append(pageThreadIDs, it.row.ThreadID)
			}
		}
		contexts = rt.loadThreadContexts(ctx, userID, pageThreadIDs)
	}

	outItems := make([]deckInboxItemJSON, 0, len(pageSlice))
	for _, it := range pageSlice {
		m := it.toJSON()
		applyDeckPreviewToItemJSON(&m, previewsByDeck[it.row.ID])
		projects := contexts[it.row.ThreadID].projects
		if projects == nil {
			projects = []string{}
		}
		spaces := nonNilStrings(contexts[it.row.ThreadID].spaces.Keys)
		m.Spaces = &spaces
		allSpaces := contexts[it.row.ThreadID].spaces.AllSpaces
		m.AllSpaces = &allSpaces
		m.ContextProjects = &projects
		outItems = append(outItems, m)
	}

	return deckInboxPageJSON{
		Items:      outItems,
		Total:      total,
		HasMore:    hasMore,
		NextCursor: nextCursor,
		Counts:     counts.toJSON(),
	}, nil
}

func (rt *Router) handleUIListDocumentsParity(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	params, err := rt.parseUIListDocumentsQuery(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if rt.deps.Content == nil {
		WriteJSON(w, http.StatusOK, deckInboxPageJSON{
			Items:      []deckInboxItemJSON{},
			Total:      0,
			HasMore:    false,
			NextCursor: nil,
			Counts:     (deckViewCounts{}).toJSON(),
		})
		return
	}

	now := rt.deps.Clock.Now().UTC()
	allItems, err := rt.loadDeckInboxItems(r.Context(), actor.UserID, now, params.threadFilter, nil)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	filteredByContext, contexts := rt.filterDeckItemsByContext(r.Context(), actor.UserID, allItems, params.contextMode, params.threadFilter)
	payload, err := rt.renderDeckInboxPage(r.Context(), actor.UserID, filteredByContext, contexts, params, now)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, payload)
}

// forYouDocumentsMax and forYouDecksMax bound the number of deck items surfaced in For You.
const (
	forYouDocumentsMax = 20
	forYouDecksMax     = 50
)

func selectForYouDeckItems(items []deckInboxItem) ([]deckInboxItem, []deckInboxItem) {
	var docItems, deckItems []deckInboxItem
	for _, it := range items {
		if it.row.ArchivedAt != nil || it.row.Audience != "human" {
			continue
		}
		if it.state == "filed" || it.row.DeckState == "reviewed" {
			continue
		}
		if it.row.Nature == "decide" {
			if it.toReview > 0 && len(deckItems) < forYouDecksMax {
				deckItems = append(deckItems, it)
			}
			continue
		}
		if (it.state == "new" || it.state == "modified") && len(docItems) < forYouDocumentsMax {
			docItems = append(docItems, it)
		}
	}
	return docItems, deckItems
}

func marshalForYouDeckItems(items []deckInboxItem, previews map[int64]deckPreview) []deckInboxItemJSON {
	out := make([]deckInboxItemJSON, 0, len(items))
	for _, it := range items {
		m := it.toJSON()
		applyDeckPreviewToItemJSON(&m, previews[it.row.ID])
		out = append(out, m)
	}
	return out
}

// loadForYouDocumentsAndDecks routes the For You documents and decks through the
// deck inbox so read markers, filing, re-entry on ready and draft exclusion
// behave exactly like the documents inbox.
func (rt *Router) loadForYouDocumentsAndDecks(ctx context.Context, userID int64, now time.Time) ([]deckInboxItemJSON, []deckInboxItemJSON) {
	if rt.deps.Content == nil {
		return make([]deckInboxItemJSON, 0), make([]deckInboxItemJSON, 0)
	}
	items, err := rt.loadDeckInboxItems(ctx, userID, now, nil, nil)
	if err != nil || len(items) == 0 {
		return make([]deckInboxItemJSON, 0), make([]deckInboxItemJSON, 0)
	}
	sortDeckInboxItems(items)
	docItems, deckItems := selectForYouDeckItems(items)

	ids := make([]int64, 0, len(docItems)+len(deckItems))
	for _, it := range docItems {
		ids = append(ids, it.row.ID)
	}
	for _, it := range deckItems {
		ids = append(ids, it.row.ID)
	}
	previews := map[int64]deckPreview{}
	if len(ids) > 0 {
		if p, perr := rt.loadDeckPreviewsBulk(ctx, ids); perr == nil {
			previews = p
		}
	}
	return marshalForYouDeckItems(docItems, previews), marshalForYouDeckItems(deckItems, previews)
}
