package httpapi

import "time"

// derefStrPtr is shared by the UI handlers of several files (quotas, pulse,
// machines, content…): it lives here, in one small named file, not in whichever
// handler file happened to be split first.
func derefStrPtr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// ptrOf returns a pointer to v; it fills the nullable pointer fields of the
// typed UI payloads without a nil-check at each site.
func ptrOf[T any](v T) *T { return &v }

// nullableStrPtr is the typed twin of nullableString: "" becomes a nil *string,
// which encodes to null on a key that is always present.
func nullableStrPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// nullableTimeStr is the typed twin of nullableTime: nil stays nil, otherwise
// the RFC3339Nano text, so dates on the wire keep their exact text form.
func nullableTimeStr(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := t.UTC().Format(time.RFC3339Nano)
	return &s
}
