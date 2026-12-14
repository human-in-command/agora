package providers

import (
	"os"

	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
	"agora/connector/internal/tools/claude"
	"agora/shared/apiv3"
)

// ReadQuotasCondition reports why quota reading is skipped when no optional
// quota_url is configured.
func (o *OpenCodeZen) ReadQuotasCondition(c contract.LocalAccount) string {
	if confString(c, "quota_url", o.quotaURL()) == "" {
		return "OpenCode Zen Free does not expose a quota endpoint (optional quota_url not configured)"
	}
	return ""
}

// ReadQuotasConditionCode returns the structured code when ReadQuotasCondition refuses.
func (o *OpenCodeZen) ReadQuotasConditionCode(c contract.LocalAccount) apiv3.QuotaReadCode {
	if o.ReadQuotasCondition(c) != "" {
		return apiv3.QuotaReadNoEndpoint
	}
	return ""
}

func (a *Anthropic) ReadQuotasCondition(c contract.LocalAccount) string {
	if r := claudeReconnection(c); r != "" {
		return r
	}
	if !machine.IsRegularFile(machine.Expand(confString(c, "identifiants", claude.Credentials))) {
		return "Claude credentials not found (~/.claude/.credentials.json)"
	}
	return ""
}

// ReadQuotasConditionCode returns the structured code when ReadQuotasCondition refuses.
func (a *Anthropic) ReadQuotasConditionCode(c contract.LocalAccount) apiv3.QuotaReadCode {
	if a.ReadQuotasCondition(c) != "" {
		return apiv3.QuotaReadAuthFailed
	}
	return ""
}

func (z *Zai) ReadQuotasCondition(c contract.LocalAccount) string {
	path := confString(c, "identifiants_zcode", z.zcodeCredentials)
	if _, err := os.Stat(machine.Expand(path)); path == "" || err != nil {
		return "ZCode vault not found (" + path + ")"
	}
	return ""
}

// ReadQuotasConditionCode returns the structured code when ReadQuotasCondition refuses.
func (z *Zai) ReadQuotasConditionCode(c contract.LocalAccount) apiv3.QuotaReadCode {
	if z.ReadQuotasCondition(c) != "" {
		return apiv3.QuotaReadAuthFailed
	}
	return ""
}
