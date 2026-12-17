package httpapi

import (
	"net/http"
	"strings"

	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

func (rt *Router) handleDepositDocument(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Title    string `json:"title"`
		Content  string `json:"content"`
		Audience string `json:"audience"`
		Display  string `json:"display"`
		Pinned   bool   `json:"pinned"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	doc, err := rt.deps.Content.DepositDocument(r.Context(), actor, threadID, app.DepositDocumentInput{
		Title:    body.Title,
		Content:  body.Content,
		Audience: body.Audience,
		Display:  body.Display,
		Pinned:   body.Pinned,
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	rt.publishThreadMessageWakeup(r.Context(), threadID, 0, domain.MessageKindSystem)
	WriteJSON(w, http.StatusCreated, documentToJSON(doc, true))
}

func (rt *Router) handleListDocuments(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	includeArchived := queryBool(r, "archived")
	limit := queryInt(r, "limit", apiv3.PageLimitDefault)
	docs, err := rt.deps.Content.ListDocuments(r.Context(), actor, threadID, includeArchived, limit)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("order")), "recent") {
		for i, j := 0, len(docs)-1; i < j; i, j = i+1, j-1 {
			docs[i], docs[j] = docs[j], docs[i]
		}
	}
	humanName := rt.lookupHumanDisplayName(r.Context(), actor.UserID)
	deckIDs := make([]int64, 0, len(docs))
	for _, d := range docs {
		if d.DeckID != nil && *d.DeckID > 0 {
			deckIDs = append(deckIDs, *d.DeckID)
		}
	}
	previewsByDeck, err := rt.loadDeckPreviewsBulk(r.Context(), deckIDs)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	rt.maskDocumentsForViewer(r.Context(), actor.UserID, docs)
	items := make([]documentListItemResponse, 0, len(docs))
	for _, d := range docs {
		item := documentListItemResponse{
			documentResponse: documentToJSON(d, false),
			AudienceHuman:    optionalString(humanName),
			HumanState:       documentHumanStateJSON(humanName),
		}
		var preview deckPreview
		if d.DeckID != nil && *d.DeckID > 0 {
			preview = previewsByDeck[*d.DeckID]
		}
		if preview.Excerpt == "" && strings.TrimSpace(d.Content) != "" {
			preview.Excerpt = buildDeckExcerpt(d.Content)
			preview.HasText = true
		}
		applyDocumentPreview(&item, preview)
		items = append(items, item)
	}
	WriteJSON(w, http.StatusOK, documentListResponse{
		Items:      items,
		Total:      len(items),
		HasMore:    false,
		NextCursor: nil,
	})
}

func (rt *Router) handleGetDocument(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	docID, err := parsePositiveID(r.PathValue("document_id"), "document_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	doc, err := rt.deps.Content.GetDocument(r.Context(), actor, threadID, docID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	rt.maskDocumentForViewer(r.Context(), actor.UserID, &doc)
	humanName := rt.lookupHumanDisplayName(r.Context(), actor.UserID)
	out := documentDetailResponse{
		documentResponse: documentToJSON(doc, true),
		HumanState:       documentHumanStateJSON(humanName),
	}
	if refs := rt.resolveTextRefs(r.Context(), actor, doc.Content); refs != nil {
		out.Refs = refs
	}
	WriteJSON(w, http.StatusOK, out)
}

func (rt *Router) handleReplaceDocumentVersion(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	docID, err := parsePositiveID(r.PathValue("document_id"), "document_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Title   *string `json:"title"`
		Content string  `json:"content"`
		Pinned  *bool   `json:"pinned"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	res, err := rt.deps.Content.ReplaceDocumentVersion(r.Context(), actor, threadID, docID, app.ReplaceDocumentInput{
		Title:   body.Title,
		Content: body.Content,
		Pinned:  body.Pinned,
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if !res.Unchanged {
		var msgID int64
		if res.MessageID != nil {
			msgID = *res.MessageID
		}
		rt.publishThreadMessageWakeup(r.Context(), threadID, msgID, domain.MessageKindSystem)
	}
	payload := documentReplaceResponse{
		documentResponse: documentToJSON(res.Document, true),
		Unchanged:        res.Unchanged,
	}
	if res.MessageID != nil {
		payload.Line = &documentMessageLine{ID: *res.MessageID}
	}
	WriteJSON(w, http.StatusOK, payload)
}
