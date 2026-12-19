package app

import (
	"encoding/json"
	"fmt"
	"strings"

	"odea/server/internal/domain"
	"odea/shared/apiv3"
)

// terminatePayloadInput holds the session metadata and optional spawn action
// needed to build a connector-compatible odea/session.terminate payload.
// EndReason is mandatory and must be one of the seven written closed codes.
type terminatePayloadInput struct {
	MachineID  int64
	SessionID  int64
	Tool       string
	SessionKey string
	Code       string
	PID        *int
	CWD        string
	Reason     string
	EndReason  apiv3.SessionEndReason
	HandoffID  int64
	SpawnAct   *domain.Action
}

// buildTerminateActionParams constructs the parameters map for an
// odea/session.terminate action. When a spawn action with a recorded job is
// available, it emits launch-mode parameters; otherwise it emits
// outside_launch parameters matching the connector contract.
func buildTerminateActionParams(in terminatePayloadInput) (map[string]any, error) {
	if !in.EndReason.IsWritten() {
		return nil, fmt.Errorf("build terminate action params: invalid end_reason %q", in.EndReason)
	}
	sessionKey := strings.TrimSpace(in.SessionKey)
	params := map[string]any{
		"machine_id":  in.MachineID,
		"session_id":  in.SessionID,
		"tool":        in.Tool,
		"session_key": sessionKey,
		"end_reason":  string(in.EndReason),
	}
	if reason := strings.TrimSpace(in.Reason); reason != "" {
		params["reason"] = reason
	}
	if in.HandoffID > 0 {
		params["handoff_id"] = in.HandoffID
	}

	var job string
	if in.SpawnAct != nil && len(in.SpawnAct.Result) > 0 {
		var resMap map[string]any
		if json.Unmarshal(in.SpawnAct.Result, &resMap) == nil {
			job = extractResultString(resMap, "job")
			if sessionKey == "" {
				if sk := extractResultString(resMap, "session_key"); sk != "" {
					sessionKey = sk
					params["session_key"] = sessionKey
				}
			}
		}
	}

	if in.SpawnAct != nil && job != "" {
		params["mode"] = "launch"
		params["launch"] = in.SpawnAct.ID
		params["job"] = job
		return params, nil
	}

	params["mode"] = "outside_launch"
	switch {
	case sessionKey != "":
		params["via"] = "key"
	case in.PID != nil && *in.PID > 0:
		params["via"] = "pid"
	}
	if in.PID != nil && *in.PID > 0 {
		params["pid"] = *in.PID
	}
	if cwd := strings.TrimSpace(in.CWD); cwd != "" {
		params["cwd"] = cwd
	}
	if code := strings.TrimSpace(in.Code); code != "" {
		params["code"] = code
	}
	return params, nil
}

func marshalTerminateActionParams(in terminatePayloadInput) ([]byte, error) {
	params, err := buildTerminateActionParams(in)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(params)
	if err != nil {
		return nil, fmt.Errorf("marshal terminate parameters: %w", err)
	}
	return raw, nil
}

// terminateActionEndReason reads and validates the written end_reason stored in
// an odea/session.terminate action's parameters. Missing or non-written values
// return an error rather than falling back to a default.
func terminateActionEndReason(act domain.Action) (apiv3.SessionEndReason, error) {
	var p struct {
		EndReason string `json:"end_reason"`
	}
	if len(act.Parameters) > 0 {
		if err := json.Unmarshal(act.Parameters, &p); err != nil {
			return "", fmt.Errorf("parse terminate action %d parameters: %w", act.ID, err)
		}
	}
	r, err := apiv3.ParseSessionEndReason(p.EndReason)
	if err != nil {
		return "", fmt.Errorf("terminate action %d end_reason: %w", act.ID, err)
	}
	if !r.IsWritten() {
		return "", fmt.Errorf("terminate action %d end_reason %q is not a written reason", act.ID, r)
	}
	return r, nil
}

// extractResultString reads a non-empty string field from a spawn action
// result, checking top-level keys first and falling back to a nested "data"
// object when present.
func extractResultString(resMap map[string]any, key string) string {
	if v, ok := resMap[key].(string); ok && strings.TrimSpace(v) != "" {
		return strings.TrimSpace(v)
	}
	if data, ok := resMap["data"].(map[string]any); ok {
		if v, ok := data[key].(string); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
