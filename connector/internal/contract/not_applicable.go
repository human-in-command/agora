package contract

// NotApplicable is an optional interface implemented by adapters for
// capabilities that do not apply to their execution mode (for example,
// interactive permission answers on an autonomous headless CLI or host session
// listing when the adapter only tracks sessions it spawned).
// Returned keys map capability ID to a concise human-readable reason.
type NotApplicable interface {
	NotApplicable() map[string]string
}
