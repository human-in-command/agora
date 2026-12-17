package httpapi

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

func (rt *Router) handleAdminListPresets(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	items := make([]uiPreset, 0)
	if rt.deps.DB != nil {
		rows, err := rt.deps.DB.Query(r.Context(), `
			SELECT id, title, content, place, created_at, updated_at
			FROM presets
			WHERE owner_user_id = $1
			ORDER BY lower(title) ASC, id ASC
		`, actor.UserID)
		if err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("list presets: %w", err))
			return
		}
		defer rows.Close()
		for rows.Next() {
			var (
				id                   int64
				title, content, pl   string
				createdAt, updatedAt time.Time
			)
			if err := rows.Scan(&id, &title, &content, &pl, &createdAt, &updatedAt); err != nil {
				WriteError(w, r, rt.deps.Logger, fmt.Errorf("scan preset: %w", err))
				return
			}
			items = append(items, uiPreset{
				ID:        id,
				Title:     title,
				Content:   content,
				Place:     pl,
				CreatedAt: createdAt.UTC().Format(time.RFC3339Nano),
				UpdatedAt: updatedAt.UTC().Format(time.RFC3339Nano),
			})
		}
		if err := rows.Err(); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("iterate presets: %w", err))
			return
		}
	}
	WriteJSON(w, http.StatusOK, uiPresetsListResponse{
		Items:      items,
		Total:      len(items),
		HasMore:    false,
		NextCursor: nil,
	})
}

func (rt *Router) handleAdminCreatePreset(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Title   string `json:"title"`
		Content string `json:"content"`
		Place   string `json:"place"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	title := strings.TrimSpace(body.Title)
	if title == "" || len(title) > 100 || strings.ContainsAny(title, "\r\n") {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Preset title must be a single line between 1 and 100 characters.",
			"Provide a valid preset title.",
			apiv3.FieldProblem{Name: "title", Problem: "must be 1..100 single-line characters"},
		))
		return
	}
	content := strings.TrimSpace(body.Content)
	if content == "" {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Preset content cannot be empty.",
			"Provide non-empty preset content.",
			apiv3.FieldProblem{Name: "content", Problem: "required"},
		))
		return
	}
	place := strings.TrimSpace(strings.ToLower(body.Place))
	if place == "" {
		place = "thread"
	}
	if place != "thread" && place != "for_you" && place != "both" {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Preset place must be 'thread', 'for_you', or 'both'.",
			"Specify a valid place.",
			apiv3.FieldProblem{Name: "place", Problem: "must be thread, for_you, or both"},
		))
		return
	}
	if rt.deps.DB == nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("database not configured"))
		return
	}
	now := rt.deps.Clock.Now().UTC()
	var id int64
	var createdAt, updatedAt time.Time
	err = rt.deps.DB.QueryRow(r.Context(), `
		INSERT INTO presets (owner_user_id, title, content, place, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $5)
		RETURNING id, created_at, updated_at
	`, actor.UserID, title, content, place, now).Scan(&id, &createdAt, &updatedAt)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("create preset: %w", err))
		return
	}
	WriteJSON(w, http.StatusCreated, uiPreset{
		ID:        id,
		Title:     title,
		Content:   content,
		Place:     place,
		CreatedAt: createdAt.UTC().Format(time.RFC3339Nano),
		UpdatedAt: updatedAt.UTC().Format(time.RFC3339Nano),
	})
}

func (rt *Router) handleAdminPatchPreset(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	presetID, err := parsePositiveID(r.PathValue("preset_id"), "preset_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Title   *string `json:"title"`
		Content *string `json:"content"`
		Place   *string `json:"place"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if rt.deps.DB == nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("database not configured"))
		return
	}

	var (
		title, content, place string
		createdAt, updatedAt  time.Time
	)
	err = rt.deps.DB.QueryRow(r.Context(), `
		SELECT title, content, place, created_at, updated_at
		FROM presets
		WHERE id = $1 AND owner_user_id = $2
	`, presetID, actor.UserID).Scan(&title, &content, &place, &createdAt, &updatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Preset not found.", "Verify the preset ID."))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("load preset %d: %w", presetID, err))
		return
	}

	changed := false
	if body.Title != nil {
		t := strings.TrimSpace(*body.Title)
		if t == "" || len(t) > 100 || strings.ContainsAny(t, "\r\n") {
			WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "Invalid preset title.", "Title must be 1..100 single-line characters."))
			return
		}
		title = t
		changed = true
	}
	if body.Content != nil {
		c := strings.TrimSpace(*body.Content)
		if c == "" {
			WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "Preset content cannot be empty.", "Provide non-empty content."))
			return
		}
		content = c
		changed = true
	}
	if body.Place != nil {
		p := strings.TrimSpace(strings.ToLower(*body.Place))
		if p != "thread" && p != "for_you" && p != "both" {
			WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "Invalid preset place.", "Use 'thread', 'for_you', or 'both'."))
			return
		}
		place = p
		changed = true
	}
	if changed {
		updatedAt = rt.deps.Clock.Now().UTC()
		if _, err := rt.deps.DB.Exec(r.Context(), `
			UPDATE presets SET title = $1, content = $2, place = $3, updated_at = $4
			WHERE id = $5 AND owner_user_id = $6
		`, title, content, place, updatedAt, presetID, actor.UserID); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("update preset %d: %w", presetID, err))
			return
		}
	}
	WriteJSON(w, http.StatusOK, uiPreset{
		ID:        presetID,
		Title:     title,
		Content:   content,
		Place:     place,
		CreatedAt: createdAt.UTC().Format(time.RFC3339Nano),
		UpdatedAt: updatedAt.UTC().Format(time.RFC3339Nano),
	})
}

func (rt *Router) handleAdminDeletePreset(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	presetID, err := parsePositiveID(r.PathValue("preset_id"), "preset_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if rt.deps.DB == nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("database not configured"))
		return
	}
	tag, err := rt.deps.DB.Exec(r.Context(), `DELETE FROM presets WHERE id = $1 AND owner_user_id = $2`, presetID, actor.UserID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("delete preset %d: %w", presetID, err))
		return
	}
	if tag.RowsAffected() == 0 {
		WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Preset not found.", "Verify the preset ID."))
		return
	}
	WriteJSON(w, http.StatusOK, uiPresetDeleteResponse{
		Deleted: presetID,
		Removed: presetID,
		Ok:      true,
	})
}
