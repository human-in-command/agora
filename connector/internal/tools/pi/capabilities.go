package pi

import "agora/connector/internal/contract"

var _ contract.NotApplicable = (*Agent)(nil)

// NotApplicable declares capabilities that do not apply to pi's autonomous
// headless execution mode.
func (*Agent) NotApplicable() map[string]string {
	return map[string]string{
		"agora/session.permission.answer": "pi runs its enabled built-in tools (read, bash, edit, write, …) without per-call approval; the run is launched --no-approve and the repository is approved in Odea",
		"agora/host.sessions.list":        "only conversations spawned by the connector are tracked",
	}
}
