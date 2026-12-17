package httpapi

import (
	"net/http"
	"strings"

	"agora/server/internal/domain"
)

func (rt *Router) registerSpaceRoutes() {
	rt.mux.HandleFunc("GET /api/v3/ui/spaces", rt.handleListSpaces)
	rt.mux.HandleFunc("POST /api/v3/ui/spaces", rt.handleCreateSpace)
	rt.mux.HandleFunc("PATCH /api/v3/ui/spaces/{key}", rt.handleRenameSpace)
	rt.mux.HandleFunc("DELETE /api/v3/ui/spaces/{key}", rt.handleDeleteSpace)
}

type spaceJSON struct {
	Key          string `json:"key"`
	Label        string `json:"label"`
	IsDefault    bool   `json:"is_default"`
	ProjectCount int    `json:"project_count"`
}

type spacesListJSON struct {
	Items []spaceJSON `json:"items"`
}

type spaceDeletedJSON struct {
	Deleted string `json:"deleted"`
}

func spaceToJSON(sp domain.Space) spaceJSON {
	return spaceJSON{
		Key:          sp.Key,
		Label:        sp.Label,
		IsDefault:    sp.IsDefault,
		ProjectCount: sp.ProjectCount,
	}
}

func (rt *Router) handleListSpaces(w http.ResponseWriter, r *http.Request) {
	if !rt.requireProjectsService(w, r) {
		return
	}
	actor, _ := ActorFromContext(r.Context())
	spaces, err := rt.deps.Projects.ListSpaces(r.Context(), actor)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	items := make([]spaceJSON, 0, len(spaces))
	for _, sp := range spaces {
		items = append(items, spaceToJSON(sp))
	}
	WriteJSON(w, http.StatusOK, spacesListJSON{Items: items})
}

func (rt *Router) handleCreateSpace(w http.ResponseWriter, r *http.Request) {
	if !rt.requireProjectsService(w, r) {
		return
	}
	actor, _ := ActorFromContext(r.Context())
	var body struct {
		Label string `json:"label"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	created, err := rt.deps.Projects.CreateSpace(r.Context(), actor, body.Label)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusCreated, spaceToJSON(created))
}

func (rt *Router) handleRenameSpace(w http.ResponseWriter, r *http.Request) {
	if !rt.requireProjectsService(w, r) {
		return
	}
	actor, _ := ActorFromContext(r.Context())
	key := r.PathValue("key")
	var body struct {
		Label string `json:"label"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	updated, err := rt.deps.Projects.RenameSpace(r.Context(), actor, key, body.Label)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, spaceToJSON(updated))
}

func (rt *Router) handleDeleteSpace(w http.ResponseWriter, r *http.Request) {
	if !rt.requireProjectsService(w, r) {
		return
	}
	actor, _ := ActorFromContext(r.Context())
	key := r.PathValue("key")
	confirm := strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("confirm")), "true")
	if err := rt.deps.Projects.DeleteSpace(r.Context(), actor, key, confirm); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, spaceDeletedJSON{Deleted: key})
}
