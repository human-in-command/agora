package httpapi

import (
	"context"
	"net/http"
	"strings"

	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

func (rt *Router) checkLockedDeckEditableInThread(ctx context.Context, actor domain.Actor, deckID, originThreadID int64, isOrigin bool, accessMode string, ownerAgent int64) error {
	if rt.deps.Content == nil {
		return nil
	}
	var originHasActiveGW bool
	if !isOrigin {
		gw, err := rt.deps.Content.ThreadHasActiveGateway(ctx, originThreadID)
		if err != nil {
			return err
		}
		originHasActiveGW = gw
	}
	return rt.deps.Content.CanEditDeckInThread(ctx, actor, domain.Deck{
		ID:                     deckID,
		ThreadID:               originThreadID,
		OriginThreadID:         originThreadID,
		IsOrigin:               isOrigin,
		AccessMode:             accessMode,
		OriginHasActiveGateway: originHasActiveGW,
		OwnerAgent:             ownerAgent,
	})
}

func (rt *Router) handleAttachDeck(w http.ResponseWriter, r *http.Request) {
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
		TargetThreadID *int64 `json:"target_thread_id"`
		AccessMode     string `json:"access_mode"`
		ReadOnly       bool   `json:"readonly"`
		Confirm        bool   `json:"confirm"`
		Audience       string `json:"audience"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
	}
	targetThreadID := threadID
	if body.TargetThreadID != nil && *body.TargetThreadID > 0 {
		resolvedID, err := rt.deps.Content.ResolveDeckIDInThread(r.Context(), actor, threadID, docID)
		if err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
		docID = resolvedID
		targetThreadID = *body.TargetThreadID
	}
	accessMode := body.AccessMode
	if body.ReadOnly && strings.TrimSpace(accessMode) == "" {
		accessMode = domain.DeckAccessModeRead
	}
	res, err := rt.deps.Content.AttachDeck(r.Context(), actor, targetThreadID, docID, app.AttachDeckOptions{
		AccessMode: accessMode,
		Confirm:    body.Confirm,
		Audience:   body.Audience,
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if res.MessageID > 0 {
		rt.publishThreadMessageWakeup(r.Context(), targetThreadID, res.MessageID, domain.MessageKindSystem)
	}
	links, _ := rt.deps.Content.ListDeckThreads(r.Context(), actor, targetThreadID, res.DeckID)
	attachedJSON, attachedCount := deckThreadLinksToJSON(links)
	status := http.StatusCreated
	if res.AlreadyAttached {
		status = http.StatusOK
	}
	WriteJSON(w, status, deckAttachResponse{
		DocumentID:          res.DeckID,
		DeckID:              res.DeckID,
		Title:               res.Title,
		OriginThreadID:      res.OriginThreadID,
		TargetThreadID:      res.TargetThreadID,
		AccessMode:          res.AccessMode,
		EffectiveAccessMode: res.EffectiveAccessMode,
		Audience:            res.Audience,
		Already:             res.AlreadyAttached,
		MessageID:           res.MessageID,
		AttachedThreads:     attachedJSON,
		AttachedCount:       attachedCount,
	})
}

func (rt *Router) handleDetachDeck(w http.ResponseWriter, r *http.Request) {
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
		TargetThreadID *int64 `json:"target_thread_id"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
	}
	targetThreadID := threadID
	if body.TargetThreadID != nil && *body.TargetThreadID > 0 {
		resolvedID, err := rt.deps.Content.ResolveDeckIDInThread(r.Context(), actor, threadID, docID)
		if err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
		docID = resolvedID
		targetThreadID = *body.TargetThreadID
	}
	res, err := rt.deps.Content.DetachDeck(r.Context(), actor, targetThreadID, docID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if res.MessageID > 0 {
		rt.publishThreadMessageWakeup(r.Context(), targetThreadID, res.MessageID, domain.MessageKindSystem)
	}
	WriteJSON(w, http.StatusOK, deckDetachResponse{
		DocumentID:     res.DeckID,
		DeckID:         res.DeckID,
		Title:          res.Title,
		OriginThreadID: res.OriginThreadID,
		TargetThreadID: res.TargetThreadID,
		Detached:       true,
		MessageID:      res.MessageID,
	})
}

func (rt *Router) handleListDeckThreads(w http.ResponseWriter, r *http.Request) {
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
	links, err := rt.deps.Content.ListDeckThreads(r.Context(), actor, threadID, docID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	allJSON := make([]deckThreadLinkResponse, 0, len(links))
	var resolvedDeckID, originThreadID int64
	for _, l := range links {
		if resolvedDeckID == 0 {
			resolvedDeckID = l.DeckID
		}
		if l.IsOrigin {
			originThreadID = l.ThreadID
		}
		allJSON = append(allJSON, deckThreadLinkToJSON(l))
	}
	if resolvedDeckID == 0 {
		resolvedDeckID = docID
	}
	attachedJSON, attachedCount := deckThreadLinksToJSON(links)
	WriteJSON(w, http.StatusOK, deckThreadsResponse{
		DocumentID:      resolvedDeckID,
		OriginThreadID:  originThreadID,
		Threads:         allJSON,
		AttachedThreads: attachedJSON,
		AttachedCount:   attachedCount,
	})
}

func (rt *Router) handleSetDeckAttachmentAccessMode(w http.ResponseWriter, r *http.Request) {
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
	targetThreadID, err := parsePositiveID(r.PathValue("target_thread_id"), "target_thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		AccessMode string `json:"access_mode"`
		ReadOnly   *bool  `json:"readonly"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	accessMode := strings.TrimSpace(body.AccessMode)
	if accessMode == "" && body.ReadOnly != nil {
		if *body.ReadOnly {
			accessMode = domain.DeckAccessModeRead
		} else {
			accessMode = domain.DeckAccessModeEdit
		}
	}
	if accessMode == "" {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Field 'access_mode' is required.",
			"Provide access_mode ('edit' or 'read') or readonly (boolean).",
			apiv3.FieldProblem{Name: "access_mode", Problem: "must be 'edit' or 'read'"},
		))
		return
	}
	res, err := rt.deps.Content.SetDeckAttachmentAccessMode(r.Context(), actor, threadID, docID, targetThreadID, accessMode)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if res.MessageID > 0 {
		rt.publishThreadMessageWakeup(r.Context(), targetThreadID, res.MessageID, domain.MessageKindSystem)
	}
	WriteJSON(w, http.StatusOK, deckAccessModeResponse{
		DocumentID:          res.DeckID,
		DeckID:              res.DeckID,
		Title:               res.Title,
		OriginThreadID:      res.OriginThreadID,
		TargetThreadID:      res.TargetThreadID,
		AccessMode:          res.AccessMode,
		EffectiveAccessMode: res.EffectiveAccessMode,
		Changed:             res.Changed,
		MessageID:           res.MessageID,
	})
}
