package domain

import (
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"
)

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

// HandoffMemoryAidLines builds up to 3 breadcrumb lines (each <= HandoffMemoryAidMax characters)
// reminding the outgoing session of its open threads that Odea hands over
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
		if utf8.RuneCountInString(current)+utf8.RuneCountInString(sep)+utf8.RuneCountInString(chunk) <= HandoffMemoryAidMax-reserveEnd {
			current += sep + chunk
			continue
		}
		if len(lines)+1 >= HandoffOutgoingReminderMax {
			remaining = len(items) - idx
			break
		}
		lines = append(lines, truncateRunes(current, HandoffMemoryAidMax))
		current = "Threads (cont.): " + chunk
	}
	if remaining > 0 {
		addition := fmt.Sprintf(" (+%d more)", remaining)
		if utf8.RuneCountInString(current)+utf8.RuneCountInString(addition) <= HandoffMemoryAidMax {
			current += addition
		} else {
			current = truncateRunes(current, HandoffMemoryAidMax-utf8.RuneCountInString(addition)) + addition
		}
	}
	if current != "" && current != header {
		lines = append(lines, truncateRunes(current, HandoffMemoryAidMax))
	}
	return lines
}

func docReadCommand(threadID int64, d HandoffDocSummary) string {
	if d.Kind == "deck" {
		return fmt.Sprintf("odea doc %d %d", threadID, d.ID)
	}
	return fmt.Sprintf("odea document %d %d", threadID, d.ID)
}

// docTitle renders a document/deck title in full, never truncated.
func docTitle(title string) string {
	t := strings.TrimSpace(title)
	if t == "" {
		return "?"
	}
	return t
}

func formatPinnedDoc(threadID int64, d HandoffDocSummary) string {
	extras := ""
	if d.Version > 1 {
		extras += fmt.Sprintf(", v%d", d.Version)
	}
	if date := strings.TrimSpace(d.DateLabel); date != "" {
		extras += ", " + date
	}
	return fmt.Sprintf("`%s` (%q%s)", docReadCommand(threadID, d), docTitle(d.Title), extras)
}

// BuildPinnedDocsBlock renders the dedicated pinned-documents section at the
// top of a successor's instructions. Returns nil when no thread has pinned docs.
func BuildPinnedDocsBlock(threads []HandoffThreadInventory, budget int) []string {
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
			chunks = append(chunks, formatPinnedDoc(f.ID, d))
		}
		if len(f.PinnedDocs) > 5 {
			chunks = append(chunks, fmt.Sprintf("+%d (`odea documents %d`)", len(f.PinnedDocs)-5, f.ID))
		}
		line := fmt.Sprintf(`- Thread **#%d "%s"**: %s`, f.ID, handoffName(f.Subject, HandoffSubjectMax), strings.Join(chunks, "; "))
		if budget > 0 && len(lines) > len(header) && size+len(line)+1 > budget-60 {
			rest := len(items) - idx
			plural := ""
			if rest > 1 {
				plural = "s"
			}
			lines = append(lines, fmt.Sprintf("- … and %d more thread%s with pinned documents (`odea documents <thread>`).", rest, plural))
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
			"whether they are still relevant (`odea wakes <thread>`, remove an obsolete wake-up " +
			"with `odea wake-remove <thread> <n>`):",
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
			chunks = append(chunks, fmt.Sprintf("+%d (`odea wakes %d`)", len(f.Wakeups)-4, f.ID))
		}
		line := fmt.Sprintf(`- Thread **#%d "%s"**: %s`, f.ID, handoffName(f.Subject, HandoffSubjectMax), strings.Join(chunks, "; "))
		if budget > 0 && len(lines) > len(header) && size+len(line)+1 > budget-70 {
			rest := len(items) - idx
			plural := ""
			if rest > 1 {
				plural = "s"
			}
			lines = append(lines, fmt.Sprintf("- … and %d more thread%s with scheduled wake-ups (`odea wakes <thread>`).", rest, plural))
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
		len(f.Attachments) > 0 ||
		len(f.OpenCards) > 0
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
		return fmt.Sprintf("#%d %q (%s) — `odea file %d %d`", a.ID, name, strings.Join(meta, ", "), threadID, a.ID)
	}
	return fmt.Sprintf("#%d %q — `odea file %d %d`", a.ID, name, threadID, a.ID)
}

func formatInventoryThreadLines(f HandoffThreadInventory) []string {
	out := []string{inventoryThreadHead(f)}
	if line, ok := inventoryGoalLine(f); ok {
		out = append(out, line)
	}
	if line, ok := inventoryRequestsForMeLine(f); ok {
		out = append(out, line)
	}
	if line, ok := inventoryRequestsFromMeLine(f); ok {
		out = append(out, line)
	}
	if line, ok := inventoryWakeupsLine(f); ok {
		out = append(out, line)
	}
	if line, ok := inventoryPinnedDocsLine(f); ok {
		out = append(out, line)
	}
	if line, ok := inventoryActiveDocsLine(f); ok {
		out = append(out, line)
	}
	if line, ok := inventoryAttachmentsLine(f); ok {
		out = append(out, line)
	}
	out = append(out, formatOpenCardLines(f)...)
	return out
}

func inventoryThreadHead(f HandoffThreadInventory) string {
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
	return head
}

func inventoryGoalLine(f HandoffThreadInventory) (string, bool) {
	if strings.TrimSpace(f.Goal) == "" {
		return "", false
	}
	goalText := strings.TrimSpace(f.Goal)
	if HandoffGoalMax > 0 {
		goalText = handoffName(f.Goal, HandoffGoalMax)
	}
	if f.GoalStale {
		when := ""
		if f.GoalDate != "" {
			when = ", from " + f.GoalDate
		}
		return fmt.Sprintf(`  - Goal (stale%s — update via `+"`odea goal %d \"…\"`"+` or confirm via `+"`odea goal %d --confirm`"+`): %s`, when, f.ID, f.ID, goalText), true
	}
	return fmt.Sprintf("  - Goal: %s", goalText), true
}

func inventoryRequestsForMeLine(f HandoffThreadInventory) (string, bool) {
	if len(f.RequestsForMe) == 0 {
		return "", false
	}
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
	return "  - Requests for you: " + strings.Join(chunks, ", "), true
}

func inventoryRequestsFromMeLine(f HandoffThreadInventory) (string, bool) {
	if len(f.RequestsFromMe) == 0 {
		return "", false
	}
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
	return "  - Requests you are waiting on: " + strings.Join(chunks, ", "), true
}

func inventoryWakeupsLine(f HandoffThreadInventory) (string, bool) {
	if len(f.Wakeups) == 0 {
		return "", false
	}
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
	return "  - Active wake-ups: " + strings.Join(chunks, "; "), true
}

func inventoryPinnedDocsLine(f HandoffThreadInventory) (string, bool) {
	if len(f.PinnedDocs) == 0 {
		return "", false
	}
	limit := len(f.PinnedDocs)
	if limit > 4 {
		limit = 4
	}
	chunks := make([]string, 0, limit+1)
	for _, d := range f.PinnedDocs[:limit] {
		chunks = append(chunks, formatPinnedDoc(f.ID, d))
	}
	if len(f.PinnedDocs) > 4 {
		chunks = append(chunks, fmt.Sprintf("+%d", len(f.PinnedDocs)-4))
	}
	return "  - 📌 Pinned documents (to read): " + strings.Join(chunks, "; "), true
}

func inventoryActiveDocsLine(f HandoffThreadInventory) (string, bool) {
	if len(f.ActiveDocs) == 0 {
		return "", false
	}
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
		chunk := fmt.Sprintf(`%s #%d "%s"`, kind, d.ID, docTitle(d.Title))
		if date := strings.TrimSpace(d.DateLabel); date != "" {
			chunk += " (" + date + ")"
		}
		chunks = append(chunks, chunk)
	}
	if len(f.ActiveDocs) > 4 {
		chunks = append(chunks, fmt.Sprintf("+%d", len(f.ActiveDocs)-4))
	}
	return "  - Active documents: " + strings.Join(chunks, ", "), true
}

func inventoryAttachmentsLine(f HandoffThreadInventory) (string, bool) {
	if len(f.Attachments) == 0 {
		return "", false
	}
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
	return "  - Attachments: " + strings.Join(chunks, "; "), true
}

// formatOpenCardLines renders the open human decision cards of a thread (max
// 4, then +N), each as one compact line with the addressee, date and excerpt.
func formatOpenCardLines(f HandoffThreadInventory) []string {
	if len(f.OpenCards) == 0 {
		return nil
	}
	limit := len(f.OpenCards)
	if limit > 4 {
		limit = 4
	}
	lines := make([]string, 0, limit+1)
	for _, c := range f.OpenCards[:limit] {
		to := strings.TrimSpace(c.To)
		if to == "" {
			to = "?"
		}
		head := fmt.Sprintf("  - Open decision cards awaiting human: #%d", c.MessageID)
		if date := strings.TrimSpace(c.DateLabel); date != "" {
			head += " (" + date + ")"
		}
		excerpt := truncateRunes(collapseSpaces(c.PromptExcerpt), 90)
		lines = append(lines, fmt.Sprintf(`%s → %s "%s"`, head, to, excerpt))
	}
	if len(f.OpenCards) > 4 {
		lines = append(lines, fmt.Sprintf("  - … and %d more open decision cards", len(f.OpenCards)-4))
	}
	return lines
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
