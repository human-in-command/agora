package httpapi

// derefStrPtr is shared by the UI handlers of several files (quotas, pulse,
// machines, content…): it lives here, in one small named file, not in whichever
// handler file happened to be split first.
func derefStrPtr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
