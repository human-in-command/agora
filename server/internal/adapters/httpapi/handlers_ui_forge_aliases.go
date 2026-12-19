package httpapi

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"odea/server/internal/domain"
	"odea/shared/apiv3"
)

// Fields follow the sorted JSON names, the order the former map encoder used.
type uiForgeAliasItem struct {
	AliasHost     string `json:"alias_host"`
	CanonicalHost string `json:"canonical_host"`
	CreatedAt     string `json:"created_at"`
	CreatedBy     string `json:"created_by"`
	ID            int64  `json:"id"`
}

type uiForgeAliasesResponse struct {
	Items []uiForgeAliasItem `json:"items"`
}

// Fields follow the sorted JSON names, the order the former map encoder used.
type uiForgeAliasDeleteResponse struct {
	ID      int64 `json:"id"`
	OK      bool  `json:"ok"`
	Removed int64 `json:"removed"`
}

func (rt *Router) handleUIForgeAliases(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	items := make([]uiForgeAliasItem, 0)
	rows, err := rt.deps.DB.Query(r.Context(), `
		SELECT id, alias_host, canonical_host, created_at, created_by
		FROM forge_aliases
		WHERE owner_user_id = $1
		ORDER BY alias_host ASC, id ASC
	`, actor.UserID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("list forge aliases: %w", err))
		return
	}
	defer rows.Close()
	for rows.Next() {
		var (
			id                            int64
			aliasHost, canonHost, created string
			createdAt                     time.Time
		)
		if err := rows.Scan(&id, &aliasHost, &canonHost, &createdAt, &created); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("scan forge alias: %w", err))
			return
		}
		items = append(items, uiForgeAliasItem{
			ID:            id,
			AliasHost:     aliasHost,
			CanonicalHost: canonHost,
			CreatedAt:     createdAt.UTC().Format(time.RFC3339Nano),
			CreatedBy:     created,
		})
	}
	if err := rows.Err(); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("iterate forge aliases: %w", err))
		return
	}
	WriteJSON(w, http.StatusOK, uiForgeAliasesResponse{
		Items: items,
	})
}

func (rt *Router) handleUICreateForgeAlias(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		AliasHost     string `json:"alias_host"`
		CanonicalHost string `json:"canonical_host"`
		Alias         string `json:"alias"`
		Canonical     string `json:"canonical"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	aliasHost := strings.ToLower(strings.TrimSpace(body.AliasHost))
	if aliasHost == "" {
		aliasHost = strings.ToLower(strings.TrimSpace(body.Alias))
	}
	canonHost := strings.ToLower(strings.TrimSpace(body.CanonicalHost))
	if canonHost == "" {
		canonHost = strings.ToLower(strings.TrimSpace(body.Canonical))
	}
	if aliasHost == "" || len(aliasHost) > 255 || canonHost == "" || len(canonHost) > 255 {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Both alias_host and canonical_host are required (1..255 characters).",
			"Provide valid hostnames.",
		))
		return
	}
	createdBy := actor.UserLogin
	if createdBy == "" {
		createdBy = "operator"
	}
	var id int64
	var createdAt time.Time
	err = rt.deps.DB.QueryRow(r.Context(), `
		INSERT INTO forge_aliases (owner_user_id, alias_host, canonical_host, created_by)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (owner_user_id, alias_host)
		DO UPDATE SET canonical_host = EXCLUDED.canonical_host
		RETURNING id, created_at
	`, actor.UserID, aliasHost, canonHost, createdBy).Scan(&id, &createdAt)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("upsert forge alias: %w", err))
		return
	}
	WriteJSON(w, http.StatusCreated, uiForgeAliasItem{
		ID:            id,
		AliasHost:     aliasHost,
		CanonicalHost: canonHost,
		CreatedAt:     createdAt.UTC().Format(time.RFC3339Nano),
		CreatedBy:     createdBy,
	})
}

func (rt *Router) handleUIDeleteForgeAlias(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	aliasID, err := parsePositiveID(r.PathValue("alias_id"), "alias_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	tag, err := rt.deps.DB.Exec(r.Context(), `DELETE FROM forge_aliases WHERE id = $1 AND owner_user_id = $2`, aliasID, actor.UserID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("delete forge alias %d: %w", aliasID, err))
		return
	}
	if tag.RowsAffected() == 0 {
		WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Forge alias not found.", "Verify the alias ID."))
		return
	}
	WriteJSON(w, http.StatusOK, uiForgeAliasDeleteResponse{
		OK:      true,
		ID:      aliasID,
		Removed: aliasID,
	})
}
