package zcode

import "agora/connector/internal/contract"

// WireApproval: contract.RepositoryApproval.
func (z *ZCode) WireApproval(checked func(repo string) bool) {
	z.mu.Lock()
	defer z.mu.Unlock()
	z.checked = checked
}

// ApprovalJudge: contract.ApprovalJudge, the project's tick box in Agora;
// without a judge, nothing is approved.
func (z *ZCode) ApprovalJudge() func(string) bool {
	z.mu.Lock()
	checked := z.checked
	z.mu.Unlock()
	return func(repo string) bool { return checked != nil && checked(repo) }
}

// checkedRepo: the project is ticked in Agora, otherwise the refusal.
func (z *ZCode) checkedRepo(repo string) error {
	if !z.ApprovalJudge()(repo) {
		return contract.NewRefusal("%s — %s (zcode)", contract.RefusalRepositoryNotApproved, repo)
	}
	return nil
}
