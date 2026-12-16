package domain

import (
	"fmt"
	"strings"
	"time"
)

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
	cites := successorThreadCites(threads)
	lines, isEmergency, cause := successorOpeningLines(in, cites)
	lines = append(lines,
		"",
		"First, before anything else: "+successorFirstLine(threads),
		"Odea waits for this message to know you are back.",
		"The handoff note covers all your threads: what it says of one must not reach another.",
	)
	lines = append(lines, successorAloneLines(threads)...)
	pins := BuildPinnedDocsBlock(threads, 0)
	wakeups := BuildAdvisoryWakeupsBlock(threads, 0)
	inventory := BuildThreadInventoryBlock(threads, 0)
	excerpt := BuildRecentMessagesBlock(threads, in.RecentMessages, isEmergency)
	lines = append(lines, pins...)
	lines = append(lines, wakeups...)
	if isEmergency {
		lines = append(lines, successorEmergencyTail(in, cause, threads, inventory, excerpt)...)
		return strings.Join(lines, "\n")
	}
	lines = append(lines, successorNormalTail(in, inventory, excerpt)...)
	return strings.Join(lines, "\n")
}

func successorThreadCites(threads []HandoffThreadInventory) []string {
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
	return cites
}

func successorOpeningLines(in HandoffInstructionInput, cites []string) ([]string, bool, UnavailableCause) {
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
	} else if in.Automatic {
		lines = append(lines, fmt.Sprintf(
			"Handoff brief from %s, after an automatic warm hibernation woken by a message (nobody requested it):",
			handoffName(in.OldSession, 120),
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
	return lines, isEmergency, cause
}

func partitionAloneSharedThreads(threads []HandoffThreadInventory) ([]HandoffThreadInventory, []HandoffThreadInventory) {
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
	return alone, shared
}

func successorFirstLine(threads []HandoffThreadInventory) string {
	alone, shared := partitionAloneSharedThreads(threads)
	// One thread only, the last active one nobody from outside reads: what comes
	// next may speak of the other threads. Elsewhere the system line of the
	// handoff already tells the other participants.
	where := lastInsideThread(shared)
	if where == nil {
		where = lastInsideThread(alone)
	}
	if where != nil {
		return fmt.Sprintf("post one short sentence in #%d, and only there, in the language of the thread: what you do next. Do not announce the handoff, a system line already does.", where.ID)
	}
	whereText := "the last active of your threads (odea threads)"
	if len(threads) > 0 {
		whereText = fmt.Sprintf("#%d", threads[0].ID)
	}
	return fmt.Sprintf("post one short neutral sentence in %s, and only there, in the language of the thread, such as \"I am on it.\". People from outside may read that thread: say nothing of your other threads, of your note or of the handoff.", whereText)
}

func successorAloneLines(threads []HandoffThreadInventory) []string {
	alone, _ := partitionAloneSharedThreads(threads)
	if len(alone) == 0 {
		return nil
	}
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
	return []string{
		"",
		fmt.Sprintf(
			"It was alone in some threads (%s%s). "+
				"Close those that are no longer needed (odea close <thread> <conclusion>), keep those you still need.",
			strings.Join(ids, ", "), suffix,
		),
	}
}

func successorEmergencyTail(in HandoffInstructionInput, cause UnavailableCause, threads []HandoffThreadInventory, inventory, excerpt []string) []string {
	var lines []string
	lines = append(lines,
		"",
		"## WARNING — emergency relaunch after cut-off (no handoff note from predecessor)",
		fmt.Sprintf("- Cause: %s.", cause.Label()),
		"- There was a cut-off and you were relaunched urgently without a handoff note. "+
			"Odea did not summarize or guess what happened before.",
		"- Re-read the thread carefully (`odea read <thread> -n 25` or `odea read <thread> --since <id>`), "+
			"inspect every attachment (`odea file <thread> <id>`) and document (`odea doc <thread> <id>`), "+
			"and check local state (`git status`, `git diff`, `git log -n 5`) and your sub-agents (`odea me`) before acting.",
		"- Do not redo work already committed or delivered on disk, and never guess a missing instruction — ask in the thread.",
	)
	if role := strings.TrimSpace(in.OriginalRole); role != "" {
		lines = append(lines, "", "## Original role (verbatim)", role)
	}
	if brief := strings.TrimSpace(in.OriginalBrief); brief != "" {
		lines = append(lines, "", "## Original brief (verbatim)", brief)
	}
	lines = append(lines, BuildThreadDecisionsBlock(in.Decisions)...)
	lines = append(lines, inventory...)
	lines = append(lines, BuildThreadAttachmentsBlock(threads, 0)...)
	if note := strings.TrimSpace(in.HandoffNote); note != "" {
		lines = append(lines, "", "## Note provided at launch (verbatim)", note)
	}
	lines = append(lines, excerpt...)
	return lines
}

func successorNormalTail(in HandoffInstructionInput, inventory, excerpt []string) []string {
	var lines []string
	if role := strings.TrimSpace(in.OriginalRole); role != "" {
		lines = append(lines, "", "## Original role (verbatim)", role)
	}
	// With a handoff note, the note is the living context: the lineage brief would only
	// invite the successor to work from a stale copy of it. It stays only when there is
	// no note to supersede it, and always on an emergency relaunch (handled above).
	if brief := strings.TrimSpace(in.OriginalBrief); brief != "" && strings.TrimSpace(in.HandoffNote) == "" {
		lines = append(lines, "", "## Original brief (verbatim)", brief)
	}
	lines = append(lines, BuildThreadDecisionsBlock(in.Decisions)...)
	lines = append(lines, successorNextLines(excerpt)...)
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
	return lines
}

func successorNextLines(excerpt []string) []string {
	if len(excerpt) > 0 {
		return []string{
			"",
			"Next, before resuming: read any pinned documents, " +
				"the inventory of your threads, the handoff note, and the latest messages below. " +
				"Answer what awaits you (`odea requests`), " +
				`then resume "Next" (or "In progress") from the handoff note. If there is ` +
				"nothing to do, say so in one line in the relevant thread: what you are waiting " +
				"for, and from whom.",
		}
	}
	return []string{
		"",
		"Next, before resuming: in each of your threads, re-read ONLY the 2 latest " +
			"messages from the previous session and the 3 latest of the thread — " +
			"`odea read <thread> -n 3` returns the 3 latest; `read` does not filter by author, " +
			"so if theirs are further up, widen (`-n 6`, then `-n 10`) until you find them, " +
			"no further. Do not scroll further back unless something is unclear: re-reading an " +
			"entire long thread fills your context before you start working.",
		`Answer what awaits you (` + "`odea requests`" + `), then immediately resume the ` +
			`"In progress" item from the handoff note. If there is nothing, say so in one line ` +
			"in the relevant thread: what you are waiting for, and from whom.",
	}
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

// ReconcileModelEffort drops a reasoning level that contradicts the effort fixed
// by the model id suffix: a model such as gemini-4-neon-high already pins its
// effort, so it must never carry a separate (and conflicting) reasoning value.
func ReconcileModelEffort(model, reasoning string) string {
	suffix := ModelEffortSuffix(model)
	if suffix == "" || reasoning == "" {
		return reasoning
	}
	if !strings.EqualFold(reasoning, suffix) {
		return ""
	}
	return reasoning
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
		return model, ReconcileModelEffort(model, reasoning)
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
	return model, ReconcileModelEffort(model, reasoning)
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

// HandoffSoftEndShouldWait reports whether Odea should keep waiting before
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
