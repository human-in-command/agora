package domain

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// Welcome repository building, staleness and gap/stale filtering.

// FilterWelcomeGaps normalizes and filters installation gaps for a session's birth kind.
func FilterWelcomeGaps(raw []WelcomeGapItem, birthKind string) []WelcomeGapItem {
	launched := birthKind == "launched" || birthKind == "successor"
	out := make([]WelcomeGapItem, 0, len(raw))
	for _, g := range raw {
		when := strings.TrimSpace(strings.ToLower(g.When))
		switch when {
		case "toujours":
			when = "always"
		case "lancee":
			when = "launched"
		}
		if when != "always" && when != "launched" {
			continue
		}
		instr := strings.TrimSpace(g.Instruction)
		read := strings.TrimSpace(g.Reading)
		if instr == "" || read == "" || len([]rune(instr)) > WelcomeGapFieldMax || len([]rune(read)) > WelcomeGapFieldMax {
			continue
		}
		if len(out) >= WelcomeGapsMax {
			break
		}
		if when == "always" || launched {
			out = append(out, WelcomeGapItem{
				Instruction: instr,
				Reading:     read,
				When:        when,
			})
		}
	}
	return out
}

func normWelcomePath(p string) string {
	return strings.TrimRight(strings.ReplaceAll(p, "\\", "/"), "/")
}

func welcomePathUnder(path, dir string) bool {
	if path == "" || dir == "" {
		return false
	}
	c := normWelcomePath(path)
	d := normWelcomePath(dir)
	return d != "" && (c == d || strings.HasPrefix(c, d+"/"))
}

// FilterWelcomeStale normalizes and filters installation stale files for a session folder.
func FilterWelcomeStale(raw []WelcomeStaleItem, folder string) []WelcomeStaleItem {
	seen := make(map[string]struct{}, len(raw))
	normalized := make([]WelcomeStaleItem, 0, len(raw))
	for _, item := range raw {
		kept, ok := normalizeWelcomeStaleItem(item, seen)
		if !ok {
			continue
		}
		normalized = append(normalized, kept)
		if len(normalized) >= WelcomeStaleMax {
			break
		}
	}
	return filterWelcomeStaleByFolder(normalized, folder)
}

// normalizeWelcomeStaleItem validates and bounds one stale entry, recording its
// path in the dedup set; ok is false when the entry is dropped.
func normalizeWelcomeStaleItem(item WelcomeStaleItem, seen map[string]struct{}) (WelcomeStaleItem, bool) {
	if item.Kind != "skill" && item.Kind != "guide" {
		return WelcomeStaleItem{}, false
	}
	if item.Path == "" || len([]rune(item.Path)) > WelcomeStalePathMax {
		return WelcomeStaleItem{}, false
	}
	if _, dup := seen[item.Path]; dup {
		return WelcomeStaleItem{}, false
	}
	seen[item.Path] = struct{}{}
	lines := make([]int, 0, len(item.Lines))
	for _, ln := range item.Lines {
		if ln > 0 {
			lines = append(lines, ln)
			if len(lines) >= WelcomeStaleLines {
				break
			}
		}
	}
	reasons := make([]string, 0, len(item.Reasons))
	for _, r := range item.Reasons {
		if r != "" && len([]rune(r)) <= WelcomeStaleReasonM {
			reasons = append(reasons, r)
			if len(reasons) >= WelcomeStaleReasons {
				break
			}
		}
	}
	repo := item.Repository
	if len([]rune(repo)) > WelcomeStalePathMax {
		repo = ""
	}
	return WelcomeStaleItem{
		Kind:       item.Kind,
		Path:       item.Path,
		Repository: repo,
		Lines:      lines,
		Reasons:    reasons,
	}, true
}

// filterWelcomeStaleByFolder keeps skills as-is and guides only when they live
// under the session folder's repository or parent directory.
func filterWelcomeStaleByFolder(normalized []WelcomeStaleItem, folder string) []WelcomeStaleItem {
	out := make([]WelcomeStaleItem, 0, len(normalized))
	for _, p := range normalized {
		if p.Kind == "skill" {
			out = append(out, p)
			continue
		}
		normP := normWelcomePath(p.Path)
		parent := ""
		if idx := strings.LastIndex(normP, "/"); idx >= 0 {
			parent = normP[:idx]
		}
		if welcomePathUnder(folder, p.Repository) || welcomePathUnder(folder, parent) {
			out = append(out, p)
		}
	}
	return out
}

// WelcomeRepoInput carries the raw repository state used to build a WelcomeRepository block.
type WelcomeRepoInput struct {
	ID              int64
	DisplayName     string
	Status          string
	CurrentVersion  int
	Title           string
	Mission         string
	PreflightIssues []string
	ModifiedAt      *time.Time
	VerifiedAt      *time.Time
	Mark            string
	MarkReason      string
	MarkAt          *time.Time
	MarkBy          string
	Drifts          []WelcomeRepoDriftInput
	SessionMachine  int64
}

// WelcomeRepoDriftInput represents an open machine drift on a repository.
type WelcomeRepoDriftInput struct {
	ID         int64
	MachineID  int64
	Summary    string
	DetectedAt time.Time
}

// welcomeLeadDrift orders the repository's drifts (session machine first, then
// recency) and returns the lead drift with its bounded summary.
func welcomeLeadDrift(in *WelcomeRepoInput) (*WelcomeRepoDriftInput, string) {
	if len(in.Drifts) == 0 {
		return nil, ""
	}
	ordered := make([]WelcomeRepoDriftInput, len(in.Drifts))
	copy(ordered, in.Drifts)
	sort.Slice(ordered, func(i, j int) bool {
		pi := 1
		if in.SessionMachine > 0 && ordered[i].MachineID == in.SessionMachine {
			pi = 0
		}
		pj := 1
		if in.SessionMachine > 0 && ordered[j].MachineID == in.SessionMachine {
			pj = 0
		}
		if pi != pj {
			return pi < pj
		}
		if !ordered[i].DetectedAt.Equal(ordered[j].DetectedAt) {
			return ordered[i].DetectedAt.Before(ordered[j].DetectedAt)
		}
		return ordered[i].ID < ordered[j].ID
	})
	lead := ordered[0]
	driftSummary := strings.TrimSpace(lead.Summary)
	if len(ordered) > 1 && driftSummary != "" {
		driftSummary = fmt.Sprintf("%s (+%d more)", driftSummary, len(ordered)-1)
	}
	return &lead, driftSummary
}

// welcomeRepoQuestion builds the prioritized repository question: missing
// sheet, machine drift, review mark, dispute or staleness.
func welcomeRepoQuestion(in *WelcomeRepoInput, displayName, title string, commandAccess bool, leadDrift *WelcomeRepoDriftInput, driftSummary string, stale bool) *WelcomeRepoQuestion {
	switch {
	case in.CurrentVersion <= 0:
		var text string
		if commandAccess {
			text = fmt.Sprintf(`What is this project for? Describe it with `+"`"+`odea projects describe %s --title "..." --mission "..."`+"`"+`.`, displayName)
		} else {
			text = fmt.Sprintf("What is this project for? Write its first sheet via PUT /api/v3/projects/%d/sheet.", in.ID)
		}
		return &WelcomeRepoQuestion{Kind: "missing_sheet", Text: text}
	case leadDrift != nil && driftSummary != "":
		sincePart := ""
		if !leadDrift.DetectedAt.IsZero() {
			sincePart = ", since " + leadDrift.DetectedAt.UTC().Format("2006-01-02")
		}
		var text string
		if commandAccess {
			text = fmt.Sprintf("%s%s: does the sheet say what others can ask you about this? Update with `odea projects edit %s` or confirm with `odea projects verify %s`.",
				driftSummary, sincePart, displayName, displayName)
		} else {
			text = fmt.Sprintf("%s%s: does the sheet say what others can ask you about this? Update PUT /api/v3/projects/%d/sheet or verify POST /api/v3/projects/%d/verify.",
				driftSummary, sincePart, in.ID, in.ID)
		}
		return &WelcomeRepoQuestion{Kind: "machine_drift", Text: text}
	case in.Mark == "to_review":
		detail := welcomeReviewDetail(in.PreflightIssues, title, in.MarkReason)
		detailPart := ""
		if detail != "" {
			detailPart = " (" + detail + ")"
		}
		var text string
		if commandAccess {
			text = fmt.Sprintf("Your sheet is marked to review%s: reformulate it so it can be shared outside your universe (`odea projects show %s`, then `odea projects edit %s ...`).",
				detailPart, displayName, displayName)
		} else {
			text = fmt.Sprintf("Your sheet is marked to review%s: reformulate it via PUT /api/v3/projects/%d/sheet so it can be shared outside your universe.",
				detailPart, in.ID)
		}
		return &WelcomeRepoQuestion{Kind: "to_review", Text: text}
	case in.Mark == "disputed":
		reasonPart := welcomeDisputeReasonPart(in)
		var text string
		if commandAccess {
			text = fmt.Sprintf("A dispute is pending on this sheet%s: review it (`odea projects show %s`) and update with `odea projects edit %s`.",
				reasonPart, displayName, displayName)
		} else {
			text = fmt.Sprintf("A dispute is pending on this sheet%s: review GET /api/v3/projects/%d and update PUT /api/v3/projects/%d/sheet.",
				reasonPart, in.ID, in.ID)
		}
		return &WelcomeRepoQuestion{Kind: "disputed", Text: text}
	case stale:
		var text string
		if commandAccess {
			text = fmt.Sprintf("Sheet has not been modified or verified in over %d days: still accurate? Confirm with `odea projects verify %s` or update with `odea projects edit %s`.",
				WelcomeRepoStaleDays, displayName, displayName)
		} else {
			text = fmt.Sprintf("Sheet has not been modified or verified in over %d days: still accurate? Confirm with POST /api/v3/projects/%d/verify or update PUT /api/v3/projects/%d/sheet.",
				WelcomeRepoStaleDays, in.ID, in.ID)
		}
		return &WelcomeRepoQuestion{Kind: "stale", Text: text}
	}
	return nil
}

// welcomeDisputeReasonPart renders the bounded "(by whom, when: reason)" suffix
// of a dispute question.
func welcomeDisputeReasonPart(in *WelcomeRepoInput) string {
	reasonClean := strings.Join(strings.Fields(in.MarkReason), " ")
	markBy := strings.TrimSpace(in.MarkBy)
	markDate := ""
	if in.MarkAt != nil {
		markDate = in.MarkAt.UTC().Format("2006-01-02")
	}
	var whoParts []string
	if markBy != "" {
		whoParts = append(whoParts, "by "+markBy)
	}
	if markDate != "" {
		whoParts = append(whoParts, markDate)
	}
	whoWhen := strings.Join(whoParts, ", ")
	if reasonClean != "" {
		shortReason := reasonClean
		if r := []rune(shortReason); len(r) > 140 {
			shortReason = string(r[:137]) + "…"
		}
		if whoWhen != "" {
			return fmt.Sprintf(" (%s: %s)", whoWhen, shortReason)
		}
		return fmt.Sprintf(" (%s)", shortReason)
	}
	if whoWhen != "" {
		return fmt.Sprintf(" (%s)", whoWhen)
	}
	return ""
}

// BuildWelcomeRepository builds the compact "Your repository" block with up to one
// highest-priority actionable question across the 5 priority tiers:
// 1. missing_sheet, 2. machine_drift, 3. to_review, 4. disputed, 5. stale.
func BuildWelcomeRepository(in *WelcomeRepoInput, isLiaison bool, now time.Time, commandAccess bool) *WelcomeRepository {
	if isLiaison || in == nil {
		return nil
	}
	displayName := strings.TrimSpace(in.DisplayName)
	status := strings.TrimSpace(in.Status)
	if status == "" {
		status = "active"
	}
	title := strings.TrimSpace(in.Title)
	mission := strings.TrimSpace(in.Mission)

	var modDate, verDate *string
	if in.ModifiedAt != nil {
		s := in.ModifiedAt.UTC().Format("2006-01-02")
		modDate = &s
	}
	if in.VerifiedAt != nil {
		s := in.VerifiedAt.UTC().Format("2006-01-02")
		verDate = &s
	}

	stale := welcomeRepoIsStale(in.ModifiedAt, in.VerifiedAt, now, in.CurrentVersion)

	leadDrift, driftSummary := welcomeLeadDrift(in)

	var question *WelcomeRepoQuestion
	if status != "archived" {
		question = welcomeRepoQuestion(in, displayName, title, commandAccess, leadDrift, driftSummary, stale)
	}

	var markPtr, markReasonPtr, markByPtr *string
	if in.Mark != "" {
		m := in.Mark
		markPtr = &m
	}
	if in.MarkReason != "" {
		mr := in.MarkReason
		markReasonPtr = &mr
	}
	if in.MarkBy != "" {
		mb := in.MarkBy
		markByPtr = &mb
	}

	return &WelcomeRepository{
		RepositoryID:   in.ID,
		DisplayName:    displayName,
		Title:          title,
		Mission:        mission,
		Status:         status,
		CurrentVersion: in.CurrentVersion,
		ModifiedAt:     in.ModifiedAt,
		ModifiedDate:   modDate,
		VerifiedAt:     in.VerifiedAt,
		VerifiedDate:   verDate,
		Mark:           markPtr,
		MarkReason:     markReasonPtr,
		MarkAt:         in.MarkAt,
		MarkBy:         markByPtr,
		Stale:          stale,
		Question:       question,
	}
}

func welcomeRepoIsStale(modifiedAt, verifiedAt *time.Time, now time.Time, currentVersion int) bool {
	if currentVersion <= 0 {
		return false
	}
	var latest time.Time
	if modifiedAt != nil && modifiedAt.After(latest) {
		latest = *modifiedAt
	}
	if verifiedAt != nil && verifiedAt.After(latest) {
		latest = *verifiedAt
	}
	if latest.IsZero() {
		return false
	}
	return now.Sub(latest) >= time.Duration(WelcomeRepoStaleDays)*24*time.Hour
}

func welcomeReviewDetail(issues []string, title, markReason string) string {
	var parts []string
	for _, iss := range issues {
		if s := strings.TrimSpace(iss); s != "" {
			parts = append(parts, s)
			if len(parts) >= 2 {
				break
			}
		}
	}
	if len(parts) > 0 {
		return strings.Join(parts, "; ")
	}
	if s := strings.TrimSpace(markReason); s != "" {
		if r := []rune(s); len(r) > 100 {
			return string(r[:99]) + "…"
		}
		return s
	}
	if title == "" {
		return "missing title"
	}
	return ""
}

// WelcomeGoalShortDate formats a goal review timestamp as DD/MM in the instance time zone.
func WelcomeGoalShortDate(reviewedAt *time.Time, loc *time.Location) *string {
	if reviewedAt == nil || reviewedAt.IsZero() {
		return nil
	}
	s := reviewedAt.In(LocationOrUTC(loc)).Format("02/01")
	return &s
}

// WelcomeAgo formats an elapsed duration in the same compact English style as Python `_ago`.
func WelcomeAgo(createdAt, now time.Time) string {
	s := int(now.Sub(createdAt).Seconds())
	if s < 0 {
		s = 0
	}
	if s < 90 {
		return "less than 2 min ago"
	}
	if s < 3600 {
		return fmt.Sprintf("%d min ago", s/60)
	}
	if s < 48*3600 {
		return fmt.Sprintf("%d h ago", s/3600)
	}
	return fmt.Sprintf("%d d ago", s/86400)
}
