package machine

// Spawn a process outside the connector's control group. The `agora.service`
// user unit has `KillMode=control-group`: everything it spawns dies at its
// restart — measured down to the `claude daemon run` daemon, which hosts the
// `claude --bg` sessions. On Linux with user systemd, the command goes into
// a transient scope (`systemd-run --user --scope`): the process stays the
// direct child of the caller (systemd-run replaces itself there with the
// command: same PID, same outputs, same environment), but its group is no
// longer the service's. No CPU weight set: the scope falls into `app.slice`,
// at the default weight, like `agora.service`. Elsewhere (macOS, Windows,
// Linux without user systemd): the command as is, as before —
// outofservice_linux.go, outofservice_other.go.

import (
	"strings"
)

// OutOfServiceCommand (pure): `cmd` prefixed by `systemd-run` (its path) for
// a transient scope unit named after `unit` (sanitized), described by that
// name, collected at its end (`--collect`), without chatter (`--quiet`).
func OutOfServiceCommand(systemdRun string, cmd []string, unit string) []string {
	name := UnitName(unit)
	out := []string{systemdRun, "--user", "--scope", "--collect", "--quiet", "--unit=" + name, "--description=" + name, "--"}
	return append(out, cmd...)
}

// UnitName: a valid systemd unit name (letters, digits, `:_.-`, the rest as
// `-`), 200 characters at most.
func UnitName(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == ':', r == '_', r == '.', r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	n := b.String()
	if len(n) > 200 {
		n = n[:200]
	}
	if n == "" {
		n = "agora"
	}
	return n
}
