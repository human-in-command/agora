package dsh

import "agora/connector/internal/contract"

var _ contract.NotApplicable = (*Agent)(nil)

// NotApplicable declares capabilities that do not apply to dsh's headless
// execution mode.
func (*Agent) NotApplicable() map[string]string {
	return map[string]string{
		"agora/session.permission.answer": "dsh headless has no answerer: approvals fail closed; the run is launched --permission-mode workspace-write (landlock rooted at the repo) and the repository is approved in Odea",
		"agora/host.sessions.list":        "only conversations spawned by the connector are tracked",
	}
}
