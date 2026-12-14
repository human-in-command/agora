package domain

// Requesty, served by OpenCode under the "requesty" provider, is a free-tier
// account only: the connector declares a "requesty" subscription account at
// the free billing tier, and offers only the zero-cost models of the
// machine's `provider.requesty.whitelist`, shipped here as the whitelist
// this version recognizes, at zero announced cost (the OpenCode tool's
// guard). A non-whitelisted Requesty model is never offered — like Kilo,
// the server holds the provider to its free identifiers (see
// OfferModelAllowed), and a free-tier account is never treated as ZDR (see
// providerZDR in data_marks.go). A "limit of concurrent requests" refusal
// at a zero balance is a wait (retry_at backoff, see free_backoff.go), not
// a failure.
var requestyWhitelist = map[string]bool{
	"requesty/google/gemma-4-31b-it":                         true,
	"requesty/nvidia/nemotron-3-ultra-550b-a55b":             true,
	"requesty/nvidia/nemotron-3.5-lightning-30b-a3b":         true,
	"requesty/nvidia/nemotron-3-nano-omni-30b-a3b-reasoning": true,
}

// requestyOfferAllowed reports whether a machine-offered model identifier
// may be selected for the Requesty provider: one of the whitelist's
// zero-cost models, under the `requesty/` provider path. The identifier is
// already lowercased by the caller.
func requestyOfferAllowed(m string) bool {
	return requestyWhitelist[m]
}
