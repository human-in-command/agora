// The providers (Anthropic, Z.ai…): local accounts and quotas.
package contract

// Provider: mandatory to be registered. `Name` is the provider's key
// (`anthropic`), `Label` its displayed name.
type Provider interface {
	Name() string
	Label() string
	MachineAccounts() ([]LocalAccount, error)
	Identifier(c LocalAccount) string // never a token nor its fingerprint; "": none
}

// ReadsQuotas: agora/account.quota.read.
type ReadsQuotas interface {
	ReadQuotas(c LocalAccount) (*Quotas, error)
	ReadQuotasCondition(c LocalAccount) string
}

// ListsModels: agora/account.models.list.
type ListsModels interface {
	ListModels(c LocalAccount) ([]map[string]any, error)
	ListModelsCondition(c LocalAccount) string
}
