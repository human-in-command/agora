package machine

// ContainingDeclaredRepository: the deepest declared path that contains `chemin`
// (the longest `RepositoryKey` key), or "". Same comparison as `UnderRepositoryRoot`:
// by components, case-insensitive on Windows, drive letters; a POSIX path is
// never under a Windows path, nor the reverse. Pure.
func ContainingDeclaredRepository(path string, declared []string) string {
	if RepositoryKey(path) == "" {
		return ""
	}
	better, n := "", 0
	for _, d := range declared {
		dk := RepositoryKey(d)
		if dk == "" {
			continue
		}
		if _, ok := UnderRepositoryRoot(path, []string{d}); !ok {
			continue
		}
		if len(dk) > n {
			better, n = d, len(dk)
		}
	}
	return better
}

// BrowserApproved: is folder `chemin` approved? It takes the value of the
// declared repository that contains it (the deepest); outside any declared
// repository, `approuve` decides on the path itself (its checkbox, or a
// trusted root). `approuve` nil: nothing is approved. Pure. The counterpart,
// for the browser, of the server's `depot_a_approuver`.
func BrowserApproved(path string, declared []string, approved func(string) bool) bool {
	if approved == nil {
		return false
	}
	if d := ContainingDeclaredRepository(path, declared); d != "" {
		return approved(d)
	}
	return approved(path)
}
