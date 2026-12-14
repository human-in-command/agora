package domain

import "strings"

// Kilo Gateway, served by OpenCode under the "kilo" provider, is a free-tier
// account only: the connector declares a "kilo" subscription account at the
// free billing tier, and offers only its `:free` models and its free
// auto-router, at zero announced cost (the OpenCode tool's guard). A paid
// Kilo model is never offered — like OpenRouter, the server holds the
// provider to its free identifiers (see OfferModelAllowed), and a free-tier
// account is never treated as ZDR (see providerZDR in data_marks.go).
//
// KiloFreeRouter is Kilo's free auto-router: each request goes to a free
// model available at call time. The grid names it "free"
// (server/models/opencode__kilo.json): a line carries no path, and what the
// machine declares completes it, as for OpenRouter's router.
const KiloFreeRouter = "kilo/kilo-auto/free"

// kiloOfferAllowed reports whether a machine-offered model identifier may be
// selected for the Kilo provider: `kilo/…`, a `:free` variant or the free
// auto-router. The identifier is already lowercased by the caller.
func kiloOfferAllowed(m string) bool {
	return strings.HasPrefix(m, "kilo/") && (strings.HasSuffix(m, ":free") || m == KiloFreeRouter)
}
