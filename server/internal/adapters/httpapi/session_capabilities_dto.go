package httpapi

// sessionCapabilitiesSummaryJSON is the capability summary of a participant:
// the declared keys, and the reason of each absent one. Both are always
// present, never null.
type sessionCapabilitiesSummaryJSON struct {
	No  map[string]string `json:"no"`
	Yes []string          `json:"yes"`
}
