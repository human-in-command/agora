package domain

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// Handoff domain bounds and timing constants.
const (
	HandoffBreadcrumbMax          = 200
	HandoffInstructionReserve     = 8000
	HandoffNoteMaxBase            = 200000
	HandoffThreadsMax             = 25
	HandoffInventoryThreadsMax    = 15
	HandoffOutgoingReminderMax    = 3
	HandoffSubjectMax             = 60
	HandoffGoalMax                = 120
	HandoffLastN                  = 3
	HandoffFallbackLastN          = 15
	HandoffLastMax                = 800
	HandoffLastThreadsMax         = 5
	HandoffLaunchedRoleMax        = 30
	HandoffCitedLaunchedMax       = 8
	HandoffAfterReturn            = 30 * time.Minute
	HandoffSoftEndMax             = 5 * time.Minute
	HandoffDefaultDelayMinutes    = 5
	HandoffDefaultReturnDelayMins = 10.0
)

// Continuity headings expected at the top of a handoff note (advisory only).
const (
	HandoffHeadingRoleAndPosture      = "## My role and posture"
	HandoffHeadingWhenIDelegate       = "## When and how I delegate"
	HandoffHeadingDurableInstructions = "## Durable instructions from the human"
)

// HandoffContinuitySections lists the three canonical English continuity
// headings reported when missing on deposit.
var HandoffContinuitySections = []string{
	HandoffHeadingRoleAndPosture,
	HandoffHeadingWhenIDelegate,
	HandoffHeadingDurableInstructions,
}

// handoffContinuitySectionVariants pairs each canonical English heading with
// its accepted French equivalents (accented, ASCII, and curly apostrophe).
var handoffContinuitySectionVariants = [][]string{
	{
		HandoffHeadingRoleAndPosture,
		"Mon rôle et ma posture",
		"Mon role et ma posture",
	},
	{
		HandoffHeadingWhenIDelegate,
		"Quand et comment je délègue",
		"Quand et comment je delegue",
	},
	{
		HandoffHeadingDurableInstructions,
		"Consignes durables de l'humain",
		"Consignes durables de l’humain",
	},
}

// Handoff end modes recorded on completed handoffs.
const (
	HandoffEndTerminated = "terminated"
	HandoffEndClosed     = "closed"
	HandoffEndMarked     = "marked"
)

// Handoff successor return states.
const (
	HandoffReturnReturned = "returned"
	HandoffReturnExpected = "expected"
	HandoffReturnSilent   = "silent"
)

var (
	reHandoffReasoning = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_-]{0,39}$`)
)

// HandoffRequestSummary describes an open request on a handed-over thread.
type HandoffRequestSummary struct {
	ID        int64
	From      string
	State     string
	WaitingOn []string
}

// HandoffWakeupSummary describes an active scheduled wake-up on a thread.
type HandoffWakeupSummary struct {
	Number   int
	NextFire string
	Cadence  string
	Text     string
}

// HandoffDocSummary describes a pinned or active document/deck on a thread.
type HandoffDocSummary struct {
	ID      int64
	Kind    string // "doc", "note", or "deck"
	Title   string
	Version int
}

// HandoffAttachment describes an unarchived file attached to a message or thread,
// rendered verbatim in emergency handoff briefs.
type HandoffAttachment struct {
	ID          int64
	Name        string
	ContentType string
	SizeBytes   int64
	MessageID   *int64
}

// HandoffThreadInventory holds the structured state of an open thread for
// outgoing memory-aid breadcrumbs and successor instructions.
type HandoffThreadInventory struct {
	ID             int64
	Subject        string
	LastActivityAt *time.Time
	ActivityLabel  string
	Goal           string
	GoalStale      bool
	GoalDate       string
	Alone          bool
	// Outside: a guest, a team or another human than the owner reads the thread.
	Outside        bool
	Participants   []string
	RequestsForMe  []HandoffRequestSummary
	RequestsFromMe []HandoffRequestSummary
	Wakeups        []HandoffWakeupSummary
	PinnedDocs     []HandoffDocSummary
	ActiveDocs     []HandoffDocSummary
	Attachments    []HandoffAttachment
}

// HandoffRecentMessage holds a formatted excerpt of a recent thread message.
type HandoffRecentMessage struct {
	ID          int64
	TimeLabel   string
	Author      string
	Text        string
	Attachments []HandoffAttachment
}

// HandoffLaunchedSession describes a live child session spawned by the predecessor lineage.
type HandoffLaunchedSession struct {
	ActionID int64
	Role     string
}

// HandoffChoice captures explicit tool/model/reasoning/level choices made at handoff.
// Pointer fields distinguish omitted (nil) from explicit empty string ("" = tool default).
type HandoffChoice struct {
	Tool      string
	Model     *string
	Reasoning *string
	Level     string
	// Fallback states that Level could not be served; nil when it was.
	Fallback *LevelFallback
}

// HandoffInstructionInput holds all inputs needed to render the successor's initial prompt.
type HandoffInstructionInput struct {
	Requester      string
	OldSession     string
	HandoffNote    string
	OriginalRole   string
	OriginalBrief  string
	EmergencyCause UnavailableCause
	Threads        []HandoffThreadInventory
	Choice         *HandoffChoice
	Launched       []HandoffLaunchedSession
	RecentMessages map[int64][]HandoffRecentMessage
	FallbackCredit bool
}

// HandoffReturnStatus reports whether a completed handoff's successor has posted back.
type HandoffReturnStatus struct {
	State      string     `json:"state"`
	ReturnedAt *time.Time `json:"returned_at,omitempty"`
	Deadline   *time.Time `json:"deadline,omitempty"`
}

func truncateRunes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	r := []rune(s)
	if max == 1 {
		return "…"
	}
	return string(r[:max-1]) + "…"
}

// TruncateBreadcrumbLine bounds a breadcrumb line to HandoffBreadcrumbMax
// runes, ellipsis included, without splitting a multi-byte UTF-8 sequence.
func TruncateBreadcrumbLine(line string) string {
	if utf8.RuneCountInString(line) <= HandoffBreadcrumbMax {
		return line
	}
	return TruncateRunes(line, HandoffBreadcrumbMax-3) + "..."
}

func handoffName(s string, max int) string {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		trimmed = "?"
	}
	return truncateRunes(trimmed, max)
}

func formatHandoffMinutes(m float64) string {
	if m == float64(int(m)) {
		return fmt.Sprintf("%d min", int(m))
	}
	return fmt.Sprintf("%g min", m)
}

func formatTokensK(n int) string {
	if n <= 0 {
		return "?"
	}
	return fmt.Sprintf("%d k", (n+500)/1000)
}

// HandoffLineRequest builds the outgoing breadcrumb line sent to a session
// whose handoff was requested manually, bounded to 200 characters.
func HandoffLineRequest(requester string, delayMin float64) string {
	fixed := fmt.Sprintf(
		": write for yourself after a memory wipe, re-read your latest messages first; "+
			"session sub-agents are lost, wait for them. %s: agora help handoff-note.",
		formatHandoffMinutes(delayMin),
	)
	start := "Handoff requested by "
	budget := HandoffBreadcrumbMax - utf8.RuneCountInString(start) - utf8.RuneCountInString(fixed)
	if budget < 1 {
		budget = 1
	}
	return truncateRunes(start+handoffName(requester, budget)+fixed, HandoffBreadcrumbMax)
}

// HandoffAutoLineRequest builds the outgoing breadcrumb line for an automatic
// context-threshold handoff, bounded to 200 characters.
func HandoffAutoLineRequest(contextUsed, threshold int, delayMin float64) string {
	line := fmt.Sprintf(
		"Auto handoff: your context %s exceeds the %s threshold. "+
			"Write for yourself after a memory wipe, re-read your latest messages, wait for "+
			"sub-agents. Within %s: agora help handoff-note.",
		formatTokensK(contextUsed),
		formatTokensK(threshold),
		formatHandoffMinutes(delayMin),
	)
	return truncateRunes(line, HandoffBreadcrumbMax)
}

// HandoffHibernateLineRequest builds the outgoing breadcrumb line for a warm
// hibernation handoff, bounded to 200 characters.
func HandoffHibernateLineRequest(delayMin float64) string {
	line := fmt.Sprintf(
		"Warm hibernation: idle session above context floor. "+
			"Deposit your handoff note so a fresh session wakes on the next message. "+
			"Within %s: agora help handoff-note.",
		formatHandoffMinutes(delayMin),
	)
	return truncateRunes(line, HandoffBreadcrumbMax)
}

// HandoffLineRelayed builds the final breadcrumb sent to a predecessor session
// that Agora cannot terminate directly.
func HandoffLineRelayed(successor string) string {
	start := "Handoff done: "
	end := " took over your threads and requests. You are handed off: stop, do not write in Agora anymore; close the session."
	budget := HandoffBreadcrumbMax - utf8.RuneCountInString(start) - utf8.RuneCountInString(end)
	if budget < 1 {
		budget = 1
	}
	return truncateRunes(start+handoffName(successor, budget)+end, HandoffBreadcrumbMax)
}

// HandoffLineAbandoned builds the breadcrumb notifying a predecessor that its
// handoff was abandoned and it remains in place.
func HandoffLineAbandoned(reason string) string {
	start := "Handoff abandoned: "
	end := ". You stay in place: continue your work."
	budget := HandoffBreadcrumbMax - utf8.RuneCountInString(start) - utf8.RuneCountInString(end)
	if budget < 1 {
		budget = 1
	}
	return truncateRunes(start+handoffName(reason, budget)+end, HandoffBreadcrumbMax)
}

// HandoffLineLateSuccessor builds the breadcrumb sent to a successor that
// declared itself after its handoff was already abandoned.
func HandoffLineLateSuccessor(oldSession string) string {
	start := "Handoff abandoned before you declared: "
	end := " stays in place, you have nothing to take over: stop."
	budget := HandoffBreadcrumbMax - utf8.RuneCountInString(start) - utf8.RuneCountInString(end)
	if budget < 1 {
		budget = 1
	}
	return truncateRunes(start+handoffName(oldSession, budget)+end, HandoffBreadcrumbMax)
}

// HandoffLineLaunched formats the predecessor's still-alive spawned sessions
// for the successor's prompt header. Returns "" when none are active.
func HandoffLineLaunched(launched []HandoffLaunchedSession) string {
	if len(launched) == 0 {
		return ""
	}
	limit := len(launched)
	if limit > HandoffCitedLaunchedMax {
		limit = HandoffCitedLaunchedMax
	}
	cites := make([]string, 0, limit+1)
	for _, l := range launched[:limit] {
		cite := fmt.Sprintf("#%d", l.ActionID)
		if role := strings.TrimSpace(l.Role); role != "" {
			cite += fmt.Sprintf(` "%s"`, truncateRunes(role, HandoffLaunchedRoleMax))
		}
		cites = append(cites, cite)
	}
	if len(launched) > HandoffCitedLaunchedMax {
		cites = append(cites, fmt.Sprintf("… and %d more", len(launched)-HandoffCitedLaunchedMax))
	}
	return "Its spawned sessions still alive, to keep idle while follow-up is possible " +
		"then terminate once the topic is closed " +
		"(agora terminate --action <n>; agora me lists them): " +
		strings.Join(cites, ", ") + "."
}

func handoffContainsSection(text, section string) bool {
	label := strings.TrimSpace(strings.TrimLeft(section, "#"))
	pattern := `(?im)^#{1,3}\s*(?:\d+\s*[.)—–:-]?\s*)?` + regexp.QuoteMeta(label) + `\b`
	re, err := regexp.Compile(pattern)
	if err != nil {
		return false
	}
	return re.MatchString(text)
}

func handoffContainsAnySection(text string, variants []string) bool {
	for _, v := range variants {
		if handoffContainsSection(text, v) {
			return true
		}
	}
	return false
}

// HandoffMissingSectionCount returns how many of the three required continuity
// headings (accepted in English or French) are missing from handoffNote.
func HandoffMissingSectionCount(handoffNote string) int {
	missing := 0
	for _, variants := range handoffContinuitySectionVariants {
		if !handoffContainsAnySection(handoffNote, variants) {
			missing++
		}
	}
	return missing
}

// HandoffReminderConsignes returns a non-blocking advisory warning when any of
// the three continuity headings (English or French) is missing from the
// deposited handoff note. Returns "" when all three headings are present.
func HandoffReminderConsignes(handoffNote string) string {
	var missing []string
	for _, variants := range handoffContinuitySectionVariants {
		if !handoffContainsAnySection(handoffNote, variants) {
			label := strings.TrimSpace(strings.TrimLeft(variants[0], "#"))
			missing = append(missing, fmt.Sprintf("%q", label))
		}
	}
	if len(missing) == 0 {
		return ""
	}
	if len(missing) == 1 {
		return fmt.Sprintf("Your handoff note is missing section %s: next time, put it at the top (agora help handoff-note).", missing[0])
	}
	return fmt.Sprintf("Your handoff note is missing sections %s: next time, put them at the top (agora help handoff-note).", strings.Join(missing, ", "))
}

// SortHandoffThreads returns a copy of threads sorted from most recently active
// to oldest (LastActivityAt descending, then ID descending). If no thread has
// LastActivityAt set, the received order is preserved.
func SortHandoffThreads(threads []HandoffThreadInventory) []HandoffThreadInventory {
	out := make([]HandoffThreadInventory, len(threads))
	copy(out, threads)
	hasActivity := false
	for _, t := range out {
		if t.LastActivityAt != nil && !t.LastActivityAt.IsZero() {
			hasActivity = true
			break
		}
	}
	if !hasActivity {
		return out
	}
	sort.SliceStable(out, func(i, j int) bool {
		ti, tj := out[i].LastActivityAt, out[j].LastActivityAt
		switch {
		case ti != nil && tj != nil && !ti.Equal(*tj):
			return ti.After(*tj)
		case ti != nil && tj == nil:
			return true
		case ti == nil && tj != nil:
			return false
		default:
			return out[i].ID > out[j].ID
		}
	})
	return out
}

func shortThreadSummary(t HandoffThreadInventory) string {
	var tags []string
	if t.Alone {
		tags = append(tags, "alone")
	}
	if len(t.PinnedDocs) > 0 {
		tags = append(tags, fmt.Sprintf("%d pinned", len(t.PinnedDocs)))
	}
	nReq := len(t.RequestsForMe) + len(t.RequestsFromMe)
	if nReq > 0 {
		tags = append(tags, fmt.Sprintf("%d req.", nReq))
	}
	if len(t.Wakeups) > 0 {
		tags = append(tags, fmt.Sprintf("%d wake.", len(t.Wakeups)))
	}
	info := ""
	if len(tags) > 0 {
		info = " (" + strings.Join(tags, ", ") + ")"
	}
	return fmt.Sprintf(`#%d "%s"%s`, t.ID, handoffName(t.Subject, 28), info)
}

// HandoffMemoryAidLines builds up to 3 breadcrumb lines (each <= 200 characters)
// reminding the outgoing session of its open threads that Agora hands over
// automatically. Returns nil when there are no open threads.
func HandoffMemoryAidLines(threads []HandoffThreadInventory) []string {
	items := SortHandoffThreads(threads)
	if len(items) == 0 {
		return nil
	}
	header := fmt.Sprintf("Threads handed over automatically (%d, no need to list from memory): ", len(items))
	var lines []string
	current := header
	remaining := 0
	for idx, f := range items {
		chunk := shortThreadSummary(f)
		sep := ""
		if current != header {
			sep = ", "
		}
		reserveEnd := 0
		if idx < len(items)-1 {
			reserveEnd = 18
		}
		if utf8.RuneCountInString(current)+utf8.RuneCountInString(sep)+utf8.RuneCountInString(chunk) <= HandoffBreadcrumbMax-reserveEnd {
			current += sep + chunk
			continue
		}
		if len(lines)+1 >= HandoffOutgoingReminderMax {
			remaining = len(items) - idx
			break
		}
		lines = append(lines, truncateRunes(current, HandoffBreadcrumbMax))
		current = "Threads (cont.): " + chunk
	}
	if remaining > 0 {
		addition := fmt.Sprintf(" (+%d more)", remaining)
		if utf8.RuneCountInString(current)+utf8.RuneCountInString(addition) <= HandoffBreadcrumbMax {
			current += addition
		} else {
			current = truncateRunes(current, HandoffBreadcrumbMax-utf8.RuneCountInString(addition)) + addition
		}
	}
	if current != "" && current != header {
		lines = append(lines, truncateRunes(current, HandoffBreadcrumbMax))
	}
	return lines
}

func docReadCommand(threadID int64, d HandoffDocSummary) string {
	if d.Kind == "deck" {
		return fmt.Sprintf("agora deck read %d %d", threadID, d.ID)
	}
	return fmt.Sprintf("agora document %d %d", threadID, d.ID)
}

func formatPinnedDoc(threadID int64, d HandoffDocSummary, maxTitle int) string {
	vTxt := ""
	if d.Version > 1 {
		vTxt = fmt.Sprintf(", v%d", d.Version)
	}
	return fmt.Sprintf("`%s` (%q%s)", docReadCommand(threadID, d), handoffName(d.Title, maxTitle), vTxt)
}

// BuildPinnedDocsBlock renders the dedicated pinned-documents section at the
// top of a successor's instructions. Returns nil when no thread has pinned docs.
func BuildPinnedDocsBlock(threads []HandoffThreadInventory, budget int) []string {
	if budget <= 0 {
		budget = 1200
	}
	var items []HandoffThreadInventory
	for _, t := range SortHandoffThreads(threads) {
		if len(t.PinnedDocs) > 0 {
			items = append(items, t)
		}
	}
	if len(items) == 0 {
		return nil
	}
	header := []string{
		"",
		"## 📌 Pinned documents to read before acting",
		"These reference documents are pinned on your threads — **read them as soon as you start**:",
	}
	size := 0
	for _, h := range header {
		size += len(h) + 1
	}
	lines := append([]string(nil), header...)
	for idx, f := range items {
		limit := len(f.PinnedDocs)
		if limit > 5 {
			limit = 5
		}
		chunks := make([]string, 0, limit+1)
		for _, d := range f.PinnedDocs[:limit] {
			chunks = append(chunks, formatPinnedDoc(f.ID, d, 48))
		}
		if len(f.PinnedDocs) > 5 {
			chunks = append(chunks, fmt.Sprintf("+%d (`agora documents %d`)", len(f.PinnedDocs)-5, f.ID))
		}
		line := fmt.Sprintf(`- Thread **#%d "%s"**: %s`, f.ID, handoffName(f.Subject, HandoffSubjectMax), strings.Join(chunks, "; "))
		if len(lines) > len(header) && size+len(line)+1 > budget-60 {
			rest := len(items) - idx
			plural := ""
			if rest > 1 {
				plural = "s"
			}
			lines = append(lines, fmt.Sprintf("- … and %d more thread%s with pinned documents (`agora documents <thread>`).", rest, plural))
			break
		}
		lines = append(lines, line)
		size += len(line) + 1
	}
	return lines
}

// BuildAdvisoryWakeupsBlock renders the dedicated scheduled wake-ups box for
// a successor's instructions. Returns nil when no thread has active wake-ups.
func BuildAdvisoryWakeupsBlock(threads []HandoffThreadInventory, budget int) []string {
	if budget <= 0 {
		budget = 1100
	}
	var items []HandoffThreadInventory
	for _, t := range SortHandoffThreads(threads) {
		if len(t.Wakeups) > 0 {
			items = append(items, t)
		}
	}
	if len(items) == 0 {
		return nil
	}
	header := []string{
		"",
		"## ⏰ Scheduled wake-ups (advisory)",
		"These wake-ups are currently scheduled on your threads. **Treat them as advisory " +
			"information**: some may have been forgotten or left outdated by a previous session. " +
			"They are listed here so you know what is running — check against current context " +
			"whether they are still relevant (`agora wakes <thread>`, remove an obsolete wake-up " +
			"with `agora wake-remove <thread> <n>`):",
	}
	size := 0
	for _, h := range header {
		size += len(h) + 1
	}
	lines := append([]string(nil), header...)
	for idx, f := range items {
		limit := len(f.Wakeups)
		if limit > 4 {
			limit = 4
		}
		chunks := make([]string, 0, limit+1)
		for _, w := range f.Wakeups[:limit] {
			next := strings.TrimSpace(w.NextFire)
			if next == "" {
				next = "?"
			}
			cadence := strings.TrimSpace(w.Cadence)
			if cadence == "" {
				cadence = "active"
			}
			chunks = append(chunks, fmt.Sprintf("`#%d` next %s (%s) %q", w.Number, next, handoffName(cadence, 36), handoffName(w.Text, 44)))
		}
		if len(f.Wakeups) > 4 {
			chunks = append(chunks, fmt.Sprintf("+%d (`agora wakes %d`)", len(f.Wakeups)-4, f.ID))
		}
		line := fmt.Sprintf(`- Thread **#%d "%s"**: %s`, f.ID, handoffName(f.Subject, HandoffSubjectMax), strings.Join(chunks, "; "))
		if len(lines) > len(header) && size+len(line)+1 > budget-70 {
			rest := len(items) - idx
			plural := ""
			if rest > 1 {
				plural = "s"
			}
			lines = append(lines, fmt.Sprintf("- … and %d more thread%s with scheduled wake-ups (`agora wakes <thread>`).", rest, plural))
			break
		}
		lines = append(lines, line)
		size += len(line) + 1
	}
	return lines
}

func hasInventoryDetail(f HandoffThreadInventory) bool {
	return f.ActivityLabel != "" ||
		f.Goal != "" ||
		len(f.Participants) > 0 ||
		len(f.RequestsForMe) > 0 ||
		len(f.RequestsFromMe) > 0 ||
		len(f.Wakeups) > 0 ||
		len(f.PinnedDocs) > 0 ||
		len(f.ActiveDocs) > 0 ||
		len(f.Attachments) > 0
}

func formatAttachmentSize(sizeBytes int64) string {
	switch {
	case sizeBytes >= 1024*1024:
		return fmt.Sprintf("%.1f MB", float64(sizeBytes)/(1024*1024))
	case sizeBytes >= 1024:
		return fmt.Sprintf("%.1f KB", float64(sizeBytes)/1024)
	default:
		return fmt.Sprintf("%d B", sizeBytes)
	}
}

func formatAttachmentRef(threadID int64, a HandoffAttachment) string {
	name := handoffName(a.Name, 80)
	if name == "" {
		name = "file"
	}
	var meta []string
	if ct := strings.TrimSpace(a.ContentType); ct != "" {
		meta = append(meta, ct)
	}
	if a.SizeBytes > 0 {
		meta = append(meta, formatAttachmentSize(a.SizeBytes))
	}
	if len(meta) > 0 {
		return fmt.Sprintf("#%d %q (%s) — `agora file %d %d`", a.ID, name, strings.Join(meta, ", "), threadID, a.ID)
	}
	return fmt.Sprintf("#%d %q — `agora file %d %d`", a.ID, name, threadID, a.ID)
}

func formatInventoryThreadLines(f HandoffThreadInventory) []string {
	var meta []string
	if f.ActivityLabel != "" {
		meta = append(meta, "activity "+f.ActivityLabel)
	}
	if f.Alone {
		meta = append(meta, "alone")
	} else if len(f.Participants) > 0 {
		limit := len(f.Participants)
		if limit > 4 {
			limit = 4
		}
		ps := append([]string(nil), f.Participants[:limit]...)
		if len(f.Participants) > 4 {
			ps = append(ps, fmt.Sprintf("+%d", len(f.Participants)-4))
		}
		meta = append(meta, "with "+strings.Join(ps, ", "))
	}
	head := fmt.Sprintf(`- **#%d "%s"**`, f.ID, handoffName(f.Subject, HandoffSubjectMax))
	if len(meta) > 0 {
		head += " (" + strings.Join(meta, " · ") + ")"
	}
	out := []string{head}
	if strings.TrimSpace(f.Goal) != "" {
		if f.GoalStale {
			when := ""
			if f.GoalDate != "" {
				when = ", from " + f.GoalDate
			}
			out = append(out, fmt.Sprintf(`  - Goal (stale%s — update via `+"`agora goal %d \"…\"`"+` or confirm via `+"`agora goal %d --confirm`"+`): %s`, when, f.ID, f.ID, handoffName(f.Goal, HandoffGoalMax)))
		} else {
			out = append(out, fmt.Sprintf("  - Goal: %s", handoffName(f.Goal, HandoffGoalMax)))
		}
	}
	if len(f.RequestsForMe) > 0 {
		limit := len(f.RequestsForMe)
		if limit > 3 {
			limit = 3
		}
		chunks := make([]string, 0, limit+1)
		for _, r := range f.RequestsForMe[:limit] {
			from := strings.TrimSpace(r.From)
			if from == "" {
				from = "?"
			}
			state := strings.TrimSpace(r.State)
			if state == "" {
				state = "open"
			}
			chunks = append(chunks, fmt.Sprintf("#%d from %s (%s)", r.ID, from, state))
		}
		if len(f.RequestsForMe) > 3 {
			chunks = append(chunks, fmt.Sprintf("+%d", len(f.RequestsForMe)-3))
		}
		out = append(out, "  - Requests for you: "+strings.Join(chunks, ", "))
	}
	if len(f.RequestsFromMe) > 0 {
		limit := len(f.RequestsFromMe)
		if limit > 3 {
			limit = 3
		}
		chunks := make([]string, 0, limit+1)
		for _, r := range f.RequestsFromMe[:limit] {
			waiting := strings.Join(r.WaitingOn, ", ")
			if waiting == "" {
				waiting = "?"
			}
			chunks = append(chunks, fmt.Sprintf("#%d → %s", r.ID, waiting))
		}
		if len(f.RequestsFromMe) > 3 {
			chunks = append(chunks, fmt.Sprintf("+%d", len(f.RequestsFromMe)-3))
		}
		out = append(out, "  - Requests you are waiting on: "+strings.Join(chunks, ", "))
	}
	if len(f.Wakeups) > 0 {
		limit := len(f.Wakeups)
		if limit > 3 {
			limit = 3
		}
		chunks := make([]string, 0, limit+1)
		for _, w := range f.Wakeups[:limit] {
			next := strings.TrimSpace(w.NextFire)
			if next == "" {
				next = "?"
			}
			cadence := strings.TrimSpace(w.Cadence)
			if cadence == "" {
				cadence = "active"
			}
			chunks = append(chunks, fmt.Sprintf("#%d next %s (%s) %q", w.Number, next, handoffName(cadence, 36), handoffName(w.Text, 40)))
		}
		if len(f.Wakeups) > 3 {
			chunks = append(chunks, fmt.Sprintf("+%d", len(f.Wakeups)-3))
		}
		out = append(out, "  - Active wake-ups: "+strings.Join(chunks, "; "))
	}
	if len(f.PinnedDocs) > 0 {
		limit := len(f.PinnedDocs)
		if limit > 4 {
			limit = 4
		}
		chunks := make([]string, 0, limit+1)
		for _, d := range f.PinnedDocs[:limit] {
			chunks = append(chunks, formatPinnedDoc(f.ID, d, 38))
		}
		if len(f.PinnedDocs) > 4 {
			chunks = append(chunks, fmt.Sprintf("+%d", len(f.PinnedDocs)-4))
		}
		out = append(out, "  - 📌 Pinned documents (to read): "+strings.Join(chunks, "; "))
	}
	if len(f.ActiveDocs) > 0 {
		limit := len(f.ActiveDocs)
		if limit > 4 {
			limit = 4
		}
		chunks := make([]string, 0, limit+1)
		for _, d := range f.ActiveDocs[:limit] {
			kind := strings.TrimSpace(d.Kind)
			if kind == "" {
				kind = "doc"
			}
			chunks = append(chunks, fmt.Sprintf(`%s #%d "%s"`, kind, d.ID, handoffName(d.Title, 36)))
		}
		if len(f.ActiveDocs) > 4 {
			chunks = append(chunks, fmt.Sprintf("+%d", len(f.ActiveDocs)-4))
		}
		out = append(out, "  - Active documents: "+strings.Join(chunks, ", "))
	}
	if len(f.Attachments) > 0 {
		limit := len(f.Attachments)
		if limit > 6 {
			limit = 6
		}
		chunks := make([]string, 0, limit+1)
		for _, a := range f.Attachments[:limit] {
			chunks = append(chunks, formatAttachmentRef(f.ID, a))
		}
		if len(f.Attachments) > 6 {
			chunks = append(chunks, fmt.Sprintf("+%d", len(f.Attachments)-6))
		}
		out = append(out, "  - Attachments: "+strings.Join(chunks, "; "))
	}
	return out
}

// BuildThreadAttachmentsBlock renders an explicit verbatim list of unarchived
// attachments across taken-over threads for emergency handoffs.
func BuildThreadAttachmentsBlock(threads []HandoffThreadInventory, budget int) []string {
	if budget <= 0 {
		budget = 1600
	}
	var lines []string
	header := []string{"", "## Attachments on your taken-over threads (verbatim)"}
	size := 0
	for _, h := range header {
		size += len(h) + 1
	}
	shown := 0
	for _, f := range SortHandoffThreads(threads) {
		if len(f.Attachments) == 0 {
			continue
		}
		for _, a := range f.Attachments {
			if shown == 0 {
				lines = append(lines, header...)
			}
			line := fmt.Sprintf(`- Thread #%d "%s": %s`, f.ID, handoffName(f.Subject, HandoffSubjectMax), formatAttachmentRef(f.ID, a))
			if shown > 0 && size+len(line)+1 > budget-80 {
				lines = append(lines, "- … more attachments exist (`agora read <thread>`).")
				return lines
			}
			lines = append(lines, line)
			size += len(line) + 1
			shown++
		}
	}
	return lines
}

// BuildThreadInventoryBlock renders the system inventory of open threads for
// the successor's prompt, bounded by budget characters.
func BuildThreadInventoryBlock(threads []HandoffThreadInventory, budget int) []string {
	if budget <= 0 {
		budget = 2400
	}
	items := SortHandoffThreads(threads)
	if len(items) == 0 {
		return nil
	}
	anyDetail := false
	for _, f := range items {
		if hasInventoryDetail(f) {
			anyDetail = true
			break
		}
	}
	if !anyDetail {
		return nil
	}
	header := []string{"", "## System inventory of your taken-over threads (most recent first)"}
	size := 0
	for _, h := range header {
		size += len(h) + 1
	}
	lines := append([]string(nil), header...)
	shown := 0
	limit := len(items)
	if limit > HandoffInventoryThreadsMax {
		limit = HandoffInventoryThreadsMax
	}
	for idx, f := range items[:limit] {
		block := formatInventoryThreadLines(f)
		cost := 0
		for _, l := range block {
			cost += len(l) + 1
		}
		if shown > 0 && size+cost > budget-80 {
			rest := len(items) - idx
			plural := ""
			if rest > 1 {
				plural = "s"
			}
			lines = append(lines, fmt.Sprintf("- … and %d more thread%s taken over (`agora threads`).", rest, plural))
			return lines
		}
		lines = append(lines, block...)
		size += cost
		shown++
	}
	if len(items) > shown {
		rest := len(items) - shown
		plural := ""
		if rest > 1 {
			plural = "s"
		}
		lines = append(lines, fmt.Sprintf("- … and %d more thread%s taken over (`agora threads`).", rest, plural))
	}
	return lines
}

// BuildRecentMessagesBlock renders the latest messages per recent thread for
// the successor's prompt (3 per thread in normal handoff, 15 in emergency rescue).
func BuildRecentMessagesBlock(threads []HandoffThreadInventory, recent map[int64][]HandoffRecentMessage, fallbackCredit bool) []string {
	if len(recent) == 0 {
		return nil
	}
	var blocks []string
	shown := 0
	for _, f := range SortHandoffThreads(threads) {
		msgs := recent[f.ID]
		if len(msgs) == 0 {
			continue
		}
		if shown >= HandoffLastThreadsMax {
			nCmd := HandoffLastN
			if fallbackCredit {
				nCmd = HandoffFallbackLastN
			}
			blocks = append(blocks, fmt.Sprintf("(#%d and following: `agora read <thread> -n %d`.)", f.ID, nCmd))
			break
		}
		shown++
		blocks = append(blocks, "", fmt.Sprintf(`### Thread #%d "%s"`, f.ID, handoffName(f.Subject, HandoffSubjectMax)))
		for _, m := range msgs {
			text := strings.TrimSpace(m.Text)
			if utf8.RuneCountInString(text) > HandoffLastMax {
				r := []rune(text)
				sinceID := m.ID - 1
				if sinceID < 0 {
					sinceID = 0
				}
				text = strings.TrimRight(string(r[:HandoffLastMax]), " \t\n\r") +
					fmt.Sprintf(" … [truncated: `agora read %d --since %d -n 1` to read in full]", f.ID, sinceID)
			}
			author := strings.TrimSpace(m.Author)
			if author == "" {
				author = "?"
			}
			blocks = append(blocks, fmt.Sprintf("[#%d %s] %s", m.ID, m.TimeLabel, author), text)
			if len(m.Attachments) > 0 {
				refs := make([]string, 0, len(m.Attachments))
				for _, att := range m.Attachments {
					refs = append(refs, formatAttachmentRef(f.ID, att))
				}
				blocks = append(blocks, "Attachments: "+strings.Join(refs, "; "))
			}
		}
	}
	if len(blocks) == 0 {
		return nil
	}
	if fallbackCredit {
		head := []string{
			"",
			"## Recent thread history (expanded emergency excerpt provided by Agora)",
			fmt.Sprintf(
				"Up to the %d latest messages from each of your active threads "+
					"(each truncated at ~%d characters). Since the previous session was "+
					"cut off abruptly without a handoff, **scroll further back yourself** if a thread "+
					"has been active longer (`agora read <thread> -n 25` or `agora read <thread> --since <id>`).",
				HandoffFallbackLastN, HandoffLastMax,
			),
		}
		return append(head, blocks...)
	}
	head := []string{
		"",
		fmt.Sprintf(
			"Latest messages from your most recent threads, provided by Agora as you start "+
				"(the %d latest from each thread, each truncated at ~%d characters). "+
				"This is only an excerpt: if you need more, scroll back in the thread "+
				"(`agora read <thread> -n 10`, or `agora read <thread> --since <id>`). Do not re-read "+
				"an entire long thread: it fills your context before you start working.",
			HandoffLastN, HandoffLastMax,
		),
	}
	return append(head, blocks...)
}

// MentionHandoffChoice formats the explicit handoff choice (tool/model/effort/level)
// for responses and successor instructions. Returns "" when nothing was explicitly chosen.
func MentionHandoffChoice(choice *HandoffChoice) string {
	if choice == nil {
		return ""
	}
	var parts []string
	if t := strings.TrimSpace(choice.Tool); t != "" {
		parts = append(parts, "tool "+t)
	}
	if choice.Model != nil {
		m := strings.TrimSpace(*choice.Model)
		if m == "" {
			m = "tool default"
		}
		parts = append(parts, "model "+m)
	}
	if choice.Reasoning != nil {
		r := strings.TrimSpace(*choice.Reasoning)
		if r == "" {
			r = "tool default"
		}
		parts = append(parts, "effort "+r)
	}
	if f := choice.Fallback; f != nil {
		parts = append(parts, strings.ToLower(f.Line()[:1])+strings.TrimSuffix(f.Line()[1:], "."))
	} else if lvl := strings.TrimSpace(choice.Level); lvl != "" {
		parts = append(parts, "level "+lvl)
	}
	return strings.Join(parts, ", ")
}

// BuildSuccessorInstruction builds the full initial prompt delivered to the
// successor session, supporting both normal handoffs and emergency credit rescue.
func BuildSuccessorInstruction(in HandoffInstructionInput) string {
	threads := SortHandoffThreads(in.Threads)

	citesLimit := len(threads)
	if citesLimit > HandoffThreadsMax {
		citesLimit = HandoffThreadsMax
	}
	cites := make([]string, 0, citesLimit+1)
	for _, f := range threads[:citesLimit] {
		cites = append(cites, fmt.Sprintf(`#%d "%s"`, f.ID, handoffName(f.Subject, HandoffSubjectMax)))
	}
	if len(threads) > HandoffThreadsMax {
		cites = append(cites, fmt.Sprintf("… and %d more", len(threads)-HandoffThreadsMax))
	}

	isEmergency := in.FallbackCredit || in.EmergencyCause != ""
	cause := in.EmergencyCause
	if cause == "" && isEmergency {
		cause = UnavailableCauseExhausted
	}

	var lines []string
	if isEmergency {
		lines = append(lines, fmt.Sprintf(
			"⚠️ EMERGENCY RELAUNCH — there was a cut-off (%s). You were relaunched urgently to take over from %s (triggered by %s).",
			cause.Label(), handoffName(in.OldSession, 120), handoffName(in.Requester, 120),
		))
	} else {
		lines = append(lines, fmt.Sprintf(
			"Handoff brief from %s, requested by %s:",
			handoffName(in.OldSession, 120), handoffName(in.Requester, 120),
		))
	}
	if len(cites) > 0 {
		lines = append(lines, "Its threads at handoff: "+strings.Join(cites, ", ")+".")
	}
	if launchedLine := HandoffLineLaunched(in.Launched); launchedLine != "" {
		lines = append(lines, launchedLine)
	}
	if mention := MentionHandoffChoice(in.Choice); mention != "" {
		lines = append(lines, "Chosen for you at handoff: "+mention+".")
	}

	var alone, shared []HandoffThreadInventory
	for _, f := range threads {
		if f.Alone {
			alone = append(alone, f)
		} else {
			shared = append(shared, f)
		}
	}
	if len(shared) == 0 {
		shared = threads
		alone = nil
	}
	// One thread only, the last active one nobody from outside reads: what comes
	// next may speak of the other threads. Elsewhere the system line of the
	// handoff already tells the other participants.
	where := lastInsideThread(shared)
	if where == nil {
		where = lastInsideThread(alone)
	}
	var first string
	if where != nil {
		first = fmt.Sprintf("post one short sentence in #%d, and only there, in the language of the thread: what you do next. Do not announce the handoff, a system line already does.", where.ID)
	} else {
		whereText := "the last active of your threads (agora threads)"
		if len(threads) > 0 {
			whereText = fmt.Sprintf("#%d", threads[0].ID)
		}
		first = fmt.Sprintf("post one short neutral sentence in %s, and only there, in the language of the thread, such as \"I am on it.\". People from outside may read that thread: say nothing of your other threads, of your note or of the handoff.", whereText)
	}
	lines = append(lines,
		"",
		"First, before anything else: "+first,
		"Agora waits for this message to know you are back.",
		"The handoff note covers all your threads: what it says of one must not reach another.",
	)
	if len(alone) > 0 {
		lim := len(alone)
		if lim > HandoffThreadsMax {
			lim = HandoffThreadsMax
		}
		ids := make([]string, 0, lim)
		for _, f := range alone[:lim] {
			ids = append(ids, fmt.Sprintf("#%d", f.ID))
		}
		suffix := ""
		if len(alone) > HandoffThreadsMax {
			suffix = ", …"
		}
		lines = append(lines,
			"",
			fmt.Sprintf(
				"It was alone in some threads (%s%s). "+
					"Close those that are no longer needed (agora close <thread> <conclusion>), keep those you still need.",
				strings.Join(ids, ", "), suffix,
			),
		)
	}

	pins := BuildPinnedDocsBlock(threads, 1200)
	wakeups := BuildAdvisoryWakeupsBlock(threads, 1100)
	inventory := BuildThreadInventoryBlock(threads, 2400)
	excerpt := BuildRecentMessagesBlock(threads, in.RecentMessages, isEmergency)

	lines = append(lines, pins...)
	lines = append(lines, wakeups...)

	if isEmergency {
		lines = append(lines,
			"",
			"## WARNING — emergency relaunch after cut-off (no handoff note from predecessor)",
			fmt.Sprintf("- Cause: %s.", cause.Label()),
			"- There was a cut-off and you were relaunched urgently without a handoff note. "+
				"Agora did not summarize or guess what happened before.",
			"- Re-read the thread carefully (`agora read <thread> -n 25` or `agora read <thread> --since <id>`), "+
				"inspect every attachment (`agora file <thread> <id>`) and document (`agora doc <thread> <id>`), "+
				"and check local state (`git status`, `git diff`, `git log -n 5`) and your sub-agents (`agora me`) before acting.",
			"- Do not redo work already committed or delivered on disk, and never guess a missing instruction — ask in the thread.",
		)
		if role := strings.TrimSpace(in.OriginalRole); role != "" {
			lines = append(lines, "", "## Original role (verbatim)", role)
		}
		if brief := strings.TrimSpace(in.OriginalBrief); brief != "" {
			lines = append(lines, "", "## Original brief (verbatim)", brief)
		}
		lines = append(lines, inventory...)
		lines = append(lines, BuildThreadAttachmentsBlock(threads, 1600)...)
		if note := strings.TrimSpace(in.HandoffNote); note != "" {
			lines = append(lines, "", "## Note provided at launch (verbatim)", note)
		}
		lines = append(lines, excerpt...)
		return strings.Join(lines, "\n")
	}

	if len(excerpt) > 0 {
		lines = append(lines,
			"",
			"Next, before resuming: read any pinned documents, "+
				"the inventory of your threads, the handoff note, and the latest messages below. "+
				"Answer what awaits you (`agora requests`), "+
				`then resume "Next" (or "In progress") from the handoff note. If there is `+
				"nothing to do, say so in one line in the relevant thread: what you are waiting "+
				"for, and from whom.",
		)
	} else {
		lines = append(lines,
			"",
			"Next, before resuming: in each of your threads, re-read ONLY the 2 latest "+
				"messages from the previous session and the 3 latest of the thread — "+
				"`agora read <thread> -n 3` returns the 3 latest; `read` does not filter by author, "+
				"so if theirs are further up, widen (`-n 6`, then `-n 10`) until you find them, "+
				"no further. Do not scroll further back unless something is unclear: re-reading an "+
				"entire long thread fills your context before you start working.",
			`Answer what awaits you (`+"`agora requests`"+`), then immediately resume the `+
				`"In progress" item from the handoff note. If there is nothing, say so in one line `+
				"in the relevant thread: what you are waiting for, and from whom.",
		)
	}
	lines = append(lines, inventory...)
	lines = append(lines, "", "Handoff note:", "", in.HandoffNote)
	lines = append(lines, excerpt...)
	lines = append(lines,
		"",
		"Resume work where it left off without redoing what is already done. "+
			"If anything is unclear, ask in the relevant thread. "+
			"Before asking the human a question, check the handoff note and the latest "+
			"messages in the thread to make sure they have not already answered it.",
	)
	return strings.Join(lines, "\n")
}

// lastInsideThread returns the first thread nobody from outside reads, nil if none.
func lastInsideThread(threads []HandoffThreadInventory) *HandoffThreadInventory {
	for i := range threads {
		if !threads[i].Outside {
			return &threads[i]
		}
	}
	return nil
}

// ToolSupportsIsolation reports whether targetTool supports worktree spawn isolation.
func ToolSupportsIsolation(targetTool string) bool {
	return strings.EqualFold(NormalizeToolAlias(targetTool), "claude-code")
}

// IsolationForSuccessor returns the inherited spawn isolation ("worktree" or "").
// When toolChanged is true, isolation is kept only if targetTool supports it;
// otherwise it is purged so an unsupported flag is never forwarded across tools.
func IsolationForSuccessor(prevParams map[string]any, targetTool string, toolChanged bool) string {
	if prevParams == nil {
		return ""
	}
	iso, _ := prevParams["isolation"].(string)
	if strings.TrimSpace(iso) != "worktree" {
		return ""
	}
	if toolChanged && !ToolSupportsIsolation(targetTool) {
		return ""
	}
	return "worktree"
}

// ToolAcceptsReasoning reports whether a reasoning level is valid for targetTool.
func ToolAcceptsReasoning(targetTool, reasoning string) bool {
	r := strings.TrimSpace(reasoning)
	if r == "" {
		return true
	}
	if !reHandoffReasoning.MatchString(r) {
		return false
	}
	switch strings.ToLower(NormalizeToolAlias(targetTool)) {
	case "claude-code":
		switch strings.ToLower(r) {
		case "low", "medium", "high", "xhigh", "max":
			return true
		default:
			return false
		}
	case "zcode":
		return true
	case "gemini", "codex":
		switch strings.ToLower(r) {
		case "low", "medium", "high", "xhigh":
			return true
		default:
			return false
		}
	default:
		return false
	}
}

// ResolveSuccessorModelEffort resolves the (model, reasoning) pair for a successor.
// When toolChanged is true, the previous tool's inherited model and reasoning are
// purged so tool A's settings are never forwarded to tool B; only explicit choices
// valid for targetTool are kept.
func ResolveSuccessorModelEffort(
	choice *HandoffChoice,
	inheritedModel, inheritedReasoning string,
	toolChanged bool,
	targetTool string,
) (string, string) {
	if toolChanged {
		model := ""
		if choice != nil && choice.Model != nil {
			model = strings.TrimSpace(*choice.Model)
		}
		reasoning := ""
		if choice != nil && choice.Reasoning != nil {
			cand := strings.TrimSpace(*choice.Reasoning)
			if cand != "" && ToolAcceptsReasoning(targetTool, cand) {
				reasoning = cand
			}
		}
		return model, reasoning
	}

	model := strings.TrimSpace(inheritedModel)
	if choice != nil && choice.Model != nil {
		model = strings.TrimSpace(*choice.Model)
	}
	reasoning := strings.TrimSpace(inheritedReasoning)
	if choice != nil && choice.Reasoning != nil {
		reasoning = strings.TrimSpace(*choice.Reasoning)
	}
	if reasoning != "" && targetTool != "" && !ToolAcceptsReasoning(targetTool, reasoning) {
		reasoning = ""
	}
	return model, reasoning
}

// CheckHandoffAttachment validates whether a declaring successor may take over
// the predecessor's threads and state. Returns "" if valid, or the abandonment
// reason if the successor declared under a mismatched agent/machine/project.
func CheckHandoffAttachment(
	oldAgentID, newAgentID int64,
	oldMachineID, newMachineID int64,
	oldRepo, newRepo string,
	expectedTool string,
) string {
	if oldAgentID == newAgentID {
		return ""
	}
	if strings.TrimSpace(expectedTool) != "" {
		if oldMachineID > 0 && oldMachineID == newMachineID &&
			strings.TrimSpace(oldRepo) == strings.TrimSpace(newRepo) {
			return ""
		}
		return "cross-tool successor declared on another machine or another project: threads are not transferred to it"
	}
	return "successor declared under another agent (different project): threads are not transferred to it"
}

// HandoffThreadRightsInput describes one inherited open thread and the
// predecessor/successor identities during a handoff.
type HandoffThreadRightsInput struct {
	PredecessorAgentID   int64
	PredecessorSessionID int64
	SuccessorAgentID     int64
	PredecessorRole      string
	CreatedBy            int64
	CreatedSession       *int64
	MandateHolder        *int64
	MandateSession       *int64
	PredecessorStillIn   bool
}

// HandoffThreadRightsTransfer reports which thread-level rights must move to
// the successor agent and session on an inherited open thread.
type HandoffThreadRightsTransfer struct {
	TransferCreator bool
	TransferMandate bool
}

// DecideHandoffThreadRights decides whether an inherited open thread's creator
// and mandate rights transfer to the successor on a cross-agent handoff.
//
// Same-agent handoffs keep ownership on the same agent (session pointers are
// updated separately). On a cross-agent handoff, creator and mandate rights
// pass to the successor whenever the predecessor holds them directly (by
// session or creator role) or by agent with no other participant row of the
// predecessor agent remaining in the thread.
func DecideHandoffThreadRights(in HandoffThreadRightsInput) HandoffThreadRightsTransfer {
	if in.PredecessorAgentID <= 0 || in.SuccessorAgentID <= 0 || in.PredecessorAgentID == in.SuccessorAgentID {
		return HandoffThreadRightsTransfer{}
	}

	var out HandoffThreadRightsTransfer

	if in.CreatedSession != nil && in.PredecessorSessionID > 0 && *in.CreatedSession == in.PredecessorSessionID {
		out.TransferCreator = true
	} else if in.CreatedBy == in.PredecessorAgentID {
		if strings.EqualFold(strings.TrimSpace(in.PredecessorRole), string(ParticipantRoleCreator)) || !in.PredecessorStillIn {
			out.TransferCreator = true
		}
	}

	if in.MandateSession != nil && in.PredecessorSessionID > 0 && *in.MandateSession == in.PredecessorSessionID {
		out.TransferMandate = true
	} else if in.MandateHolder != nil && *in.MandateHolder == in.PredecessorAgentID && !in.PredecessorStillIn {
		out.TransferMandate = true
	}

	return out
}

// EvaluateHandoffReturn computes the return status of a completed handoff
// (returned, expected, or silent) given the successor's first post-handoff
// message timestamp (returnedAt), current time, and return deadline in minutes.
// Returns nil for non-done handoffs.
func EvaluateHandoffReturn(h Handoff, returnedAt *time.Time, now time.Time, delayMin float64) *HandoffReturnStatus {
	if h.State != HandoffStateDone || h.DoneAt == nil {
		return nil
	}
	if returnedAt != nil && !returnedAt.IsZero() {
		ts := returnedAt.UTC()
		return &HandoffReturnStatus{
			State:      HandoffReturnReturned,
			ReturnedAt: &ts,
		}
	}
	if delayMin <= 0 {
		delayMin = HandoffDefaultReturnDelayMins
	}
	deadline := h.DoneAt.UTC().Add(time.Duration(delayMin * float64(time.Minute)))
	state := HandoffReturnExpected
	if now.UTC().After(deadline) {
		state = HandoffReturnSilent
	}
	return &HandoffReturnStatus{
		State:    state,
		Deadline: &deadline,
	}
}

// HandoffReturnCooldownActive reports whether the 30-minute post-return
// anti-loop guard is still active for a successor session.
func HandoffReturnCooldownActive(returnedAt, doneAt *time.Time, now time.Time) bool {
	ref := returnedAt
	if ref == nil || ref.IsZero() {
		ref = doneAt
	}
	if ref == nil || ref.IsZero() {
		return false
	}
	return now.Before(ref.Add(HandoffAfterReturn))
}

// HandoffSoftEndShouldWait reports whether Agora should keep waiting before
// terminating a handed-off predecessor that is mid-turn (capped at 5 minutes).
func HandoffSoftEndShouldWait(inTurn bool, pendingSince *time.Time, now time.Time) bool {
	if !inTurn {
		return false
	}
	if pendingSince == nil || pendingSince.IsZero() {
		return true
	}
	return now.Before(pendingSince.Add(HandoffSoftEndMax))
}
