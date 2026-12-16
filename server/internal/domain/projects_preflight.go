package domain

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"agora/shared/apiv3"
)

// Project sheet preflight: option building, bounded text matching and field
// validation.

// BuildPreflightOptions builds the anti-leak pre-flight context for ownRepo from the owner's
// repositories (including merged ones), key aliases, forge host aliases, and machine names.
// Repositories merged into ownRepo (directly or transitively) belong to the same project:
// their display names and keys do not count as "other repositories", while their forge hosts
// still count as internal forge hosts.
// preflightHostSet gathers the forge hosts of the aliases and of every
// repository key (local keys excluded).
func preflightHostSet(repos []Repository, aliasesMap map[int64][]string, forgeAliases []ForgeAlias) map[string]bool {
	hostSet := map[string]bool{}
	for _, f := range forgeAliases {
		if h := strings.TrimSpace(f.AliasHost); h != "" {
			hostSet[h] = true
		}
		if h := strings.TrimSpace(f.CanonicalHost); h != "" {
			hostSet[h] = true
		}
	}
	addHost := func(key string) {
		if strings.HasPrefix(key, "local:") {
			return
		}
		if host, _, ok := strings.Cut(key, "/"); ok && host != "" {
			hostSet[host] = true
		}
	}
	for _, r := range repos {
		addHost(r.CanonicalKey)
		for _, ak := range aliasesMap[r.ID] {
			addHost(ak)
		}
	}
	return hostSet
}

// preflightOthers gathers the display names and non-local keys of repositories
// outside the owner's merge root.
func preflightOthers(ownRepo Repository, ownRoot int64, repos []Repository, aliasesMap map[int64][]string, resolveRoot func(int64) int64) (names, keys []string) {
	for _, r := range repos {
		if r.ID == ownRepo.ID || resolveRoot(r.ID) == ownRoot {
			continue
		}
		names = append(names, r.DisplayName)
		if !strings.HasPrefix(r.CanonicalKey, "local:") {
			keys = append(keys, r.CanonicalKey)
		}
		for _, ak := range aliasesMap[r.ID] {
			if !strings.HasPrefix(ak, "local:") {
				keys = append(keys, ak)
			}
		}
	}
	return names, keys
}

func BuildPreflightOptions(
	ownRepo Repository,
	repos []Repository,
	aliasesMap map[int64][]string,
	forgeAliases []ForgeAlias,
	machineNames []string,
) PreflightOptions {
	byID := make(map[int64]Repository, len(repos)+1)
	for _, r := range repos {
		byID[r.ID] = r
	}
	byID[ownRepo.ID] = ownRepo

	resolveRoot := func(id int64) int64 {
		cur := id
		for hops := 0; hops < 5; hops++ {
			r, ok := byID[cur]
			if !ok || r.MergedIntoID == nil {
				break
			}
			cur = *r.MergedIntoID
		}
		return cur
	}
	ownRoot := resolveRoot(ownRepo.ID)
	hostSet := preflightHostSet(repos, aliasesMap, forgeAliases)
	otherNames, otherKeys := preflightOthers(ownRepo, ownRoot, repos, aliasesMap, resolveRoot)
	forgeHosts := make([]string, 0, len(hostSet))
	for h := range hostSet {
		forgeHosts = append(forgeHosts, h)
	}
	sort.Strings(forgeHosts)

	return PreflightOptions{
		OwnDisplayName:    ownRepo.DisplayName,
		OtherDisplayNames: otherNames,
		MachineNames:      machineNames,
		ForgeHosts:        forgeHosts,
		OtherKeys:         otherKeys,
	}
}

// -- Pre-flight anti-leak check ----------------------------------------------

var (
	agentHandleRe = regexp.MustCompile(`[a-z][a-z0-9._-]{1,62}@[a-z0-9][a-z0-9._-]{1,62}`)

	ipv4Re = regexp.MustCompile(`\d{1,3}(?:\.\d{1,3}){3}`)

	localhostRe = regexp.MustCompile(`(?i)\blocalhost\b`)
	wordPortRe  = regexp.MustCompile(`(?i)\b(ports?\s+\d{2,5}(?:\s*[-–]\s*\d{2,5})?)\b`)

	colonPortRe = regexp.MustCompile(`:([1-9]\d{1,4})\b`)

	tildePathRe   = regexp.MustCompile(`~/[^\s,;)'"]+`)
	absUnixPathRe = regexp.MustCompile(`/(?:home|etc|var|opt|mnt|srv|usr|tmp|root|Users)(?:/[^\s,;)'"]*)?`)
	winPathRe     = regexp.MustCompile(`[A-Za-z]:\\[^\s,;)'"]+`)
	urlRe         = regexp.MustCompile(`(?i)\bhttps?://[^\s)>,;'"]+`)
	domainRe      = regexp.MustCompile(`(?i)[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)*\.(?:org|com|net|io|fr|dev|app|local|lan|internal|cloud|ai|co|eu|uk|de|ch|ca|gg|xyz|tech|info|me|biz)`)
)

func isASCIIWord(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_'
}

func isIdentDotDash(b byte) bool {
	return isASCIIWord(b) || b == '.' || b == '-'
}

func isIdentSlashDash(b byte) bool {
	return isASCIIWord(b) || b == '/' || b == '-'
}

func isValidIPv4(s string) bool {
	parts := strings.Split(s, ".")
	if len(parts) != 4 {
		return false
	}
	for _, p := range parts {
		v, err := strconv.Atoi(p)
		if err != nil || v < 0 || v > 255 {
			return false
		}
	}
	return true
}

func isValidPort(s string) bool {
	v, err := strconv.Atoi(s)
	return err == nil && v >= 1 && v <= 65535
}

func isAllLower(s string) bool {
	hasLetter := false
	for _, r := range s {
		if unicode.IsUpper(r) {
			return false
		}
		if unicode.IsLower(r) {
			hasLetter = true
		}
	}
	return hasLetter
}

// DisplayedMachineTokens derives the case-sensitive tokens checked for machine names.
func DisplayedMachineTokens(machineNames []string) []string {
	set := make(map[string]struct{})
	for _, raw := range machineNames {
		name := strings.TrimSpace(raw)
		if name == "" || strings.EqualFold(name, "operator") || strings.EqualFold(name, "operateur") {
			continue
		}
		if isAllLower(name) {
			if strings.Contains(name, "-") || strings.ContainsAny(name, "0123456789") {
				set[name] = struct{}{}
			}
			runes := []rune(name)
			runes[0] = unicode.ToUpper(runes[0])
			set[string(runes)] = struct{}{}
		} else {
			set[name] = struct{}{}
		}
	}
	out := make([]string, 0, len(set))
	for tok := range set {
		out = append(out, tok)
	}
	sort.Slice(out, func(i, j int) bool {
		if len(out[i]) != len(out[j]) {
			return len(out[i]) > len(out[j])
		}
		return out[i] < out[j]
	})
	return out
}

func stripOwnNames(text, ownDisplayName string) string {
	own := strings.TrimSpace(ownDisplayName)
	if own == "" {
		return text
	}
	cands := []string{own}
	if idx := strings.LastIndex(own, "/"); idx >= 0 {
		base := strings.TrimSpace(own[idx+1:])
		if base != "" && !strings.EqualFold(base, own) {
			cands = append(cands, base)
		}
	}
	sort.Slice(cands, func(i, j int) bool { return len(cands[i]) > len(cands[j]) })
	out := text
	for _, cand := range cands {
		out = replaceBoundedCI(out, cand, isIdentSlashDash)
	}
	return out
}

func replaceBoundedCI(text, needle string, isBoundaryChar func(byte) bool) string {
	if needle == "" {
		return text
	}
	lowerText := strings.ToLower(text)
	lowerNeedle := strings.ToLower(needle)
	nLen := len(lowerNeedle)
	var b strings.Builder
	i := 0
	for i < len(text) {
		idx := strings.Index(lowerText[i:], lowerNeedle)
		if idx < 0 {
			b.WriteString(text[i:])
			break
		}
		start := i + idx
		end := start + nLen
		prevOK := start == 0 || !isBoundaryChar(text[start-1])
		nextOK := end == len(text) || !isBoundaryChar(text[end])
		if prevOK && nextOK {
			b.WriteString(text[i:start])
			b.WriteByte(' ')
			i = end
		} else {
			b.WriteString(text[i : start+1])
			i = start + 1
		}
	}
	return b.String()
}

func findBounded(text, needle string, caseInsensitive bool, isBoundaryChar func(byte) bool) (string, bool) {
	if needle == "" {
		return "", false
	}
	hay := text
	sub := needle
	if caseInsensitive {
		hay = strings.ToLower(text)
		sub = strings.ToLower(needle)
	}
	nLen := len(sub)
	offset := 0
	for offset <= len(hay)-nLen {
		idx := strings.Index(hay[offset:], sub)
		if idx < 0 {
			return "", false
		}
		start := offset + idx
		end := start + nLen
		prevOK := start == 0 || !isBoundaryChar(text[start-1])
		nextOK := end == len(text) || !isBoundaryChar(text[end])
		if prevOK && nextOK {
			return text[start:end], true
		}
		offset = start + 1
	}
	return "", false
}

// CheckSheetPreflight runs the deterministic anti-leak check on the showable part of a sheet.
// preflightScan holds the deduplicated issue sink of one field scan.
type preflightScan struct {
	field  string
	seen   map[string]struct{}
	issues *[]PreflightIssue
}

// add records an issue once per (kind, matched) pair of the field.
func (p preflightScan) add(kind, matched, msg, suggestion string) {
	sig := kind + "\x00" + strings.ToLower(matched)
	if _, ok := p.seen[sig]; ok {
		return
	}
	p.seen[sig] = struct{}{}
	*p.issues = append(*p.issues, PreflightIssue{
		Field:      p.field,
		Kind:       kind,
		Matched:    matched,
		Message:    msg,
		Suggestion: suggestion,
	})
}

// preflightFieldTexts lists the showable text fields of a sheet with their names.
func preflightFieldTexts(sheet ShowableSheet) []struct{ name, text string } {
	entries := []struct{ name, text string }{
		{"title", sheet.Title},
		{"mission", sheet.Mission},
		{"purpose", sheet.Purpose},
		{"responsibilities", sheet.Responsibilities},
	}
	for i, item := range sheet.WhatToAsk {
		entries = append(entries, struct{ name, text string }{fmt.Sprintf("what_to_ask[%d]", i), item})
	}
	for i, item := range sheet.OutOfScope {
		entries = append(entries, struct{ name, text string }{fmt.Sprintf("out_of_scope[%d]", i), item})
	}
	return entries
}

// preflightOtherNames returns the other repositories' display names, longest
// first, excluding the owner's own name.
func preflightOtherNames(opts PreflightOptions, ownLower string) []string {
	otherNameSet := make(map[string]struct{})
	for _, n := range opts.OtherDisplayNames {
		clean := strings.TrimSpace(n)
		if clean != "" && strings.ToLower(clean) != ownLower {
			otherNameSet[clean] = struct{}{}
		}
	}
	otherNames := make([]string, 0, len(otherNameSet))
	for n := range otherNameSet {
		otherNames = append(otherNames, n)
	}
	sort.Slice(otherNames, func(i, j int) bool {
		if len(otherNames[i]) != len(otherNames[j]) {
			return len(otherNames[i]) > len(otherNames[j])
		}
		return otherNames[i] < otherNames[j]
	})
	return otherNames
}

// preflightSortedHosts returns the normalized forge hosts, longest first.
func preflightSortedHosts(opts PreflightOptions) []string {
	hostSet := make(map[string]struct{})
	for _, h := range opts.ForgeHosts {
		if nh := NormalizeForgeHost(h); nh != "" {
			hostSet[nh] = struct{}{}
		}
	}
	hosts := make([]string, 0, len(hostSet))
	for h := range hostSet {
		hosts = append(hosts, h)
	}
	sort.Slice(hosts, func(i, j int) bool { return len(hosts[i]) > len(hosts[j]) })
	return hosts
}

// preflightSortedKeys returns the other repositories' keys, longest first.
func preflightSortedKeys(opts PreflightOptions) []string {
	keySet := make(map[string]struct{})
	for _, k := range opts.OtherKeys {
		if ck := strings.ToLower(strings.TrimSpace(k)); ck != "" {
			keySet[ck] = struct{}{}
		}
	}
	keys := make([]string, 0, len(keySet))
	for k := range keySet {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return len(keys[i]) > len(keys[j]) })
	return keys
}

func CheckSheetPreflight(sheet ShowableSheet, opts PreflightOptions) []PreflightIssue {
	var issues []PreflightIssue
	ownLower := strings.ToLower(strings.TrimSpace(opts.OwnDisplayName))
	otherNames := preflightOtherNames(opts, ownLower)
	machineTokens := DisplayedMachineTokens(opts.MachineNames)
	hosts := preflightSortedHosts(opts)
	keys := preflightSortedKeys(opts)

	for _, entry := range preflightFieldTexts(sheet) {
		text := strings.TrimSpace(entry.text)
		if text == "" {
			continue
		}
		scan := preflightScan{field: entry.name, seen: make(map[string]struct{}), issues: &issues}
		scanAgentHandles(text, scan)
		scanOtherRepositories(text, otherNames, scan)
		scanRepositoryKeysAndHosts(text, keys, hosts, scan)
		scanMachineNames(text, machineTokens, opts.OwnDisplayName, scan)
		scanAddressesAndPorts(text, scan)
		scanPathsAndDomains(text, scan)
	}

	return issues
}

// ValidateSheetFields enforces length and format bounds on a sheet write payload.
func ValidateSheetFields(sheet ShowableSheet, refs []ReferenceEntry, projectKey *string, reason string, allowEmptyTitle bool) *Refusal {
	var problems []apiv3.FieldProblem
	title := strings.TrimSpace(sheet.Title)
	mission := strings.TrimSpace(sheet.Mission)

	if !allowEmptyTitle && title == "" {
		problems = append(problems, apiv3.FieldProblem{Name: "title", Problem: "title is required"})
	} else if len(title) > ProjectTitleMax {
		problems = append(problems, apiv3.FieldProblem{Name: "title", Problem: fmt.Sprintf("at most %d characters", ProjectTitleMax)})
	}
	if mission == "" {
		problems = append(problems, apiv3.FieldProblem{Name: "mission", Problem: "mission is required"})
	} else if strings.ContainsAny(mission, "\r\n") {
		problems = append(problems, apiv3.FieldProblem{Name: "mission", Problem: "mission must be a single line"})
	} else if len(mission) > ProjectMissionMax {
		problems = append(problems, apiv3.FieldProblem{Name: "mission", Problem: fmt.Sprintf("at most %d characters", ProjectMissionMax)})
	}
	if len(sheet.Purpose) > ProjectTextMax {
		problems = append(problems, apiv3.FieldProblem{Name: "purpose", Problem: fmt.Sprintf("at most %d characters", ProjectTextMax)})
	}
	if len(sheet.Responsibilities) > ProjectTextMax {
		problems = append(problems, apiv3.FieldProblem{Name: "responsibilities", Problem: fmt.Sprintf("at most %d characters", ProjectTextMax)})
	}
	status := strings.TrimSpace(sheet.Status)
	if status == "" {
		status = "active"
	}
	if status != "active" && status != "archived" {
		problems = append(problems, apiv3.FieldProblem{Name: "status", Problem: "must be active or archived"})
	}
	checkList := func(name string, items []string) {
		if len(items) > ProjectItemsMax {
			problems = append(problems, apiv3.FieldProblem{Name: name, Problem: fmt.Sprintf("at most %d items", ProjectItemsMax)})
		}
		for i, item := range items {
			if len(item) > ProjectItemMax {
				problems = append(problems, apiv3.FieldProblem{Name: fmt.Sprintf("%s[%d]", name, i), Problem: fmt.Sprintf("at most %d characters", ProjectItemMax)})
			}
		}
	}
	checkList("what_to_ask", sheet.WhatToAsk)
	checkList("out_of_scope", sheet.OutOfScope)
	if len(refs) > ProjectRefsMax {
		problems = append(problems, apiv3.FieldProblem{Name: "references", Problem: fmt.Sprintf("at most %d references", ProjectRefsMax)})
	}
	if projectKey != nil && len(*projectKey) > ProjectKeyMax {
		problems = append(problems, apiv3.FieldProblem{Name: "project_key", Problem: fmt.Sprintf("at most %d characters", ProjectKeyMax)})
	}
	if len(reason) > ProjectReasonMax {
		problems = append(problems, apiv3.FieldProblem{Name: "reason", Problem: fmt.Sprintf("at most %d characters", ProjectReasonMax)})
	}
	if len(problems) > 0 {
		return InvalidInput(
			apiv3.CodeInvalidField,
			"One or more sheet fields are invalid.",
			"Fix the invalid sheet fields and retry.",
			problems...,
		)
	}
	return nil
}
