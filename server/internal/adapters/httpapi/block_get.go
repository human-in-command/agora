package httpapi

import (
	"errors"
	"fmt"
	"net/http"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

func (rt *Router) handleGetBlock(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	blockID, err := parsePositiveID(r.PathValue("block_id"), "block_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if _, err := rt.loadThreadForDeckAction(r.Context(), actor, threadID, false); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	blk, err := rt.loadBlockJSON(r.Context(), actor, threadID, blockID)
	if err != nil {
		if isNoRows(err) || errors.Is(err, domain.ErrNotFound) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(
				apiv3.CodeNotFound,
				fmt.Sprintf("Block %d was not found in thread %d.", blockID, threadID),
				"Verify the thread and block identifiers.",
			))
			return
		}
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, blk)
}
