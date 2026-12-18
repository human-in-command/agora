package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/shared/apiv3"
)

func (rt *Router) handleCreateDeck(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Title    string            `json:"title"`
		Nature   string            `json:"nature"`
		Audience string            `json:"audience"`
		State    string            `json:"state"`
		Choices  []json.RawMessage `json:"choices"`
		Display  string            `json:"display"`
		Pinned   bool              `json:"pinned"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if (body.Nature != "" && body.Nature != "read") || len(body.Choices) > 0 {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
			apiv3.CodeInvalidChoices,
			"Choices belong to each panel, no longer to the whole deck.",
			fmt.Sprintf("Update the connector, then put the choices on the panels: odea doc add %d <n> --file a.png --choices \"Keep|Redo*\".", threadID),
			apiv3.FieldProblem{Name: "choices", Problem: "set them on each panel"},
		))
		return
	}
	deck, err := rt.deps.Content.CreateDeck(r.Context(), actor, threadID, app.CreateDeckInput{
		Title:    body.Title,
		Audience: body.Audience,
		State:    body.State,
		Pinned:   body.Pinned,
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusCreated, deckToJSON(deck, true))
}

func decodeDeckChoices(raw []json.RawMessage) ([]domain.DeckChoice, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	out := make([]domain.DeckChoice, 0, len(raw))
	for i, item := range raw {
		trimmed := bytes.TrimSpace(item)
		if len(trimmed) == 0 {
			continue
		}
		if trimmed[0] == '"' {
			var label string
			if err := json.Unmarshal(trimmed, &label); err != nil {
				return nil, domain.InvalidInput(
					apiv3.CodeInvalidChoices,
					fmt.Sprintf("Choice #%d is not a valid string.", i+1),
					"Provide string labels or choice objects in 'choices'.",
					apiv3.FieldProblem{Name: "choices", Problem: "invalid choice entry"},
				)
			}
			label = strings.TrimSpace(label)
			resume := false
			if strings.HasSuffix(label, "*") {
				resume = true
				label = strings.TrimSpace(strings.TrimSuffix(label, "*"))
			}
			out = append(out, domain.DeckChoice{
				Label:  label,
				Resume: resume,
			})
			continue
		}
		var choice domain.DeckChoice
		if err := json.Unmarshal(trimmed, &choice); err != nil {
			return nil, domain.InvalidInput(
				apiv3.CodeInvalidChoices,
				fmt.Sprintf("Choice #%d is not a valid choice object or string.", i+1),
				"Provide string labels or {key, label, resume} objects in 'choices'.",
				apiv3.FieldProblem{Name: "choices", Problem: "invalid choice entry"},
			)
		}
		out = append(out, choice)
	}
	return out, nil
}

func (rt *Router) lookupDeckHumanState(ctx context.Context, userID, deckID int64, humanName string) deckHumanState {
	state := defaultDeckHumanState(humanName)
	if rt.deps.DB == nil || userID <= 0 {
		return state
	}
	read, found, err := rt.deps.Content.DeckReadState(ctx, userID, deckID)
	if err != nil || !found {
		return state
	}
	return deckHumanStateFromRead(humanName, read)
}

type deckBlockStats struct {
	blockCount int
	toReview   int
	versionMax int
	maxUpdated *time.Time
}

func (rt *Router) loadDeckBlockStatsBulk(ctx context.Context, deckIDs []int64) (map[int64]deckBlockStats, error) {
	out := make(map[int64]deckBlockStats, len(deckIDs))
	if rt.deps.DB == nil || len(deckIDs) == 0 {
		return out, nil
	}
	toReview, err := rt.loadDeckToReviewCounts(ctx, deckIDs)
	if err != nil {
		return nil, err
	}
	stats, err := rt.deps.Content.DeckBlockStats(ctx, deckIDs)
	if err != nil {
		return nil, err
	}
	for deckID, st := range stats {
		out[deckID] = deckBlockStats{
			blockCount: st.BlockCount,
			toReview:   toReview[deckID],
			versionMax: st.VersionMax,
			maxUpdated: st.MaxUpdated,
		}
	}
	return out, nil
}

func (rt *Router) loadDeckRemarkCountsBulk(ctx context.Context, deckIDs []int64) (map[int64]int, error) {
	if rt.deps.DB == nil || len(deckIDs) == 0 {
		return make(map[int64]int, len(deckIDs)), nil
	}
	return rt.deps.Content.DeckRemarkCounts(ctx, deckIDs)
}

func defaultDeckHumanState(humanName string) deckHumanState {
	return deckHumanState{Human: optionalString(humanName), State: "new"}
}

// deckHumanStateFromRead fills the human state of one deck from its stored read
// row: as soon as the row exists the comment is a string, empty when the human
// wrote nothing.
func deckHumanStateFromRead(humanName string, read ports.DeckReadState) deckHumanState {
	state := defaultDeckHumanState(humanName)
	state.OpenedAt = optionalTimeString(read.OpenedAt)
	state.FiledAt = optionalTimeString(read.FiledAt)
	state.Comment = deckHumanComment(read.Comment)
	if read.FiledAt != nil {
		state.State = "filed"
	} else if read.OpenedAt != nil {
		state.State = "open"
	}
	return state
}

// deckHumanComment keeps the answer of a read row a string, empty when the human
// wrote no comment; only the absence of a row leaves the comment null.
func deckHumanComment(filedComment *string) *string {
	comment := ""
	if filedComment != nil {
		comment = *filedComment
	}
	return &comment
}

func (rt *Router) lookupDeckHumanStatesBulk(ctx context.Context, userID int64, deckIDs []int64, humanName string) (map[int64]deckHumanState, error) {
	out := make(map[int64]deckHumanState, len(deckIDs))
	if rt.deps.DB == nil || userID <= 0 || len(deckIDs) == 0 {
		return out, nil
	}
	reads, err := rt.deps.Content.DeckReadStates(ctx, userID, deckIDs)
	if err != nil {
		return nil, err
	}
	for deckID, read := range reads {
		out[deckID] = deckHumanStateFromRead(humanName, read)
	}
	return out, nil
}

func (rt *Router) handleListDecks(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	includeArchived := queryBool(r, "archived")
	limit := queryInt(r, "limit", apiv3.PageLimitDefault)
	list, err := rt.deps.Content.ListDecks(r.Context(), actor, threadID, includeArchived, limit)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	includeDrafts := !strings.HasPrefix(r.URL.Path, "/api/v3/ui/") || queryBool(r, "drafts")
	if !includeDrafts {
		filtered := make([]domain.Deck, 0, len(list))
		for _, dk := range list {
			if domain.DeckHiddenAsDraft(dk.State, dk.Round) {
				continue
			}
			filtered = append(filtered, dk)
		}
		list = filtered
	}
	humanName := rt.lookupHumanDisplayName(r.Context(), actor.UserID)
	deckIDs := make([]int64, 0, len(list))
	for _, dk := range list {
		deckIDs = append(deckIDs, dk.ID)
	}
	previewsByDeck, err := rt.loadDeckPreviewsBulk(r.Context(), deckIDs)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	blockStatsByDeck, err := rt.loadDeckBlockStatsBulk(r.Context(), deckIDs)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	remarkCountsByDeck, err := rt.loadDeckRemarkCountsBulk(r.Context(), deckIDs)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	humanStatesByDeck, err := rt.lookupDeckHumanStatesBulk(r.Context(), actor.UserID, deckIDs, humanName)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	rt.maskDecksForViewer(r.Context(), actor.UserID, list)
	items := deckListRows(list, humanName, blockStatsByDeck, remarkCountsByDeck, humanStatesByDeck, previewsByDeck, rt.deps.DB != nil)
	WriteJSON(w, http.StatusOK, deckListResponse{
		Items:      items,
		Total:      len(items),
		HasMore:    false,
		NextCursor: nil,
	})
}

func (rt *Router) handleGetDeck(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	deckID, err := parsePositiveID(r.PathValue("document_id"), "document_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	requestedRound := queryInt(r, "round", 0)
	deck, rounds, servedRound, err := rt.deckForRoundRead(r, actor, threadID, deckID, requestedRound)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	rt.maskDeckForViewer(r.Context(), actor.UserID, &deck)
	out := deckToJSON(deck, true)
	if servedRound > 0 {
		// the delivered round, as the human last received it: reviewed, not the draft
		out.Round = servedRound
		out.State = "reviewed"
	}
	if out.Blocks != nil {
		rt.enrichBlocksWithPreviousVerdicts(r.Context(), *out.Blocks)
	}
	roundsOut := make([]deckRoundResponse, 0, len(rounds))
	for _, rnd := range rounds {
		roundsOut = append(roundsOut, deckRoundResponse{
			N:          rnd.N,
			ReadyAt:    optionalTimeString(rnd.ReadyAt),
			ReviewedAt: optionalTimeString(rnd.ReviewedAt),
		})
	}
	out.Rounds = &roundsOut
	humanName := rt.lookupHumanDisplayName(r.Context(), actor.UserID)
	WriteJSON(w, http.StatusOK, rt.buildDeckDetail(r, actor, threadID, deck, out, humanName))
}

// deckForRoundRead reads the deck a caller may see. A human reads the last round
// delivered to them: the round its author is still writing stays out of sight until
// marked ready; agents read the current round (#138).
func (rt *Router) deckForRoundRead(r *http.Request, actor domain.Actor, threadID, deckID int64, requestedRound int) (domain.Deck, []domain.DeckRoundSummary, int, error) {
	archived := queryBool(r, "archived")
	deck, rounds, err := rt.deps.Content.GetDeckForRound(r.Context(), actor, threadID, deckID, archived, requestedRound)
	if err != nil {
		return domain.Deck{}, nil, 0, err
	}
	servedRound := 0
	if actor.Kind != domain.ActorOperator {
		return deck, rounds, servedRound, nil
	}
	served := domain.DeckRoundForHuman(deck.State, deck.Round, requestedRound)
	if served == requestedRound {
		return deck, rounds, servedRound, nil
	}
	deck, rounds, err = rt.deps.Content.GetDeckForRound(r.Context(), actor, threadID, deckID, archived, served)
	if err != nil {
		return domain.Deck{}, nil, 0, err
	}
	servedRound = served
	kept := rounds[:0]
	for _, rnd := range rounds {
		if rnd.N <= served {
			kept = append(kept, rnd)
		}
	}
	return deck, kept, servedRound, nil
}

// buildDeckDetail adds what only the detail screen asks for: the aggregates, the
// human read state, the feedback of a review deck and the references its texts hold.
func (rt *Router) buildDeckDetail(r *http.Request, actor domain.Actor, threadID int64, deck domain.Deck, out deckResponse, humanName string) deckDetailResponse {
	modAt := deck.CreatedAt
	openPropsTotal := 0
	for _, b := range deck.Blocks {
		if b.UpdatedAt.After(modAt) {
			modAt = b.UpdatedAt
		}
		openPropsTotal += len(b.OpenProposals)
	}
	globalRemarks := make([]remarkResponse, 0, len(deck.GlobalRemarks))
	for _, rm := range deck.GlobalRemarks {
		globalRemarks = append(globalRemarks, remarkToJSON(rm))
	}

	detail := deckDetailResponse{
		deckResponse:  out,
		ModifiedAt:    modAt.UTC().Format(time.RFC3339Nano),
		GlobalRemarks: globalRemarks,
		OpenProposals: openPropsTotal,
		ToReview:      domain.AwaitedDecisions(deck.Blocks),
		HumanState:    rt.lookupDeckHumanState(r.Context(), actor.UserID, deck.ID, humanName),
	}
	if fb := rt.lookupDeckFeedback(r.Context(), actor, threadID, deck.ID, deck.Nature); fb != nil {
		detail.Feedback = fb
	}
	refTexts := make([]string, 0, len(deck.Blocks)+len(deck.GlobalRemarks))
	for _, b := range deck.Blocks {
		if b.Content != nil && *b.Content != "" {
			refTexts = append(refTexts, *b.Content)
		}
		for _, rm := range b.Remarks {
			if rm.Body != "" {
				refTexts = append(refTexts, rm.Body)
			}
		}
	}
	for _, rm := range deck.GlobalRemarks {
		if rm.Body != "" {
			refTexts = append(refTexts, rm.Body)
		}
	}
	if refs := rt.resolveTextRefs(r.Context(), actor, refTexts...); refs != nil {
		detail.Refs = refs
	}
	return detail
}

func (rt *Router) handleSetDeckReady(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	deckID, err := parsePositiveID(r.PathValue("document_id"), "document_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Withdraw bool `json:"withdraw"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
	}
	res, err := rt.deps.Content.SetDeckReady(r.Context(), actor, threadID, deckID, body.Withdraw)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, deckReadyResponse{
		Deck:   deckToJSON(res.Deck, true),
		Round:  res.Round,
		Blocks: res.Blocks,
		Files:  res.Files,
	})
}

func (rt *Router) handleUIDeckVisit(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	deckID, err := parsePositiveID(r.PathValue("document_id"), "document_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	now := rt.deps.Clock.Now().UTC()
	if rt.deps.DB != nil {
		if err := rt.deps.Content.RecordDeckVisit(r.Context(), actor.UserID, deckID, threadID, now); err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
	}
	WriteJSON(w, http.StatusOK, deckVisitResponse{
		OK:     true,
		SeenAt: now.Format(time.RFC3339Nano),
	})
}

// deckListRows builds the list rows: the deck payload plus the aggregates and the
// preview its screen shows.
func deckListRows(
	list []domain.Deck,
	humanName string,
	blockStatsByDeck map[int64]deckBlockStats,
	remarkCountsByDeck map[int64]int,
	humanStatesByDeck map[int64]deckHumanState,
	previewsByDeck map[int64]deckPreview,
	databaseAvailable bool,
) []deckListItemResponse {
	items := make([]deckListItemResponse, 0, len(list))
	for _, dk := range list {
		item := deckListItemResponse{deckResponse: deckToJSON(dk, false)}
		modAt := dk.CreatedAt
		toReview := 0
		versionMax := 1
		if st, ok := blockStatsByDeck[dk.ID]; ok {
			item.BlockCount = st.blockCount
			toReview = st.toReview
			if st.versionMax > 1 {
				versionMax = st.versionMax
			}
			if st.maxUpdated != nil && st.maxUpdated.After(modAt) {
				modAt = *st.maxUpdated
			}
		} else if databaseAvailable {
			item.BlockCount = 0
		}
		humanState, ok := humanStatesByDeck[dk.ID]
		if !ok {
			humanState = defaultDeckHumanState(humanName)
		}
		item.AudienceHuman = optionalString(humanName)
		item.ModifiedAt = modAt.UTC().Format(time.RFC3339Nano)
		item.Remarks = remarkCountsByDeck[dk.ID]
		item.ToReview = toReview
		item.VersionMax = versionMax
		item.HumanState = humanState
		applyDeckListPreview(&item, previewsByDeck[dk.ID])
		items = append(items, item)
	}
	return items
}
