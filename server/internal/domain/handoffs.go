package domain

import (
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// Handoff domain bounds and timing constants.
const (
	HandoffBreadcrumbMax          = 2000
	HandoffInstructionReserve     = 8000
	HandoffNoteMaxBase            = 200000
	HandoffThreadsMax             = 25
	HandoffInventoryThreadsMax    = 0
	HandoffOutgoingReminderMax    = 3
	HandoffSubjectMax             = 60
	HandoffGoalMax                = 0
	HandoffLastN                  = 8
	HandoffFallbackLastN          = 15
	HandoffLastMax                = 0
	HandoffHumanLastMax           = 0
	HandoffMemoryAidMax           = 200
	HandoffLastThreadsMax         = 0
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
	ID        int64
	Kind      string // "doc", "note", or "deck"
	Title     string
	Version   int
	DateLabel string // deposit or last-update date, "02/01 15:04" UTC; "" when unknown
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
	OpenCards      []HandoffCardSummary
}

// HandoffCardSummary is one open decision card (ask) still waiting for a
// human answer on a taken-over thread.
type HandoffCardSummary struct {
	MessageID     int64
	To            string
	DateLabel     string
	PromptExcerpt string
}

// HandoffRecentMessage holds a formatted excerpt of a recent thread message.
type HandoffRecentMessage struct {
	ID          int64
	TimeLabel   string
	Author      string
	Text        string
	IsHuman     bool
	Attachments []HandoffAttachment
}

// HandoffLaunchedSession describes a live child session spawned by the predecessor lineage.
// The optional Code, State and PrimaryThreadID details appear in the successor
// line only when at least one of them is known (legacy rows render as before).
type HandoffLaunchedSession struct {
	ActionID        int64
	Role            string
	Code            string
	State           string
	PrimaryThreadID *int64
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
	Decisions      map[int64][]HandoffDecision
	FallbackCredit bool
	Automatic      bool // a warm hibernation woken by a message: the brief names no requester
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

// HandoffLineRelayed builds the final breadcrumb sent to a predecessor session
// that Odea cannot terminate directly.
func HandoffLineRelayed(successor string) string {
	start := "Handoff done: "
	end := " took over your threads and requests. You are handed off: stop, do not write in Odea anymore; close the session."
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
		if detail := launchedSessionDetail(l); detail != "" {
			cite += " (" + detail + ")"
		}
		cites = append(cites, cite)
	}
	if len(launched) > HandoffCitedLaunchedMax {
		cites = append(cites, fmt.Sprintf("… and %d more", len(launched)-HandoffCitedLaunchedMax))
	}
	return "Its spawned sessions still alive, to keep idle while follow-up is possible " +
		"then terminate once the topic is closed " +
		"(odea terminate --action <n>; odea me lists them): " +
		strings.Join(cites, ", ") + "."
}

// launchedSessionDetail renders the live details of a spawned session, empty
// when none is known so the line stays strictly identical to the legacy one.
func launchedSessionDetail(l HandoffLaunchedSession) string {
	var parts []string
	if code := strings.TrimSpace(l.Code); code != "" {
		parts = append(parts, code)
	}
	if state := strings.TrimSpace(l.State); state != "" {
		parts = append(parts, state)
	}
	if l.PrimaryThreadID != nil && *l.PrimaryThreadID > 0 {
		parts = append(parts, fmt.Sprintf("#%d", *l.PrimaryThreadID))
	}
	return strings.Join(parts, ", ")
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

// BuildThreadAttachmentsBlock renders an explicit verbatim list of unarchived
// attachments across taken-over threads for emergency handoffs.
func BuildThreadAttachmentsBlock(threads []HandoffThreadInventory, budget int) []string {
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
			if budget > 0 && shown > 0 && size+len(line)+1 > budget-80 {
				lines = append(lines, "- … more attachments exist (`odea read <thread>`).")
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
// the successor's prompt. A positive budget bounds it; zero or negative is unlimited.
func BuildThreadInventoryBlock(threads []HandoffThreadInventory, budget int) []string {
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
	if HandoffInventoryThreadsMax > 0 && limit > HandoffInventoryThreadsMax {
		limit = HandoffInventoryThreadsMax
	}
	for idx, f := range items[:limit] {
		block := formatInventoryThreadLines(f)
		cost := 0
		for _, l := range block {
			cost += len(l) + 1
		}
		if budget > 0 && shown > 0 && size+cost > budget-80 {
			rest := len(items) - idx
			plural := ""
			if rest > 1 {
				plural = "s"
			}
			lines = append(lines, fmt.Sprintf("- … and %d more thread%s taken over (`odea threads`).", rest, plural))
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
		lines = append(lines, fmt.Sprintf("- … and %d more thread%s taken over (`odea threads`).", rest, plural))
	}
	return lines
}
