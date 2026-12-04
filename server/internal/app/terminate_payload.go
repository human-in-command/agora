package app

import (
	"encoding/json"
	"strings"

	"agora/server/internal/domain"
)

// terminatePayloadInput holds the session metadata and optional spawn action
// needed to build a connector-compatible agora/session.terminate payload.
type terminatePayloadInput struct {
	MachineID  int64
	SessionID  int64
	Tool       string
	SessionKey string
	Code       string
	PID        *int
	CWD        string
	Reason     string
	HandoffID  int64
	SpawnAct   *domain.Action
}

// buildTerminateActionParams constructs the parameters map for an
// agora/session.terminate action. When a spawn action with a recorded job is
// available, it emits launch-mode parameters; otherwise it emits
// outside_launch parameters matching the connector contract.
func buildTerminateActionParams(in terminatePayloadInput) map[string]any {
	sessionKey := strings.TrimSpace(in.SessionKey)
	params := map[string]any{
		"machine_id":  in.MachineID,
		"session_id":  in.SessionID,
		"tool":        in.Tool,
		"session_key": sessionKey,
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
		return params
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
	return params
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
