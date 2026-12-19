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

func unmarshalJSONStringField(obj map[string]json.RawMessage, key string) (string, bool) {
	raw, ok := obj[key]
	if !ok {
		return "", false
	}
	var s *string
	if json.Unmarshal(raw, &s) != nil || s == nil {
		return "", false
	}
	return *s, true
}

// extractPermissionCommand returns the real command preview from the tool input
// JSON and reports whether the preview was truncated. It never substitutes the
// agent-authored description field for the real command.
func extractPermissionCommand(tool, inputStr string) (string, bool) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal([]byte(inputStr), &obj); err != nil {
		obj = nil
	}
	text := ""
	if obj != nil {
		fieldName := permissionCommandFieldByTool[strings.ToLower(strings.TrimSpace(tool))]
		if fieldName != "" {
			if v, ok := unmarshalJSONStringField(obj, fieldName); ok && strings.TrimSpace(v) != "" {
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
	var obj map[string]json.RawMessage
	if err := json.Unmarshal([]byte(inputStr), &obj); err != nil || obj == nil {
		return ""
	}
	desc, ok := unmarshalJSONStringField(obj, "description")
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
// card consumed by both For You and the thread permission banner.
func buildUIPermissionCard(row uiPermissionRow) *permissionRequestCard {
	inputStr := normalizePermissionInput(row.InputRaw)
	cmd, cmdTrunc := extractPermissionCommand(row.Tool, inputStr)
	desc := extractPermissionDescription(inputStr)
	if desc == cmd {
		desc = ""
	}
	sinceVal := row.CreatedAt
	if row.Since != nil && !row.Since.IsZero() {
		sinceVal = *row.Since
	}
	var expires *string
	if row.ExpiresOn != nil {
		formatted := row.ExpiresOn.UTC().Format(time.RFC3339Nano)
		expires = &formatted
	}
	return &permissionRequestCard{
		AgentType:        nullableStrPtr(row.AgentType),
		Command:          cmd,
		CommandTruncated: cmdTrunc,
		Description:      nullableStrPtr(desc),
		ExpiresOn:        expires,
		Handle:           row.Handle,
		ID:               row.ID,
		Input:            inputStr,
		InputSHA256:      nullableStrPtr(row.InputSHA256),
		InputTruncated:   row.InputTruncated,
		Kind:             row.Kind,
		Machine:          row.Machine,
		Options:          normalizePermissionOptions(row.OptionsRaw),
		Repo:             nullableStrPtr(row.Repo),
		RequestID:        row.RequestID,
		RequestedOn:      row.CreatedAt.UTC().Format(time.RFC3339Nano),
		SessionCode:      row.SessionCode,
		SessionID:        row.SessionID,
		SessionRole:      row.SessionRole,
		Since:            sinceVal.UTC().Format(time.RFC3339Nano),
		State:            row.State,
		Tool:             nullableStrPtr(row.Tool),
		Type:             "permission_request",
	}
}
