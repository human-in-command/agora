package httpapi

import ()

// sessionRepoSQLExpr returns a PostgreSQL expression resolving the repository
// name for a session joined with its agent (aliases `s` and `a`).
//
// Repo-scoped agents (a.name <> a.agent_type) declare an explicit repository on
// a.repo; that value takes precedence over session paths so subdirectories or
// worktrees in s.cwd do not create spurious repositories. Legacy generic agents
// (a.name = a.agent_type) or agents with an empty a.repo fall back in order to
// the basename of s.repo_root, the basename of s.cwd, a.repo, and finally
// defaultLiteral.
func sessionRepoSQLExpr(defaultLiteral string) string {
	return `COALESCE(` +
		`CASE WHEN a.name <> a.agent_type THEN NULLIF(a.repo, '') END, ` +
		`NULLIF(regexp_replace(regexp_replace(COALESCE(s.repo_root, ''), '[/\\]+$', ''), '^.*[/\\]', ''), ''), ` +
		`NULLIF(regexp_replace(regexp_replace(COALESCE(s.cwd, ''), '[/\\]+$', ''), '^.*[/\\]', ''), ''), ` +
		`NULLIF(a.repo, ''), ` +
		defaultLiteral +
		`)`
}
