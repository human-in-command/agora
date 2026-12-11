package codex

import (
	"path/filepath"
	"strings"

	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
)

// WireApproval: contract.RepositoryApproval.
func (c *Codex) WireApproval(checked func(repo string) bool) {
	c.cmu.Lock()
	defer c.cmu.Unlock()
	c.checked = checked
}

// ApprovalJudge: contract.ApprovalJudge, the project's tick box in Agora;
// without a judge, nothing is approved.
func (c *Codex) ApprovalJudge() func(string) bool {
	c.cmu.Lock()
	checked := c.checked
	c.cmu.Unlock()
	return func(repo string) bool { return checked != nil && checked(repo) }
}

// checkedRepo: the folder's project is ticked in Agora, otherwise the refusal.
func (c *Codex) checkedRepo(folder string) error {
	repo := projectOf(folder)
	if !c.ApprovalJudge()(repo) {
		return contract.NewRefusal("%s — %s (codex)", contract.RefusalRepositoryNotApproved, repo)
	}
	return nil
}

// projectOf: the git root of the folder, the enclosing project for a
// submodule; outside git, the folder itself.
func projectOf(folder string) string {
	root := machine.GitRoot(folder)
	if root == "" {
		return folder
	}
	if i := strings.Index(filepath.ToSlash(root), "/.git/modules/"); i > 0 {
		return root[:i]
	}
	return root
}
