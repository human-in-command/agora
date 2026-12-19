package httpapi

import (
	"bytes"
	"encoding/json"
)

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

// canonicalRawMap returns a decoded JSON object whose values read on the wire as
// the decoded values they replace: keys sorted, numbers as floats, HTML
// unescaped. A nil map stays nil (null).
func canonicalRawMap(m map[string]json.RawMessage) map[string]json.RawMessage {
	if m == nil {
		return nil
	}
	out := make(map[string]json.RawMessage, len(m))
	for k, raw := range m {
		var decoded any
		if json.Unmarshal(raw, &decoded) != nil {
			return nil
		}
		out[k] = unescapedJSON(decoded)
	}
	return out
}
