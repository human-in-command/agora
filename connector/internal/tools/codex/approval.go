package codex

import "agora/connector/internal/machine"

// WireApproval: contract.RepositoryApproval.
func (c *Codex) WireApproval(checked func(repo string) bool) {
	c.cmu.Lock()
	defer c.cmu.Unlock()
	c.checked = checked
}

// ApprovalJudge: contract.ApprovalJudge, the project's tick box in Odea;
// without a judge, nothing is approved.
func (c *Codex) ApprovalJudge() func(string) bool {
	c.cmu.Lock()
	checked := c.checked
	c.cmu.Unlock()
	return func(repo string) bool { return checked != nil && checked(repo) }
}

// checkedRepo: the folder's project (machine.ResolveProject) is ticked in
// Odea, otherwise the refusal — the one rule of every tool.
func (c *Codex) checkedRepo(folder string) error {
	judge := c.ApprovalJudge()
	_, err := machine.CheckedProject(folder, machine.HostProjectRules(nil, judge), judge)
	return err
}
