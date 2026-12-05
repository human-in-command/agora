package httpapi

import (
	"encoding/json"
	"strings"
	"time"
)

const (
	permissionCommandMaxRunes     = 500
	permissionDescriptionMaxRunes = 240
)

var permissionCommandFieldByTool = map[string]string{
	"bash":         "command",
	"powershell":   "command",
	"edit":         "file_path",
	"multiedit":    "file_path",
	"write":        "file_path",
	"read":         "file_path",
	"notebookedit": "notebook_path",
	"webfetch":     "url",
}

type uiPermissionRow struct {
	ID             int64
	RequestID      string
	SessionID      int64
	Kind           string
	Tool           string
	InputRaw       []byte
	InputTruncated bool
	InputSHA256    string
	OptionsRaw     []byte
	State          string
	Since          *time.Time
	ExpiresOn      *time.Time
	CreatedAt      time.Time
	SessionCode    string
	SessionRole    *string
	Handle         string
	AgentType      string
	Repo           string
	Machine        string
}

// normalizePermissionInput converts a stored JSONB permission input into a plain
// text string suitable for frontend parsing and command extraction. Connectors
// send tool input as a JSON-encoded string (stored as a JSONB string), whereas
// direct callers may store a JSONB object directly.
func normalizePermissionInput(raw []byte) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return ""
	}
	var unwrapped string
	if err := json.Unmarshal(raw, &unwrapped); err == nil {
		return unwrapped
	}
	return trimmed
}

func cleanPermissionText(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if (r >= 0x00 && r <= 0x08) || (r >= 0x0b && r <= 0x1f) || r == 0x7f {
			b.WriteByte(' ')
			continue
		}
		b.WriteRune(r)
	}
	return strings.TrimSpace(b.String())
}

func truncatePermissionRunes(s string, maxRunes int) (string, bool) {
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s, false
	}
	if maxRunes <= 1 {
		return "…", true
	}
	return string(runes[:maxRunes-1]) + "…", true
}

// extractPermissionCommand returns the real command preview from the tool input
// JSON and reports whether the preview was truncated. It never substitutes the
// agent-authored description field for the real command.
func extractPermissionCommand(tool, inputStr string) (string, bool) {
	var obj map[string]any
	if err := json.Unmarshal([]byte(inputStr), &obj); err != nil {
		obj = nil
	}
	text := ""
	if obj != nil {
		fieldName := permissionCommandFieldByTool[strings.ToLower(strings.TrimSpace(tool))]
		if fieldName != "" {
			if v, ok := obj[fieldName].(string); ok && strings.TrimSpace(v) != "" {
				text = v
			}
		}
		if text == "" {
			if compact, err := json.Marshal(obj); err == nil {
				text = string(compact)
			}
		}
	}
	if text == "" {
		text = inputStr
	}
	return truncatePermissionRunes(cleanPermissionText(text), permissionCommandMaxRunes)
}

// extractPermissionDescription returns the optional description field from a
// JSON object tool input, cleaned and bounded for secondary display.
func extractPermissionDescription(inputStr string) string {
	var obj map[string]any
	if err := json.Unmarshal([]byte(inputStr), &obj); err != nil || obj == nil {
		return ""
	}
	desc, ok := obj["description"].(string)
	if !ok {
		return ""
	}
	cleaned := cleanPermissionText(desc)
	if cleaned == "" {
		return ""
	}
	out, _ := truncatePermissionRunes(cleaned, permissionDescriptionMaxRunes)
	return out
}

func normalizePermissionOptions(raw []byte) []string {
	if len(raw) == 0 {
		return []string{}
	}
	var opts []string
	if err := json.Unmarshal(raw, &opts); err != nil || opts == nil {
		return []string{}
	}
	return opts
}

// buildUIPermissionCard formats a permission_requests row into the shared UI
// payload consumed by both For You and the thread permission banner.
func buildUIPermissionCard(row uiPermissionRow) map[string]any {
	inputStr := normalizePermissionInput(row.InputRaw)
	cmd, cmdTrunc := extractPermissionCommand(row.Tool, inputStr)
	desc := extractPermissionDescription(inputStr)
	if desc == cmd {
		desc = ""
	}
	opts := normalizePermissionOptions(row.OptionsRaw)
	sinceVal := row.CreatedAt
	if row.Since != nil && !row.Since.IsZero() {
		sinceVal = *row.Since
	}
	card := map[string]any{
		"id":                row.ID,
		"request_id":        row.RequestID,
		"type":              "permission_request",
		"kind":              row.Kind,
		"session_id":        row.SessionID,
		"handle":            row.Handle,
		"agent_type":        nullableString(row.AgentType),
		"repo":              nullableString(row.Repo),
		"machine":           row.Machine,
		"session_code":      row.SessionCode,
		"session_role":      row.SessionRole,
		"tool":              nullableString(row.Tool),
		"command":           cmd,
		"command_truncated": cmdTrunc,
		"description":       nullableString(desc),
		"input":             inputStr,
		"input_truncated":   row.InputTruncated,
		"input_sha256":      nullableString(row.InputSHA256),
		"options":           opts,
		"state":             row.State,
		"since":             sinceVal.UTC().Format(time.RFC3339Nano),
		"expires_on":        nullableTime(row.ExpiresOn),
		"requested_on":      row.CreatedAt.UTC().Format(time.RFC3339Nano),
	}
	return card
}
