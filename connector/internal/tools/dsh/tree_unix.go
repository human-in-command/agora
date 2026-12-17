//go:build !windows

package dsh

// wrapCommand is the identity on POSIX (the `dsh` bin is a node script with a
// shebang, exec'd directly). The process-tree kill lives in the shared spine
// (tools/turnspine).
func wrapCommand(argv []string, env *[]string) []string { return argv }
