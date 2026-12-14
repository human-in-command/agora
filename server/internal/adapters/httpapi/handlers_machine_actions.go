package httpapi

import (
	"net/http"
	"time"

	"agora/server/internal/app"
	"agora/server/internal/domain"
)

func (rt *Router) requireMachineActionUI(w http.ResponseWriter, r *http.Request) (domain.Actor, int64, bool) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return domain.Actor{}, 0, false
	}
	id, err := parsePositiveID(r.PathValue("id"), "id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return domain.Actor{}, 0, false
	}
	return actor, id, true
}

func (rt *Router) handleAdminRevokeMachine(w http.ResponseWriter, r *http.Request) {
	actor, id, ok := rt.requireMachineActionUI(w, r)
	if !ok {
		return
	}
	var body struct {
		Reason string `json:"reason"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		_ = DecodeJSON(w, r, &body, defaultMaxJSONBytes)
	}
	if !rt.ensureUIService(w, r) {
		return
	}
	res, err := rt.deps.UI.RevokeMachine(r.Context(), actor, id, body.Reason)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"ok":             true,
		"machine":        res.Machine,
		"revoked_at":     res.RevokedAt.Format(time.RFC3339Nano),
		"sessions_ended": res.SessionsEnded,
	})
}

func (rt *Router) handleAdminWithdrawMachine(w http.ResponseWriter, r *http.Request) {
	actor, id, ok := rt.requireMachineActionUI(w, r)
	if !ok {
		return
	}
	var body struct {
		Reason string `json:"reason"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		_ = DecodeJSON(w, r, &body, defaultMaxJSONBytes)
	}
	if !rt.ensureUIService(w, r) {
		return
	}
	res, err := rt.deps.UI.WithdrawMachine(r.Context(), actor, id, body.Reason)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"ok":             true,
		"machine":        res.Machine,
		"retired_at":     res.RetiredAt.Format(time.RFC3339Nano),
		"sessions_ended": res.SessionsEnded,
	})
}

func (rt *Router) handleAdminMergeMachine(w http.ResponseWriter, r *http.Request) {
	actor, id, ok := rt.requireMachineActionUI(w, r)
	if !ok {
		return
	}
	var body struct {
		IntoID int64  `json:"into_id"`
		Reason string `json:"reason"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if !rt.ensureUIService(w, r) {
		return
	}
	res, err := rt.deps.UI.MergeMachine(r.Context(), actor, id, body.IntoID, body.Reason)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"ok":             true,
		"machine":        res.Machine,
		"merged_into":    res.MergedInto,
		"sessions_ended": res.SessionsEnded,
	})
}

func (rt *Router) handleUISetMachineChoice(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		MachineID     int64  `json:"machine_id"`
		Kind          string `json:"kind"`
		State         string `json:"state"`
		Key           string `json:"key"`
		ToolAccountID *int64 `json:"tool_account_id"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if !rt.ensureUIService(w, r) {
		return
	}
	res, err := rt.deps.UI.SetMachineChoice(r.Context(), actor, app.SetMachineChoiceParams{
		MachineID:     body.MachineID,
		Kind:          body.Kind,
		State:         body.State,
		Key:           body.Key,
		ToolAccountID: body.ToolAccountID,
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if rt.deps.Orchestration != nil {
		rt.deps.Orchestration.NotifyMachineConfigChanged(r.Context(), res.MachineID)
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"machine":    res.Machine,
		"kind":       res.Kind,
		"key":        res.Key,
		"state":      res.State,
		"decided_at": res.DecidedAt.Format(time.RFC3339Nano),
	})
}

func (rt *Router) handleUIDismissMachineProject(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		MachineID int64  `json:"machine_id"`
		Key       string `json:"key"`
		Ignored   *bool  `json:"ignored"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if !rt.ensureUIService(w, r) {
		return
	}
	res, err := rt.deps.UI.DismissMachineProject(r.Context(), actor, body.MachineID, body.Key, body.Ignored)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"machine": res.Machine,
		"key":     res.Key,
		"ignored": res.Ignored,
	})
}
