package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"odea/server/internal/domain"
	"odea/server/internal/ports"
	"odea/shared/apiv3"
)

const (
	browseDefaultWait = 8 * time.Second
	browseMaxWaitMS   = 15000
	browsePollEvery   = 50 * time.Millisecond
)

// machineBrowseRequest is the body of a folder browse call.
type machineBrowseRequest struct {
	Machine string  `json:"machine"`
	Tool    string  `json:"tool"`
	Path    *string `json:"path"`
	Reread  bool    `json:"reread"`
	WaitMS  int     `json:"wait_ms"`
}

// machineBrowseResponse is a folder listing. The listing fields (path, parent,
// root, entries, truncated, to_approve, repository) are what the host sent,
// passed through as received. Fields follow the sorted JSON names, the order
// the former map encoder used.
type machineBrowseResponse struct {
	ActionID   int64           `json:"action_id"`
	Entries    json.RawMessage `json:"entries"`
	Machine    string          `json:"machine"`
	Parent     json.RawMessage `json:"parent"`
	Path       json.RawMessage `json:"path"`
	Repository json.RawMessage `json:"repository"`
	Root       json.RawMessage `json:"root"`
	Roots      []string        `json:"roots"`
	ToApprove  json.RawMessage `json:"to_approve"`
	Tool       string          `json:"tool"`
	Truncated  json.RawMessage `json:"truncated"`
}

// browseParams are the parameters the connector receives for a browse action.
type browseParams struct {
	Machine string  `json:"machine"`
	Path    *string `json:"path"`
	Reread  bool    `json:"reread"`
	Tool    string  `json:"tool"`
}

// browseTarget is the machine and installation a browse runs on.
type browseTarget struct {
	machineID int64
	roots     []string
	instID    int64
	instTool  string
}

func (rt *Router) handleUIMachinesBrowse(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body machineBrowseRequest
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	machineName := strings.TrimSpace(body.Machine)
	if machineName == "" {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Machine name is required.",
			"Specify the target machine name.",
			apiv3.FieldProblem{Name: "machine", Problem: "is required"},
		))
		return
	}
	target, err := rt.loadBrowseTarget(r.Context(), actor, machineName, strings.TrimSpace(body.Tool))
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	actionID, err := rt.requestBrowseAction(r.Context(), actor, body, machineName, target)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	state, resultRaw, cancelled, err := rt.awaitBrowseAction(r.Context(), actionID, browseWait(body.WaitMS))
	if cancelled {
		return
	}
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	resMap, err := rt.settleBrowseResult(r.Context(), state, resultRaw, actionID, machineName)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	entries := rawEntriesOrEmpty(resMap["entries"])
	WriteJSON(w, http.StatusOK, machineBrowseResponse{
		ActionID:   actionID,
		Entries:    entries,
		Machine:    machineName,
		Parent:     rawOrDefault(resMap["parent"], json.RawMessage("null")),
		Path:       rawOrDefault(resMap["path"], json.RawMessage("null")),
		Repository: rawOrDefault(resMap["repository"], json.RawMessage("null")),
		Root:       rawOrDefault(resMap["root"], json.RawMessage("null")),
		Roots:      target.roots,
		ToApprove:  rawOrDefault(resMap["to_approve"], json.RawMessage("null")),
		Tool:       target.instTool,
		Truncated:  rawOrDefault(resMap["truncated"], json.RawMessage("null")),
	})
}

// loadBrowseTarget finds the caller's machine by name and its installation,
// the one of the wanted tool or else the first.
func (rt *Router) loadBrowseTarget(ctx context.Context, actor domain.Actor, machineName, toolName string) (browseTarget, error) {
	var (
		t       browseTarget
		capsRaw []byte
	)
	err := rt.deps.DB.QueryRow(ctx, `
		SELECT id, capabilities
		FROM machines
		WHERE name = $1
		  AND retired_at IS NULL
		  AND owner_user_id = $2
		LIMIT 1
	`, machineName, actor.UserID).Scan(&t.machineID, &capsRaw)
	if isNoRows(err) {
		return t, domain.NotFound(
			apiv3.CodeNotFound,
			fmt.Sprintf("Machine %q was not found.", machineName),
			"Verify the machine name.",
		)
	}
	if err != nil {
		return t, fmt.Errorf("lookup machine %q for browse: %w", machineName, err)
	}
	t.roots = extractDeclaredRoots(capsRaw)
	if toolName != "" {
		err = rt.deps.DB.QueryRow(ctx, `
			SELECT id, tool
			FROM installations
			WHERE machine_id = $1 AND tool = $2
			ORDER BY id ASC
			LIMIT 1
		`, t.machineID, toolName).Scan(&t.instID, &t.instTool)
	} else {
		err = rt.deps.DB.QueryRow(ctx, `
			SELECT id, tool
			FROM installations
			WHERE machine_id = $1
			ORDER BY id ASC
			LIMIT 1
		`, t.machineID).Scan(&t.instID, &t.instTool)
	}
	if isNoRows(err) {
		return t, domain.Conflict(
			apiv3.RefusalCode("browse_refused"),
			fmt.Sprintf("No active installation found on machine %q for browsing.", machineName),
			"Ensure the connector is running and has declared at least one tool.",
		)
	}
	if err != nil {
		return t, fmt.Errorf("lookup installation for browse: %w", err)
	}
	return t, nil
}

func rawEntriesOrEmpty(v json.RawMessage) json.RawMessage {
	trimmed := bytes.TrimSpace(v)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return json.RawMessage("[]")
	}
	return v
}

func rawOrDefault(v, fallback json.RawMessage) json.RawMessage {
	if len(v) == 0 {
		return fallback
	}
	return v
}

func extractDeclaredRoots(capsRaw []byte) []string {
	if len(capsRaw) == 0 {
		return []string{}
	}
	var caps map[string]json.RawMessage
	if err := json.Unmarshal(capsRaw, &caps); err != nil {
		return []string{}
	}
	for _, key := range []string{"roots", "racines"} {
		raw, ok := caps[key]
		if !ok {
			continue
		}
		var arr []json.RawMessage
		if err := json.Unmarshal(raw, &arr); err != nil || arr == nil {
			continue
		}
		out := make([]string, 0, len(arr))
		for _, item := range arr {
			var s string
			if err := json.Unmarshal(item, &s); err == nil && strings.TrimSpace(s) != "" {
				out = append(out, strings.TrimSpace(s))
			}
		}
		return out
	}
	return []string{}
}

// requestBrowseAction records the browse action and wakes the machine's
// connector at once when an event bus is attached.
func (rt *Router) requestBrowseAction(ctx context.Context, actor domain.Actor, body machineBrowseRequest, machineName string, t browseTarget) (int64, error) {
	params := browseParams{Machine: machineName, Reread: body.Reread, Tool: t.instTool}
	if body.Path != nil && strings.TrimSpace(*body.Path) != "" {
		p := strings.TrimSpace(*body.Path)
		params.Path = &p
	}
	paramsBytes, err := json.Marshal(params)
	if err != nil {
		return 0, fmt.Errorf("marshal browse params: %w", err)
	}
	now := rt.deps.Clock.Now().UTC()
	reqHandle := actor.UserLogin
	if reqHandle == "" {
		reqHandle = "operator"
	}
	var actionID int64
	err = rt.deps.DB.QueryRow(ctx, `
		INSERT INTO actions (
			type, target_installation_id, requester_kind, requester_handle,
			depth, state, parameters, requested_at
		)
		VALUES ($1, $2, 'operator', $3, 1, 'requested', $4, $5)
		RETURNING id
	`, domain.ActionTypeHostFSBrowse, t.instID, reqHandle, paramsBytes, now).Scan(&actionID)
	if err != nil {
		return 0, fmt.Errorf("create browse action: %w", err)
	}
	rt.wakeBrowseConnector(ctx, actionID, t.machineID, now)
	return actionID, nil
}

type browseWakeup struct {
	ActionID  int64  `json:"action_id"`
	MachineID int64  `json:"machine_id"`
	Type      string `json:"type"`
}

func (rt *Router) wakeBrowseConnector(ctx context.Context, actionID, machineID int64, now time.Time) {
	if rt.deps.EventBus == nil {
		return
	}
	rawEv, err := json.Marshal(browseWakeup{ActionID: actionID, MachineID: machineID, Type: domain.ActionTypeHostFSBrowse})
	if err != nil {
		return
	}
	ev := ports.Event{Type: "action.requested", Payload: rawEv, OccurredAt: now}
	_ = rt.deps.EventBus.Publish(ctx, fmt.Sprintf("actions_machine_%d", machineID), ev)
	_ = rt.deps.EventBus.Publish(ctx, fmt.Sprintf("connector_machine_%d", machineID), ev)
}

func browseWait(waitMS int) time.Duration {
	if waitMS > 0 && waitMS <= browseMaxWaitMS {
		return time.Duration(waitMS) * time.Millisecond
	}
	return browseDefaultWait
}

// awaitBrowseAction polls the action until the host settles it or the wait
// ends. It reports cancelled when the request went away while waiting.
func (rt *Router) awaitBrowseAction(ctx context.Context, actionID int64, wait time.Duration) (state string, resultRaw []byte, cancelled bool, err error) {
	deadline := time.Now().Add(wait)
	for {
		err := rt.deps.DB.QueryRow(ctx, `
			SELECT state, result
			FROM actions
			WHERE id = $1
		`, actionID).Scan(&state, &resultRaw)
		if err != nil {
			return "", nil, false, fmt.Errorf("poll browse action %d: %w", actionID, err)
		}
		if (state != domain.ActionStateRequested && state != domain.ActionStateInProgress) || time.Now().After(deadline) {
			return state, resultRaw, false, nil
		}
		select {
		case <-ctx.Done():
			return "", nil, true, nil
		case <-time.After(browsePollEvery):
		}
	}
}

// settleBrowseResult turns the final action state into the host's listing, a
// timeout (after cancelling a request nobody took) or a refusal.
func (rt *Router) settleBrowseResult(ctx context.Context, state string, resultRaw []byte, actionID int64, machineName string) (map[string]json.RawMessage, error) {
	if state == domain.ActionStateRequested {
		cancelRes, _ := json.Marshal(struct {
			Detail string `json:"detail"`
		}{Detail: "host did not respond in time"})
		_, _ = rt.deps.DB.Exec(ctx, `
			UPDATE actions
			SET state = 'cancelled', result = $1, finished_at = $2
			WHERE id = $3 AND state = 'requested'
		`, cancelRes, rt.deps.Clock.Now().UTC(), actionID)
	}
	if state == domain.ActionStateRequested || state == domain.ActionStateInProgress {
		return nil, domain.NewRefusal(
			http.StatusGatewayTimeout,
			apiv3.RefusalCode("slow_host"),
			fmt.Sprintf("The host service on %s did not return the directory listing in time.", machineName),
			"Verify that the connector is running and retry.",
		)
	}
	var resMap map[string]json.RawMessage
	if len(resultRaw) > 0 {
		_ = json.Unmarshal(resultRaw, &resMap)
	}
	if resMap == nil {
		resMap = map[string]json.RawMessage{}
	}
	if state != domain.ActionStateDone {
		var detail string
		for _, k := range []string{"detail", "error"} {
			if raw := resMap[k]; len(raw) > 0 {
				var s string
				if json.Unmarshal(raw, &s) == nil && s != "" {
					detail = s
					break
				}
			}
		}
		if detail == "" {
			detail = state
		}
		return nil, domain.InvalidInput(
			apiv3.RefusalCode("browse_refused"),
			fmt.Sprintf("Host refused directory browse: %s.", detail),
			"Choose a folder under an allowed root.",
		)
	}
	return resMap, nil
}
