package domain

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"
)

// HandoffDecision is a durable decision or mandate from a transferred thread.
type HandoffDecision struct {
	MessageID   int64
	Kind        string
	Text        string
	Author      string
	TimeLabel   string
	SaidByHuman bool
}

// BuildThreadDecisionsBlock renders durable decisions in the order provided
// by the caller (the repository returns them in chronological order).
func BuildThreadDecisionsBlock(decisions map[int64][]HandoffDecision) []string {
	if len(decisions) == 0 {
		return nil
	}
	ids := make([]int64, 0, len(decisions))
	for id := range decisions {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	lines := []string{"", "## Durable decisions from your taken-over threads (chronological)"}
	for _, id := range ids {
		items := decisions[id]
		if len(items) == 0 {
			continue
		}
		lines = append(lines, fmt.Sprintf("### Thread #%d", id))
		for _, d := range items {
			lines = append(lines, formatHandoffDecisionLine(d))
		}
	}
	if len(lines) == 2 {
		return nil
	}
	return lines
}

func formatHandoffDecisionLine(d HandoffDecision) string {
	author := strings.TrimSpace(d.Author)
	if author == "" {
		author = "?"
	}
	var refParts []string
	if d.MessageID > 0 {
		refParts = append(refParts, fmt.Sprintf("#%d", d.MessageID))
	}
	if label := strings.TrimSpace(d.TimeLabel); label != "" {
		refParts = append(refParts, label)
	}
	human := ""
	if d.SaidByHuman {
		human = " [said by human]"
	}
	ref := strings.Join(refParts, " ")
	if ref != "" {
		return fmt.Sprintf("[%s]%s %s (%s): %s", ref, human, author, d.Kind, strings.TrimSpace(d.Text))
	}
	return fmt.Sprintf("%s%s (%s): %s", author, human, d.Kind, strings.TrimSpace(d.Text))
}

// HandoffLineRequest builds a complete outgoing handoff checklist for a manual relay.
func HandoffLineRequest(requester string, delayMin float64) string {
	fixed := fmt.Sprintf(
		": write for yourself after a memory wipe, re-read your latest messages first; "+
			"session sub-agents are lost, wait for them. Include your role and mandate, posture, durable human instructions, active workstreams with exact references (thread, document, deliverable, PR or branch), running watchers and tasks to re-attach, delegated sessions and workspaces, open discussions with established facts and pending approvals, current state (done vs remaining), and the exact next action. Do not abbreviate or skimp on details. Within %s: odea help handoff-note.",
		formatHandoffMinutes(delayMin),
	)
	start := "Handoff requested by "
	budget := HandoffBreadcrumbMax - utf8.RuneCountInString(start) - utf8.RuneCountInString(fixed)
	if budget < 1 {
		budget = 1
	}
	return start + handoffName(requester, budget) + fixed
}

// HandoffAutoLineRequest builds the full outgoing checklist for a context-threshold handoff.
func HandoffAutoLineRequest(contextUsed, threshold int, delayMin float64) string {
	return fmt.Sprintf(
		"Auto handoff: your context %s exceeds the %s threshold. "+
			"Write for yourself after a memory wipe, re-read your latest messages, wait for "+
			"sub-agents. Include your role and mandate, posture, durable human instructions, active workstreams with exact references (thread, document, deliverable, PR or branch), running watchers and tasks to re-attach, delegated sessions and workspaces, open discussions with established facts and pending approvals, current state (done vs remaining), and the exact next action. Do not abbreviate or skimp on details. Within %s: odea help handoff-note.",
		formatTokensK(contextUsed),
		formatTokensK(threshold),
		formatHandoffMinutes(delayMin),
	)
}

// HandoffHibernateLineRequest builds the full outgoing checklist for a warm hibernation.
func HandoffHibernateLineRequest(delayMin float64) string {
	return fmt.Sprintf(
		"Automatic warm hibernation: idle session above context floor, put to sleep by Odea, not by a request from anyone. "+
			"Deposit your handoff note; a fresh session wakes automatically on the next message. Include your role and mandate, posture, durable human instructions, active workstreams with exact references (thread, document, deliverable, PR or branch), running watchers and tasks to re-attach, delegated sessions and workspaces, open discussions with established facts and pending approvals, current state (done vs remaining), and the exact next action. Do not abbreviate or skimp on details. Within %s: odea help handoff-note.",
		formatHandoffMinutes(delayMin),
	)
}

// BuildRecentMessagesBlock renders recent thread messages in full.
func BuildRecentMessagesBlock(threads []HandoffThreadInventory, recent map[int64][]HandoffRecentMessage, fallbackCredit bool) []string {
	if len(recent) == 0 {
		return nil
	}
	var blocks []string
	for _, f := range SortHandoffThreads(threads) {
		msgs := recent[f.ID]
		if len(msgs) == 0 {
			continue
		}
		blocks = append(blocks, "", fmt.Sprintf(`### Thread #%d "%s"`, f.ID, handoffName(f.Subject, HandoffSubjectMax)))
		for _, m := range msgs {
			text := strings.TrimSpace(m.Text)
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
			"## Recent thread history (expanded emergency excerpt provided by Odea)",
			fmt.Sprintf(
				"Up to the %d latest messages from each of your active threads, in full. Since the previous session was "+
					"cut off abruptly without a handoff, **scroll further back yourself** if a thread "+
					"has been active longer (`odea read <thread> -n 25` or `odea read <thread> --since <id>`).",
				HandoffFallbackLastN,
			),
		}
		return append(head, blocks...)
	}
	head := []string{
		"",
		fmt.Sprintf(
			"Latest messages from your most recent threads, provided by Odea as you start "+
				"(the %d latest from each thread, in full). "+
				"This is only an excerpt: if you need more, scroll back in the thread "+
				"(`odea read <thread> -n 10`, or `odea read <thread> --since <id>`). Do not re-read "+
				"an entire long thread: it fills your context before you start working.",
			HandoffLastN,
		),
	}
	return append(head, blocks...)
}
