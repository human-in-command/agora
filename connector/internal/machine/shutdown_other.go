//go:build unix && !linux

package machine

// zombie: not read outside Linux (macOS: ProcessStart is not ported,
// Stop refuses before).
func zombie(int) bool { return false }
