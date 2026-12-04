//go:build !windows

package update

// Release: no effect outside Windows, where `rename` replaces its target
// atomically, even a running executable.
func Release(string) error { return nil }
