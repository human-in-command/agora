package machine

// Primary git remote detection (without assuming `origin`, always normalized
// without credentials or port) and main-branch merge tracking for end-of-session
// repository prompts. All git commands are strictly local and timeout-bounded.

import (
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

const gitMetaTimeout = 5 * time.Second

// NormalizeRemote turns a git remote URL into `host/owner/repo` (lowercase),
// stripping scheme, credentials/userinfo, port, and trailing `.git`.
// Returns "" for empty inputs, local filesystem paths, or unparseable strings.
func NormalizeRemote(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if strings.HasPrefix(s, "/") || strings.HasPrefix(s, "~") || strings.HasPrefix(s, ".") {
		return ""
	}
	// Reject Windows drive paths such as `C:\repo` or `C:/repo`.
	if len(s) >= 2 && s[1] == ':' && ((s[0] >= 'a' && s[0] <= 'z') || (s[0] >= 'A' && s[0] <= 'Z')) {
		if len(s) == 2 || s[2] == '\\' || s[2] == '/' {
			return ""
		}
	}

	var host, path string
	if strings.Contains(s, "://") {
		u, err := url.Parse(s)
		if err != nil || strings.EqualFold(u.Scheme, "file") {
			return ""
		}
		host = u.Hostname()
		path = u.Path
	} else if h, p, ok := parseSCP(s); ok {
		host = h
		path = p
	} else if idx := strings.IndexByte(s, '/'); idx > 0 {
		first, rest := s[:idx], s[idx+1:]
		if strings.ContainsAny(first, ".:") {
			if at := strings.LastIndexByte(first, '@'); at >= 0 {
				first = first[at+1:]
			}
			host = stripHostPort(first)
			path = rest
		}
	}

	host = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	cleanPath := cleanRemotePath(path)
	if host == "" || cleanPath == "" {
		return ""
	}
	return host + "/" + cleanPath
}

func parseSCP(s string) (host, path string, ok bool) {
	colon := strings.IndexByte(s, ':')
	if colon <= 0 || colon >= len(s)-1 {
		return "", "", false
	}
	before := s[:colon]
	after := s[colon+1:]
	if strings.ContainsAny(before, "/\\ \t") || strings.ContainsAny(after, " \t") {
		return "", "", false
	}
	if at := strings.LastIndexByte(before, '@'); at >= 0 {
		before = before[at+1:]
	}
	if before == "" {
		return "", "", false
	}
	return before, after, true
}

func stripHostPort(h string) string {
	if strings.HasPrefix(h, "[") {
		if end := strings.IndexByte(h, ']'); end > 1 {
			return h[1:end]
		}
	}
	if c := strings.IndexByte(h, ':'); c >= 0 {
		return h[:c]
	}
	return h
}

func cleanRemotePath(p string) string {
	p = strings.ReplaceAll(strings.TrimSpace(p), "\\", "/")
	parts := strings.Split(p, "/")
	var kept []string
	for _, part := range parts {
		if part != "" {
			kept = append(kept, part)
		}
	}
	joined := strings.Join(kept, "/")
	if strings.HasSuffix(strings.ToLower(joined), ".git") {
		joined = joined[:len(joined)-4]
	}
	joined = strings.Trim(joined, "/")
	return strings.ToLower(joined)
}

// SelectPrimaryRemote chooses the primary remote without assuming `origin`.
// Priority:
//  1. remote tracked by `main`
//  2. remote tracked by `master`
//  3. remote tracked by `currentBranch`
//  4. remote with a `refs/remotes/<name>/HEAD` symref (preferring `main`/`master`)
//  5. the sole configured remote
//  6. `origin` if present, otherwise first remote alphabetically.
//
// Returns `(remoteName, rawURL)` or `("", "")` when no remote is configured.
func SelectPrimaryRemote(
	branchRemotes map[string]string,
	currentBranch string,
	remoteHeads map[string]string,
	remotes map[string]string,
) (string, string) {
	if len(remotes) == 0 {
		return "", ""
	}
	pick := func(name string) (string, string, bool) {
		if name == "" {
			return "", "", false
		}
		if u, ok := remotes[name]; ok && strings.TrimSpace(u) != "" {
			return name, u, true
		}
		return "", "", false
	}

	for _, b := range []string{"main", "master", strings.TrimSpace(currentBranch)} {
		if b == "" {
			continue
		}
		if name, u, ok := pick(branchRemotes[b]); ok {
			return name, u
		}
	}

	if len(remoteHeads) > 0 {
		names := make([]string, 0, len(remoteHeads))
		for r := range remoteHeads {
			if _, ok := remotes[r]; ok {
				names = append(names, r)
			}
		}
		sort.Strings(names)
		for _, r := range names {
			target := remoteHeads[r]
			if target == "main" || target == "master" {
				if name, u, ok := pick(r); ok {
					return name, u
				}
			}
		}
		for _, r := range names {
			if name, u, ok := pick(r); ok {
				return name, u
			}
		}
	}

	if len(remotes) == 1 {
		for r, u := range remotes {
			if strings.TrimSpace(u) != "" {
				return r, u
			}
		}
	}

	if name, u, ok := pick("origin"); ok {
		return name, u
	}

	all := make([]string, 0, len(remotes))
	for r, u := range remotes {
		if strings.TrimSpace(u) != "" {
			all = append(all, r)
		}
	}
	if len(all) == 0 {
		return "", ""
	}
	sort.Strings(all)
	return all[0], remotes[all[0]]
}

// ParseConfigRegexp parses `git config --get-regexp` output lines (`<key> <value>`).
func ParseConfigRegexp(output, prefix, suffix string) map[string]string {
	out := map[string]string{}
	for _, line := range strings.Split(strings.ReplaceAll(output, "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		sp := strings.IndexByte(line, ' ')
		if sp <= 0 {
			continue
		}
		key, val := line[:sp], strings.TrimSpace(line[sp+1:])
		if !strings.HasPrefix(key, prefix) || !strings.HasSuffix(key, suffix) {
			continue
		}
		name := key[len(prefix) : len(key)-len(suffix)]
		if name != "" && val != "" {
			out[name] = val
		}
	}
	return out
}

// ParseRemoteHeads parses `git for-each-ref --format=%(refname) %(symref) refs/remotes`
// and returns `remoteName -> targetBranch` for each `refs/remotes/<r>/HEAD` symref.
func ParseRemoteHeads(output string) map[string]string {
	out := map[string]string{}
	for _, line := range strings.Split(strings.ReplaceAll(output, "\r\n", "\n"), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		ref, sym := fields[0], fields[1]
		if !strings.HasPrefix(ref, "refs/remotes/") || !strings.HasSuffix(ref, "/HEAD") {
			continue
		}
		remoteName := strings.TrimSuffix(strings.TrimPrefix(ref, "refs/remotes/"), "/HEAD")
		prefix := "refs/remotes/" + remoteName + "/"
		if remoteName != "" && strings.HasPrefix(sym, prefix) {
			branch := strings.TrimPrefix(sym, prefix)
			if branch != "" {
				out[remoteName] = branch
			}
		}
	}
	return out
}

var runGitFunc = runGit

func runGit(cwd string, timeout time.Duration, args ...string) (string, error) {
	all := append([]string{"-C", cwd}, args...)
	cmd, end := CommandWithTimeout(timeout, "git", all...)
	defer end()
	cmd.Stdin = nil
	out, err := cmd.Output()
	return strings.TrimSpace(string(out)), err
}

func readGitRemoteMetadata(cwd string, timeout time.Duration) (remotes, branchRemotes, remoteHeads map[string]string, currentBranch string) {
	rawRemotes, err := runGitFunc(cwd, timeout, "config", "--get-regexp", `^remote\..*\.url$`)
	if err != nil || rawRemotes == "" {
		return nil, nil, nil, ""
	}
	remotes = ParseConfigRegexp(rawRemotes, "remote.", ".url")
	if len(remotes) == 0 {
		return nil, nil, nil, ""
	}
	if rawBranches, err := runGitFunc(cwd, timeout, "config", "--get-regexp", `^branch\..*\.remote$`); err == nil {
		branchRemotes = ParseConfigRegexp(rawBranches, "branch.", ".remote")
	}
	if b, err := runGitFunc(cwd, timeout, "symbolic-ref", "--short", "HEAD"); err == nil {
		currentBranch = b
	}
	if rawHeads, err := runGitFunc(cwd, timeout, "for-each-ref", "--format=%(refname) %(symref)", "refs/remotes"); err == nil {
		remoteHeads = ParseRemoteHeads(rawHeads)
	}
	return remotes, branchRemotes, remoteHeads, currentBranch
}

// PrimaryRemote returns the normalized primary remote (`host/owner/repo`) of
// the git repository containing `cwd` (works from linked worktrees as well),
// or "" if the folder is not a git repository or has no remote.
func PrimaryRemote(cwd string) string {
	if strings.TrimSpace(cwd) == "" {
		return ""
	}
	remotes, branchRemotes, remoteHeads, currentBranch := readGitRemoteMetadata(cwd, gitMetaTimeout)
	if len(remotes) == 0 {
		return ""
	}
	_, rawURL := SelectPrimaryRemote(branchRemotes, currentBranch, remoteHeads, remotes)
	return NormalizeRemote(rawURL)
}

// MainBranchHead returns `(branch, commitSHA)` for the repository's main branch
// (the primary remote's HEAD target if it exists locally, else `main`, else `master`).
// Returns `("", "")` if none exists or `cwd` is not a git repository.
func MainBranchHead(cwd string) (string, string) {
	if strings.TrimSpace(cwd) == "" {
		return "", ""
	}
	var candidates []string
	remotes, branchRemotes, remoteHeads, currentBranch := readGitRemoteMetadata(cwd, gitMetaTimeout)
	if len(remotes) > 0 {
		primaryName, _ := SelectPrimaryRemote(branchRemotes, currentBranch, remoteHeads, remotes)
		if b := remoteHeads[primaryName]; b != "" {
			candidates = append(candidates, b)
		}
	}
	candidates = append(candidates, "main", "master")
	seen := map[string]bool{}
	for _, b := range candidates {
		if b == "" || seen[b] {
			continue
		}
		seen[b] = true
		if sha, err := runGitFunc(cwd, gitMetaTimeout, "rev-parse", "--verify", "refs/heads/"+b); err == nil && sha != "" {
			return b, sha
		}
	}
	return "", ""
}

// MainBranchMerged reports whether `startBranch` has strictly advanced from
// `startSHA` (with `startSHA` remaining an ancestor, i.e. fast-forward, merge
// commit, or direct commit on the main branch).
func MainBranchMerged(cwd, startBranch, startSHA string) (merged bool, branch string, commits int) {
	if strings.TrimSpace(cwd) == "" || strings.TrimSpace(startBranch) == "" || strings.TrimSpace(startSHA) == "" {
		return false, "", 0
	}
	currentSHA, err := runGitFunc(cwd, gitMetaTimeout, "rev-parse", "--verify", "refs/heads/"+startBranch)
	if err != nil || currentSHA == "" || currentSHA == startSHA {
		return false, startBranch, 0
	}
	if _, err := runGitFunc(cwd, gitMetaTimeout, "merge-base", "--is-ancestor", startSHA, currentSHA); err != nil {
		return false, startBranch, 0
	}
	rawCount, err := runGitFunc(cwd, gitMetaTimeout, "rev-list", "--count", startSHA+".."+currentSHA)
	if err != nil {
		return false, startBranch, 0
	}
	n, err := strconv.Atoi(strings.TrimSpace(rawCount))
	if err != nil || n <= 0 {
		return false, startBranch, 0
	}
	return true, startBranch, n
}
