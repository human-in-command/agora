package httpapi

import (
	"bytes"
	"encoding/json"
)

// sessionCapabilitiesSummaryJSON is the capability summary of a participant:
// the declared keys, and the reason of each absent one. Both are always
// present, never null.
type sessionCapabilitiesSummaryJSON struct {
	No  map[string]string `json:"no"`
	Yes []string          `json:"yes"`
}

// unescapedJSON encodes a value as WriteJSON would, HTML left as it is, so a
// raw value placed in a response reads as the decoded value it replaces.
func unescapedJSON(v any) json.RawMessage {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if enc.Encode(v) != nil {
		return json.RawMessage("null")
	}
	return bytes.TrimRight(buf.Bytes(), "\n")
}
