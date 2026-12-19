// Repository layout guardrails shared by the human-in-command/* projects: a closed
// allowlist of root entries and a check that every relative Markdown link resolves
// to a file on disk.
package internal_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// localRootArtifacts are gitignored or machine-local entries that may sit at the
// root of a checkout without belonging to the repository layout.
var localRootArtifacts = map[string]bool{
	".git": true, ".worktrees": true, ".claude": true, "AGENT.local.md": true,
	"go.work.sum": true, ".env": true, ".DS_Store": true,
}

var rootFileAllowlist = map[string]string{
	"README.md": "", "CHANGELOG.md": "", "LICENSE": "", "NOTICE": "",
	"AGENTS.md": "", "CLAUDE.md": "", "Dockerfile": "", "docker-compose.yml": "",
	"go.work": "", ".gitignore": "", ".dockerignore": "", ".golangci.yml": "",
}

var rootDirAllowlist = map[string]bool{
	".github": true, ".githooks": true, "AGENT_GUIDES": true, "connector": true, "deploy": true,
	"docs": true, "server": true, "shared": true, "site": true,
	"tests": true, "tools": true, "web": true,
}

// whereToPut names the destination directory a stray root entry likely belongs to.
func whereToPut(name string) string {
	switch {
	case strings.HasSuffix(name, ".md"):
		return "docs/guides/, docs/reference/, AGENT_GUIDES/ or .github/"
	case strings.Contains(name, "docker"):
		return "deploy/"
	case strings.HasSuffix(name, ".json"), strings.HasSuffix(name, ".yml"), strings.HasSuffix(name, ".yaml"):
		return "tests/, tools/ or .github/"
	default:
		return "docs/, deploy/, tools/, tests/ or .github/"
	}
}

func TestRepositoryRootAllowlist(t *testing.T) {
	t.Parallel()
	root, err := repositoryRoot()
	if err != nil {
		t.Fatalf("repository root: %v", err)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatalf("read root: %v", err)
	}
	for _, entry := range entries {
		name := entry.Name()
		if localRootArtifacts[name] {
			continue
		}
		if entry.IsDir() {
			if !rootDirAllowlist[name] {
				t.Errorf("root directory %q is outside the layout allowlist; move it under one of the known directories (%s)", name, whereToPut(name))
			}
			continue
		}
		if _, ok := rootFileAllowlist[name]; !ok {
			t.Errorf("root file %q is outside the layout allowlist; move it to %s", name, whereToPut(name))
		}
	}
}

// markdownLinkTargets extracts the relative link targets of a Markdown source,
// skipping fenced code blocks.
func markdownLinkTargets(src string) []string {
	var targets []string
	inCode := false
	for _, line := range strings.Split(src, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") {
			inCode = !inCode
			continue
		}
		if inCode {
			continue
		}
		targets = append(targets, inlineLinkTargets(line)...)
	}
	return targets
}

// inlineLinkTargets extracts the "(target)" part of every "[text](target)" of a
// single line that is not a code span.
func inlineLinkTargets(line string) []string {
	var targets []string
	for {
		open := strings.Index(line, "](")
		if open < 0 {
			return targets
		}
		closeIdx := strings.Index(line[open+2:], ")")
		if closeIdx < 0 {
			return targets
		}
		target := line[open+2 : open+2+closeIdx]
		if isRelativeLinkTarget(target) {
			targets = append(targets, target)
		}
		line = line[open+2+closeIdx+1:]
	}
}

func isRelativeLinkTarget(target string) bool {
	if target == "" || target == "link" {
		return false
	}
	return !strings.HasPrefix(target, "http://") &&
		!strings.HasPrefix(target, "https://") &&
		!strings.HasPrefix(target, "mailto:") &&
		!strings.HasPrefix(target, "#")
}

// markdownFilesForLayoutCheck lists the Markdown files whose links are guarded.
func markdownFilesForLayoutCheck(t *testing.T, root string) []string {
	t.Helper()
	files := []string{
		filepath.Join(root, "README.md"),
		filepath.Join(root, "AGENTS.md"),
	}
	gh, err := filepath.Glob(filepath.Join(root, ".github", "*.md"))
	if err != nil {
		t.Fatalf("glob .github: %v", err)
	}
	files = append(files, gh...)
	err = filepath.WalkDir(filepath.Join(root, "docs"), func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".md") {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk docs: %v", err)
	}
	return files
}

func TestMarkdownInternalLinks(t *testing.T) {
	t.Parallel()
	root, err := repositoryRoot()
	if err != nil {
		t.Fatalf("repository root: %v", err)
	}
	for _, path := range markdownFilesForLayoutCheck(t, root) {
		src, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			t.Fatalf("relative path for %s: %v", path, err)
		}
		for _, target := range markdownLinkTargets(string(src)) {
			clean := strings.SplitN(target, "#", 2)[0]
			if clean == "" {
				continue
			}
			resolved := filepath.Join(filepath.Dir(path), filepath.FromSlash(clean))
			if _, err := os.Stat(resolved); err != nil {
				t.Errorf("%s: relative link target %q does not exist on disk", rel, target)
			}
		}
	}
}
