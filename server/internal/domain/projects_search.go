package domain

import (
	"math"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Project activity computation and repository search ranking.

// ComputeProjectActivity computes the activity score for a repository from recent sessions and threads.
func ComputeProjectActivity(rows []AgentActivityRow, threads []ProjectThreadActivity, now time.Time) ProjectActivity {
	nowUTC := now.UTC()
	cutoff := nowUTC.Add(-time.Duration(ProjectActiveWindowDays) * 24 * time.Hour)

	liveSessions := 0
	recentSessions := 0
	var lastAt *time.Time
	consider := func(t time.Time) {
		u := t.UTC()
		if lastAt == nil || u.After(*lastAt) {
			lastAt = &u
		}
	}

	for _, row := range rows {
		if row.OpenSessionCount > 0 {
			liveSessions += row.OpenSessionCount
			if !row.LastSeenAt.IsZero() {
				consider(row.LastSeenAt)
			}
		}
		if !row.LastSeenAt.IsZero() && !row.LastSeenAt.Before(cutoff) && row.SessionCount > 0 {
			recentSessions += row.SessionCount
			consider(row.LastSeenAt)
		}
	}

	openThreads := make(map[int64]struct{})
	recentThreads := make(map[int64]struct{})
	for _, th := range threads {
		if th.ThreadID <= 0 {
			continue
		}
		if th.State == "open" {
			openThreads[th.ThreadID] = struct{}{}
		}
		if !th.LastActivityAt.IsZero() && !th.LastActivityAt.Before(cutoff) {
			recentThreads[th.ThreadID] = struct{}{}
			consider(th.LastActivityAt)
		}
	}

	score := liveSessions*15 + recentSessions*3 + len(openThreads)*5 + len(recentThreads)*2
	if score > 0 && lastAt != nil {
		age := nowUTC.Sub(*lastAt)
		if age <= 24*time.Hour {
			score += 10
		} else if age <= 7*24*time.Hour {
			score += 5
		}
	}

	return ProjectActivity{
		Score:          score,
		LiveSessions:   liveSessions,
		RecentSessions: recentSessions,
		OpenThreads:    len(openThreads),
		RecentThreads:  len(recentThreads),
		LastActivityAt: lastAt,
	}
}

// ActivityBoost returns a bounded sublinear boost (0..6) so active projects win ties
// without overriding stronger semantic matches.
func ActivityBoost(score int) int {
	if score <= 0 {
		return 0
	}
	b := int(math.Log2(float64(score + 1)))
	if b > 6 {
		return 6
	}
	return b
}

// AgentMatchesRepository reports whether an agent's session CWDs (when known) or fallback
// agent repo slug match a repository. When session CWDs are present, the shared agent repo
// is ignored so multiple sessions of the same tool in different projects never cross-match.
func AgentMatchesRepository(agentRepo string, sessionCWDs []string, displayName string, presencePaths []string) bool {
	normPaths := make([]string, 0, len(presencePaths))
	for _, p := range presencePaths {
		if np := strings.ToLower(normalizeFSPath(p)); np != "" {
			normPaths = append(normPaths, np)
		}
	}
	targetSlug := NormalizeRepoSlug(displayName)
	hasRealCWD := false
	for _, cwd := range sessionCWDs {
		nc := strings.ToLower(normalizeFSPath(cwd))
		if nc == "" {
			continue
		}
		hasRealCWD = true
		for _, np := range normPaths {
			if nc == np || strings.HasPrefix(nc, np+"/") {
				return true
			}
		}
		if len(normPaths) == 0 && targetSlug != "" && NormalizeRepoSlug(SessionRepoName(cwd, "")) == targetSlug {
			return true
		}
	}
	if hasRealCWD {
		return false
	}
	return targetSlug != "" && NormalizeRepoSlug(agentRepo) == targetSlug
}

var (
	searchTokenRe      = regexp.MustCompile(`[a-z0-9][a-z0-9._-]*`)
	urbanisationHintRe = regexp.MustCompile(`(?i)(?:\bport\b|^\d{2,5}$|\.(?:service|timer|socket|org|com|net|lan|local)\b)`)
)

func foldSearchText(text string) string {
	var b strings.Builder
	b.Grow(len(text))
	for _, r := range strings.ToLower(text) {
		switch r {
		case 'à', 'á', 'â', 'ã', 'ä', 'å':
			b.WriteByte('a')
		case 'ç':
			b.WriteByte('c')
		case 'è', 'é', 'ê', 'ë':
			b.WriteByte('e')
		case 'ì', 'í', 'î', 'ï':
			b.WriteByte('i')
		case 'ñ':
			b.WriteByte('n')
		case 'ò', 'ó', 'ô', 'õ', 'ö':
			b.WriteByte('o')
		case 'ù', 'ú', 'û', 'ü':
			b.WriteByte('u')
		case 'ý', 'ÿ':
			b.WriteByte('y')
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func searchTokens(text string) []string {
	raw := searchTokenRe.FindAllString(foldSearchText(text), -1)
	out := make([]string, 0, len(raw))
	for _, t := range raw {
		if len(t) >= 2 {
			out = append(out, t)
		}
	}
	return out
}

func scoreText(text, phrase string, words []string, weight int) int {
	folded := foldSearchText(text)
	if folded == "" {
		return 0
	}
	score := 0
	if phrase != "" && strings.Contains(folded, phrase) {
		score += weight * 3
	}
	for _, w := range words {
		if strings.Contains(folded, w) {
			score += weight
		}
	}
	return score
}

func exactMatchBonus(phrase, displayName, title, projectKey string) int {
	if phrase == "" {
		return 0
	}
	dn := foldSearchText(displayName)
	base := dn
	if idx := strings.LastIndex(dn, "/"); idx >= 0 {
		base = dn[idx+1:]
	}
	if phrase == dn || phrase == base || phrase == foldSearchText(title) || (projectKey != "" && phrase == foldSearchText(projectKey)) {
		return 15
	}
	return 0
}

// ScoreRepositoryQuery returns a positive relevance score when all query tokens match the repository.
func ScoreRepositoryQuery(displayName string, sheet *RepositorySheetVersion, query string) int {
	q := strings.TrimSpace(query)
	phrase := foldSearchText(q)
	words := searchTokens(q)
	if len(words) == 0 {
		return 1
	}
	var title, mission, purpose, responsibilities, projectKey string
	var whatToAsk []string
	if sheet != nil {
		title = sheet.Title
		mission = sheet.Mission
		purpose = sheet.Purpose
		responsibilities = sheet.Responsibilities
		if sheet.ProjectKey != nil {
			projectKey = *sheet.ProjectKey
		}
		whatToAsk = sheet.WhatToAsk
	}
	haystack := foldSearchText(strings.Join([]string{
		displayName, title, mission, purpose, responsibilities, projectKey, strings.Join(whatToAsk, " "),
	}, " "))
	for _, tok := range words {
		if !strings.Contains(haystack, tok) {
			return 0
		}
	}
	total := exactMatchBonus(phrase, displayName, title, projectKey) +
		scoreText(title, phrase, words, 5) +
		scoreText(displayName, phrase, words, 4) +
		scoreText(mission, phrase, words, 4) +
		scoreText(projectKey, phrase, words, 4) +
		scoreText(purpose, phrase, words, 2) +
		scoreText(responsibilities, phrase, words, 2)
	for _, item := range whatToAsk {
		total += scoreText(item, phrase, words, 3)
	}
	return total
}

// RankWhoHandles ranks active repositories for a topic: handles > referred > out_of_scope,
// with a bounded activity boost so active projects win ties without overriding exact matches.
// refAccumulator carries one repository's indirect score and referring names.
type refAccumulator struct {
	score int
	from  []string
}

// referredAccumulators scores, per target repository, the references whose text
// matches the topic.
func referredAccumulators(entries []RepoSearchEntry, phrase string, words []string) map[int64]*refAccumulator {
	byID := make(map[int64]RepoSearchEntry, len(entries))
	byName := make(map[string]RepoSearchEntry, len(entries))
	for _, e := range entries {
		byID[e.RepositoryID] = e
		byName[strings.ToLower(e.DisplayName)] = e
	}
	referred := make(map[int64]*refAccumulator)
	for _, entry := range entries {
		for _, ref := range entry.References {
			applyReferenceScore(referred, byID, byName, entry, ref, phrase, words)
		}
	}
	return referred
}

// applyReferenceScore folds one matching reference into its target's
// accumulator.
func applyReferenceScore(referred map[int64]*refAccumulator, byID map[int64]RepoSearchEntry, byName map[string]RepoSearchEntry, entry RepoSearchEntry, ref ReferenceEntry, phrase string, words []string) {
	sc := scoreText(ref.Topic+" "+ref.Note, phrase, words, 3)
	if sc <= 0 {
		return
	}
	var target RepoSearchEntry
	found := false
	if ref.TargetRepositoryID != nil {
		target, found = byID[*ref.TargetRepositoryID]
	} else if ref.TargetDisplayName != "" {
		target, found = byName[strings.ToLower(ref.TargetDisplayName)]
	}
	if !found || target.RepositoryID == entry.RepositoryID {
		return
	}
	acc := referred[target.RepositoryID]
	if acc == nil {
		acc = &refAccumulator{}
		referred[target.RepositoryID] = acc
	}
	acc.score += sc
	exists := false
	for _, lbl := range acc.from {
		if lbl == entry.DisplayName {
			exists = true
			break
		}
	}
	if !exists {
		acc.from = append(acc.from, entry.DisplayName)
	}
}

// rankWhoHandlesEntry scores one repository against the topic and builds its
// result; matched is false when nothing fits.
func rankWhoHandlesEntry(entry RepoSearchEntry, acc *refAccumulator, phrase string, words []string) (WhoHandlesResult, bool) {
	direct := scoreText(entry.Title, phrase, words, 5) +
		scoreText(entry.DisplayName, phrase, words, 4) +
		scoreText(entry.Mission, phrase, words, 4) +
		scoreText(entry.Purpose, phrase, words, 2) +
		scoreText(entry.Responsibilities, phrase, words, 2)
	for _, item := range entry.WhatToAsk {
		direct += scoreText(item, phrase, words, 3)
	}
	refScore := 0
	refFrom := []string{}
	if acc != nil {
		refScore = acc.score
		refFrom = append(refFrom, acc.from...)
	}
	oos := 0
	for _, item := range entry.OutOfScope {
		oos += scoreText(item, phrase, words, 2)
	}
	boost := ActivityBoost(entry.ActivityScore)

	var kind string
	var score int
	switch {
	case direct > 0:
		kind = "handles"
		score = direct + exactMatchBonus(phrase, entry.DisplayName, entry.Title, "") + refScore + boost
	case refScore > 0:
		kind = "referred"
		score = refScore + boost
	case oos > 0:
		kind = "out_of_scope"
		score = oos
	default:
		return WhoHandlesResult{}, false
	}
	machines := make([]RepoMachineSummary, len(entry.Machines))
	copy(machines, entry.Machines)
	return WhoHandlesResult{
		RepositoryID:  entry.RepositoryID,
		DisplayName:   entry.DisplayName,
		Title:         entry.Title,
		Mission:       entry.Mission,
		MatchKind:     kind,
		Score:         score,
		ActivityScore: entry.ActivityScore,
		Machines:      machines,
		ReferredBy:    refFrom,
	}, true
}

func RankWhoHandles(entries []RepoSearchEntry, topic string) WhoHandlesResponse {
	query := strings.TrimSpace(topic)
	phrase := foldSearchText(query)
	words := searchTokens(query)
	if phrase == "" {
		return WhoHandlesResponse{Topic: query, Results: []WhoHandlesResult{}}
	}

	referred := referredAccumulators(entries, phrase, words)

	tierOrder := map[string]int{"handles": 0, "referred": 1, "out_of_scope": 2}
	type rankedHit struct {
		tier   int
		result WhoHandlesResult
	}
	var hits []rankedHit

	for _, entry := range entries {
		if entry.Status == "archived" {
			continue
		}
		result, matched := rankWhoHandlesEntry(entry, referred[entry.RepositoryID], phrase, words)
		if !matched {
			continue
		}
		hits = append(hits, rankedHit{tier: tierOrder[result.MatchKind], result: result})
	}

	sort.Slice(hits, func(i, j int) bool {
		if hits[i].tier != hits[j].tier {
			return hits[i].tier < hits[j].tier
		}
		if hits[i].result.Score != hits[j].result.Score {
			return hits[i].result.Score > hits[j].result.Score
		}
		if hits[i].result.ActivityScore != hits[j].result.ActivityScore {
			return hits[i].result.ActivityScore > hits[j].result.ActivityScore
		}
		return strings.ToLower(hits[i].result.DisplayName) < strings.ToLower(hits[j].result.DisplayName)
	})

	results := make([]WhoHandlesResult, 0, len(hits))
	for _, h := range hits {
		results = append(results, h.result)
	}
	var hint *string
	if len(results) == 0 && urbanisationHintRe.MatchString(query) {
		msg := "See the machine urbanisation directory (local MCP)."
		hint = &msg
	}
	return WhoHandlesResponse{
		Topic:   query,
		Results: results,
		Hint:    hint,
	}
}
