package grok

import "agora/connector/internal/contract"

var _ contract.NotApplicable = (*Agent)(nil)

// NotApplicable declares capabilities that do not apply to grok's
// autonomous headless execution mode.
func (*Agent) NotApplicable() map[string]string {
	return map[string]string{
		"agora/session.permission.answer": "runs with --always-approve without interactive permission prompts",
		"agora/host.sessions.list":        "only conversations spawned by the connector are tracked",
	}
}
