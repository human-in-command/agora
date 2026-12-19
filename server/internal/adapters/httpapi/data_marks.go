package httpapi

import (
	"context"
	"fmt"
	"net/http"

	"github.com/jackc/pgx/v5"

	"odea/server/internal/domain"
	"odea/shared/apiv3"
)

// The owner's data marks (domain/data_marks.go): what they say of a subscription and of
// a project. Only the signed-in human sets or lifts one.

// accountMarks is what the owner says of one of their subscriptions.
type accountMarks struct {
	ZDR        domain.ZDRMark
	Supervised bool
}

// toolAccountMarksResponse is the answer of POST /api/v3/ui/tool-accounts/{account_id}/marks.
// Every field is always present; none are nullable or optional.
type toolAccountMarksResponse struct {
	AccountID  int64          `json:"account_id"`
	Supervised bool           `json:"supervised"`
	ZDR        domain.ZDRMark `json:"zdr"`
}

// loadAccountMarks reads the marks of an owner's subscriptions, those of every owner
// with all.
func (rt *Router) loadAccountMarks(ctx context.Context, ownerUserID int64, all bool) (map[int64]accountMarks, error) {
	rows, err := rt.deps.DB.Query(ctx, `
		SELECT tac.tool_account_id, tac.kind, tac.state
		FROM tool_account_choices tac
		JOIN tool_accounts ta ON ta.id = tac.tool_account_id
		WHERE tac.kind IN ('zdr', 'supervised') AND ($1::boolean OR ta.owner_user_id = $2)
	`, all, ownerUserID)
	if err != nil {
		return nil, fmt.Errorf("list subscription marks: %w", err)
	}
	defer rows.Close()
	out := make(map[int64]accountMarks)
	for rows.Next() {
		var id int64
		var kind, state string
		if err := rows.Scan(&id, &kind, &state); err != nil {
			return nil, fmt.Errorf("scan subscription mark: %w", err)
		}
		m := out[id]
		yes := state == domain.ChoiceStateConfirmed
		switch {
		case kind == "supervised":
			m.Supervised = yes
		case yes:
			m.ZDR = domain.ZDRMarkYes
		default:
			m.ZDR = domain.ZDRMarkNo
		}
		out[id] = m
	}
	return out, rows.Err()
}

// handleUISetToolAccountMarks sets or lifts the marks of a subscription; a field left
// out keeps its mark.
func (rt *Router) handleUISetToolAccountMarks(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	accountID, err := parsePositiveID(r.PathValue("account_id"), "account_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		ZDR        *string `json:"zdr"`
		Supervised *bool   `json:"supervised"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if body.ZDR == nil && body.Supervised == nil {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "No mark was given.", "Send zdr (yes or no), supervised (true or false), or both."))
		return
	}
	// The state to write for each mark.
	states := make(map[string]string, 2)
	if body.ZDR != nil {
		mark, ok := domain.ParseZDRMark(*body.ZDR)
		if !ok {
			WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "zdr must be yes or no.", "Send {\"zdr\": \"yes\"} or {\"zdr\": \"no\"}.",
				apiv3.FieldProblem{Name: "zdr", Problem: "must be yes or no"}))
			return
		}
		if mark == domain.ZDRMarkYes {
			states["zdr"] = domain.ChoiceStateConfirmed
		} else {
			states["zdr"] = domain.ChoiceStateExcluded
		}
	}
	if body.Supervised != nil {
		states["supervised"] = domain.ChoiceStateExcluded
		if *body.Supervised {
			states["supervised"] = domain.ChoiceStateConfirmed
		}
	}
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var exists bool
	if err := rt.deps.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM tool_accounts WHERE id = $1 AND owner_user_id = $2)`, accountID, actor.UserID).Scan(&exists); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("lookup tool account: %w", err))
		return
	}
	if !exists {
		WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Tool account not found.", "Verify account_id."))
		return
	}
	by := actor.UserLogin
	if by == "" {
		by = "operator"
	}
	batch := &pgx.Batch{}
	for kind, state := range states {
		if state == "" {
			batch.Queue(`DELETE FROM tool_account_choices WHERE tool_account_id = $1 AND kind = $2`, accountID, kind)
			continue
		}
		batch.Queue(`
			INSERT INTO tool_account_choices (tool_account_id, kind, state, decided_at, decided_by)
			VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (tool_account_id, kind)
			DO UPDATE SET state = EXCLUDED.state, decided_at = EXCLUDED.decided_at, decided_by = EXCLUDED.decided_by
		`, accountID, kind, state, rt.deps.Clock.Now().UTC(), by)
	}
	if err := rt.deps.DB.SendBatch(r.Context(), batch).Close(); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("set subscription marks: %w", err))
		return
	}
	marks, err := rt.loadAccountMarks(r.Context(), actor.UserID, false)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	m := marks[accountID]
	WriteJSON(w, http.StatusOK, toolAccountMarksResponse{
		AccountID:  accountID,
		Supervised: m.Supervised,
		ZDR:        domain.ZDRMark(m.ZDR.Wire()),
	})
}

func (rt *Router) handleSetClientZDR(w http.ResponseWriter, r *http.Request) {
	if !rt.requireProjectsService(w, r) {
		return
	}
	actor, _ := ActorFromContext(r.Context())
	repoID, err := parsePositiveID(r.PathValue("repo_id"), "repo_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		ClientZDR *bool `json:"client_zdr"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if body.ClientZDR == nil {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "client_zdr boolean is required.", "Send {\"client_zdr\": true} or {\"client_zdr\": false}."))
		return
	}
	view, err := rt.deps.Projects.SetClientZDR(r.Context(), actor, repoID, *body.ClientZDR)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, rt.enrichProjectItemJSON(r.Context(), view, true))
}

func (rt *Router) handleSetNoSupervised(w http.ResponseWriter, r *http.Request) {
	if !rt.requireProjectsService(w, r) {
		return
	}
	actor, _ := ActorFromContext(r.Context())
	repoID, err := parsePositiveID(r.PathValue("repo_id"), "repo_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		NoSupervised *bool `json:"no_supervised"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if body.NoSupervised == nil {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "no_supervised boolean is required.", "Send {\"no_supervised\": true} or {\"no_supervised\": false}."))
		return
	}
	view, err := rt.deps.Projects.SetNoSupervised(r.Context(), actor, repoID, *body.NoSupervised)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, rt.enrichProjectItemJSON(r.Context(), view, true))
}
