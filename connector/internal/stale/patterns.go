// Package perimes: what, on the machine, still describes the old Agora. An
// agent that starts reads its tool's skills and its repository's guides
// before the welcome sheet; if they describe `agora-hook`, `curl` and
// `~/.config/agora/token`, nothing warned it (an old `sentinel-agora` skill
// on one machine; a `regles.md` in a repository).
//
// A single list of patterns (a "single list" idea): the connector's
// detection, the "Instructions des projets" step of `agora installer` and the
// tests read it here. It serves for REPORTING; the removal offered to the
// human keeps its strict rules (`installation.V1Skill`).
//
// A pattern that becomes live again in Agora's code must leave the list: the
// "no live pattern" test walks `connector/` and `sentinel_agora/` and fails if
// it finds one outside the places that detect or remove the old
// installation.
package stale

import "strings"

// Pattern: a text of the old Agora.
type Pattern struct {
	Text string
}

// V1Routes: what only a v1 API skill names; the strict rule of
// `installation.V1Skill` reads them here.
var V1Routes = []string{"/conversations", "X-Agora-Agent", "X-Agora-Repo", "/onboarding/claude"}

// Patterns: the texts looked for, in the order in which they are said.
var Patterns = []Pattern{
	{"agora-watch"},
	{"agora-relay"},
	{"agora-hook"},
	{".config/agora/token"},
	{"/presence?agent="},
	{"AGORA_AUTHOR"},
	{"AGORA_MUTE"},
	{"X-Agora-Agent"},
	{"X-Agora-Repo"},
	{"/conversations"},
	{"/onboarding/claude"},
	// The guides of the v1 wake-up (old "## Agora" sections of
	// repositories). Not `/onboarding/` alone: `/v2/onboarding/agora/…`
	// serves the connector updates.
	{"/onboarding/watching"},
	{"/onboarding/guides"},
}

// MaxLines: the line numbers kept per file.
const MaxLines = 10

// Find: the numbers of the lines (from 1, MaxLines at most) where a
// pattern appears, and the patterns found, in the order of Patterns. Nothing:
// no pattern.
func Find(content string) (lines []int, patterns []string) {
	seenSet := map[string]bool{}
	for i, l := range strings.Split(content, "\n") {
		touched := false
		for _, m := range Patterns {
			if strings.Contains(l, m.Text) {
				touched = true
				seenSet[m.Text] = true
			}
		}
		if touched && len(lines) < MaxLines {
			lines = append(lines, i+1)
		}
	}
	for _, m := range Patterns {
		if seenSet[m.Text] {
			patterns = append(patterns, m.Text)
		}
	}
	return lines, patterns
}

// Contains: does a pattern appear in `contenu`?
func Contains(content string) bool {
	for _, m := range Patterns {
		if strings.Contains(content, m.Text) {
			return true
		}
	}
	return false
}
