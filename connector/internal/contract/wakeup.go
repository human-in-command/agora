package contract

// The "Réveil" line of the welcome, and that of permissions: a single
// source, the connector, which knows at the time it serves whether the
// session is delivered. In simple words: what the session must do, not how
// the connector goes about it (Delivery.Detail, for the log and
// introspection).

// PartialWakeup: optional, without capability — the delivered tool does not
// receive on its own at rest. `IdleWakeup` says how it then receives ("au
// prochain message de l'humain"), "" if it receives at rest as during a turn
// (this conversation, `cle`).
type PartialWakeup interface {
	IdleWakeup(key string) string
}

// IdleWakeup: what tool `o` says (PartialWakeup), "" without it.
func IdleWakeup(o any, key string) string {
	if p, ok := o.(PartialWakeup); ok {
		return p.IdleWakeup(key)
	}
	return ""
}

// LaunchMode: optional, without capability — the permission mode the
// tool receives when the connector spawns it with `permission` (the
// machine's `tools.<outil>.permission` configuration); a tool that takes
// none (cursor-agent: no spawn mode any more) does not implement it.
type LaunchMode interface {
	LaunchModeFor(permission string) string
}

// DeliveredWakeupLine: the session is delivered by the connector. `atRest`:
// IdleWakeup ("": even at rest).
func DeliveredWakeupLine(atRest string) string {
	if atRest == "" {
		return "Wake-up: messages from your threads arrive on their own, even while idle."
	}
	return "Wake-up: messages from your threads arrive on their own during a turn; while idle, " +
		atRest + "."
}

// NoWakeupLine: the session is not delivered, because of `reason`.
func NoWakeupLine(reason string) string {
	return "Wake-up: no — " + reason + ": read your threads yourself (`agora threads`)."
}

// PermissionsLine: the tool's permission mode, only if it is known (""
// otherwise: never "unknown mode"). `fromLaunch`: the mode was not seen, it
// is the one with which the connector spawned the session
// (`tools.<tool>.permission` of its configuration). Agora does not touch
// it: the line says it, it does not change it.
func PermissionsLine(mode string, fromLaunch bool) string {
	if mode == "" {
		return ""
	}
	if fromLaunch {
		return "Tool permissions: " + mode + " (from launch)."
	}
	return "Tool permissions: " + mode + "."
}
