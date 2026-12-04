//go:build !windows

package machine

// Outside Windows, POSIX permissions (0700, 0600) protect the single folder:
// nothing to set here.

// ProtectDir: no effect outside Windows.
func ProtectDir(string) error { return nil }

// ProtectedFolder: always "" outside Windows (permissions are checked
// separately).
func ProtectedFolder(string) string { return "" }
