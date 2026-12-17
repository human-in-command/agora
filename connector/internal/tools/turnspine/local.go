package turnspine

// The local subscription, said once here for every turn-based adapter.
//
// A subscription served by the machine's own local endpoint arrives with the
// Odea provider LocalProvider, and the requested model is then
// "<endpoint-id>/<model-id>" — the endpoint id is the machine configuration's
// provider_id of that endpoint, NOT a provider name. The model's prefix
// must never be compared with LocalProvider, nor taken for a provider of
// its own.

import "strings"

// LocalProvider: the Odea provider of a subscription served by the machine's
// own local endpoint.
const LocalProvider = "local"

// IsLocal: whether provider is the local subscription's provider.
func IsLocal(provider string) bool {
	return strings.EqualFold(strings.TrimSpace(provider), LocalProvider)
}

// ModelPrefix: the first segment of a model reference — the provider's name,
// or the endpoint's id on a local subscription.
func ModelPrefix(model string) string {
	p, _, _ := strings.Cut(strings.TrimSpace(model), "/")
	return p
}

// ServesModel: whether the Odea provider provider serves model. A local
// subscription serves every model (the prefix is its endpoint's id); another
// provider serves only the models under its own prefix.
func ServesModel(provider, model string) bool {
	if IsLocal(provider) {
		return true
	}
	provider = strings.TrimSpace(provider)
	model = strings.TrimSpace(model)
	return provider != "" && model != "" && strings.HasPrefix(model, provider+"/")
}

// OdeaProvider: the Odea provider serving model on the subscription
// provider — the model's prefix names it, except on a local subscription
// where the prefix is the endpoint's id and the provider stays local.
func OdeaProvider(provider, model string) string {
	if IsLocal(provider) {
		return LocalProvider
	}
	if p := ModelPrefix(model); p != "" {
		return p
	}
	return strings.TrimSpace(provider)
}
