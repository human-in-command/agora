//go:build !linux

package machine

// OutsideService: outside Linux, no systemd control group to leave — the
// command as is. On Windows, leaving the job of the scheduled task is done
// by a process creation flag, not by the command line:
// tools/claude/process_windows.go.
func OutsideService(cmd []string, _ string) []string { return cmd }
