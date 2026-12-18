package zcode

// WireApproval: contract.RepositoryApproval.
func (z *ZCode) WireApproval(checked func(repo string) bool) {
	z.mu.Lock()
	defer z.mu.Unlock()
	z.checked = checked
}

// ApprovalJudge: contract.ApprovalJudge, the project's tick box in Odea;
// without a judge, nothing is approved.
func (z *ZCode) ApprovalJudge() func(string) bool {
	z.mu.Lock()
	checked := z.checked
	z.mu.Unlock()
	return func(repo string) bool { return checked != nil && checked(repo) }
}
