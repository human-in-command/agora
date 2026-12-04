// Package contract carries the contract of the machine's adapters: the
// machine, the tools (Claude Code, ZCode…), the providers (Anthropic,
// Z.ai…), and Agora's 14 capabilities (formerly `agora_contrat.py`).
//
// The mandatory interfaces carry no capability. Each capability is a small
// optional interface of two methods: the operation, and its precondition,
// cheap and without side effect (`""` = it holds). An adapter that does not
// implement the interface does not have the capability: Agora reads it "non,
// l'adaptateur X n'implémente pas …".
//
// Split by interface/family: this file only carries the shared constants.
// See errors.go (refusals and failures), states.go (State, Yes, No and the
// declaration), objects.go (the types exchanged field by field with the
// Python), machine.go (the Machine interface and its neighbours), tools.go
// (the Tool interface and the optional capabilities), providers.go,
// introspection.go (Vocabulary and CapabilitiesOf). The `Deliveries` register,
// which has a mutex, is out of the contract: package `deliveries`.
package contract

// CONTRACT: the version of the contract, carried by every declaration to
// Agora (`agora_contrat.CONTRAT`).
const CONTRACT = 1

// MaxReason: length of a declared "non" reason (agora_contrat.RAISON_MAX).
const MaxReason = 200

// MaxText: length of `via` and `precision` (agora_contrat.TEXTE_MAX).
const MaxText = 200

// MaxModels: the bound of the model catalogue declared per tool (the
// server's `dl.MODELES_MAX`; cursor-agent declares 256 of them, as
// measured).
const MaxModels = 300

// MaxModelLabel: the length of a model label (the server's
// `dl.LIBELLE_MODELE_MAX`; 48 characters at cursor-agent, "(NO ZDR)"
// included).
const MaxModelLabel = 60

// Reliabilities.
const (
	Observed = "observed"
	Assumed  = "assumed"
)
