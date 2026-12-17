package domain

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// System line builders for decks and blocks, wake targets and tallies.

// ---------------------------------------------------------------------------
// Targeted agent breadcrumbs (deck mutations)
// ---------------------------------------------------------------------------

// BreadcrumbLineMax is the maximum length of a breadcrumb line.
const BreadcrumbLineMax = 200

// SessionChainLink is one link of a completed handoff chain: a session and
// whether it is still open.
type SessionChainLink struct {
	SessionID int64
	AgentID   int64
	Alive     bool
}

// WakeTarget names the agent (and optionally the session) a breadcrumb goes to.
// A nil SessionID addresses the whole agent.
type WakeTarget struct {
	AgentID   int64
	SessionID *int64
}

// LastLiveSuccessor returns the session to wake along a completed handoff
// chain: the latest link that is still open, even if intermediate links are
// closed. It returns nil when the chain is empty or fully dead.
func LastLiveSuccessor(chain []SessionChainLink) *int64 {
	var last *int64
	for _, link := range chain {
		if link.Alive {
			id := link.SessionID
			last = &id
		}
	}
	return last
}

// SessionToTell names the session that carries on the work of the chain's first one: its
// last live link, of whatever agent. Nobody when they are all over.
func SessionToTell(chain []SessionChainLink) (WakeTarget, bool) {
	for i := len(chain) - 1; i >= 0; i-- {
		if link := chain[i]; link.Alive {
			return WakeTarget{AgentID: link.AgentID, SessionID: &link.SessionID}, true
		}
	}
	return WakeTarget{}, false
}

// WhomToWake decides who is notified of a remark, verdict or end-of-review:
// the block (or deck) author alone, through their participation in the thread.
// lines lists the author's participations (nil entry = the whole agent, else a
// session). Nobody is woken when the author performs the action or has left
// the thread.
func WhomToWake(author int64, sessionAuthor *int64, caller int64, lines []*int64, chain []SessionChainLink) (WakeTarget, bool) {
	if author == caller || len(lines) == 0 {
		return WakeTarget{}, false
	}
	hasWhole := false
	for _, l := range lines {
		if l == nil {
			hasWhole = true
			break
		}
	}
	containsSession := func(id int64) bool {
		for _, l := range lines {
			if l != nil && *l == id {
				return true
			}
		}
		return false
	}
	last := LastLiveSuccessor(chain)
	if last != nil && containsSession(*last) {
		return WakeTarget{AgentID: author, SessionID: last}, true
	}
	if hasWhole {
		// The whole agent participates: wake the last live successor if any.
		return WakeTarget{AgentID: author, SessionID: last}, true
	}
	if sessionAuthor != nil && containsSession(*sessionAuthor) {
		id := *sessionAuthor
		return WakeTarget{AgentID: author, SessionID: &id}, true
	}
	var min *int64
	for _, l := range lines {
		if l != nil && (min == nil || *l < *min) {
			id := *l
			min = &id
		}
	}
	return WakeTarget{AgentID: author, SessionID: min}, true
}

// DeckWarnRecipient is one candidate of an end-of-review notification.
type DeckWarnRecipient struct {
	AgentID   int64
	SessionID *int64
}

// ToWarnOfEnd lists whom to notify when the human finishes a deck: the deck
// owner first, then the author of each live block, once per agent.
func ToWarnOfEnd(ownerAgent int64, ownerSession *int64, blocks []Block) []DeckWarnRecipient {
	var out []DeckWarnRecipient
	seen := map[int64]struct{}{}
	add := func(agent int64, session *int64) {
		if agent <= 0 {
			return
		}
		if _, ok := seen[agent]; ok {
			return
		}
		seen[agent] = struct{}{}
		out = append(out, DeckWarnRecipient{AgentID: agent, SessionID: session})
	}
	add(ownerAgent, ownerSession)
	for _, b := range blocks {
		if b.ArchivedAt != nil {
			continue
		}
		add(b.CreatedBy, b.CreatedSession)
	}
	return out
}

func collapseSpaces(s string) string { return strings.Join(strings.Fields(s), " ") }

func shortenRunes(s string, limit int) string {
	s = collapseSpaces(s)
	r := []rune(s)
	if len(r) <= limit {
		return s
	}
	if limit < 1 {
		limit = 1
	}
	return string(r[:limit-1]) + "…"
}

// BreadcrumbLine composes "<before> "<subject>" (thread #<id>)<after>: GET /v2/threads/<id>"
// within BreadcrumbLineMax bytes; only the subject is shortened. The subject
// comes first: the reader meets a name, and "thread #<id>" stays whole so the
// web UI still turns it into a link.
func BreadcrumbLine(before string, threadID int64, subject, after string) string {
	head := before + " \""
	tail := fmt.Sprintf("\" (thread #%d)%s : GET /v2/threads/%d", threadID, after, threadID)
	room := BreadcrumbLineMax - len(head) - len(tail)
	subject = collapseSpaces(subject)
	if len(subject) > room {
		if room < 1 {
			room = 1
		}
		cut := room - len("…")
		if cut < 0 {
			cut = 0
		}
		for cut > 0 && !utf8.RuneStart(subject[cut]) {
			cut--
		}
		subject = subject[:cut] + "…"
	}
	line := head + subject + tail
	if len(line) > BreadcrumbLineMax {
		line = line[:BreadcrumbLineMax]
		for len(line) > 0 && !utf8.ValidString(line) {
			line = line[:len(line)-1]
		}
	}
	return line
}

func blockReadHint(threadID, blockID int64) string {
	return fmt.Sprintf(" — odea block read %d %d", threadID, blockID)
}

func deckReadHint(threadID, deckID int64) string {
	return fmt.Sprintf(" — odea deck read %d %d", threadID, deckID)
}

// LineBlockRemark is the breadcrumb line for a remark on the author's block.
func LineBlockRemark(who string, blockID, threadID int64, subject string) string {
	return BreadcrumbLine(fmt.Sprintf("Remark from %s on your block #%d, thread", who, blockID), threadID, subject, blockReadHint(threadID, blockID))
}

// LineDeckRemark is the breadcrumb line for a global remark on the author's deck.
func LineDeckRemark(who string, deckID, threadID int64, subject string) string {
	return BreadcrumbLine(fmt.Sprintf("Remark from %s on your deck #%d, thread", who, deckID), threadID, subject, deckReadHint(threadID, deckID))
}

// LineBlockStatus is the breadcrumb line for a verdict on the author's block.
func LineBlockStatus(who string, blockID int64, statusLabel string, threadID int64, subject string) string {
	return BreadcrumbLine(fmt.Sprintf("%s marked your block #%d \"%s\", thread", who, blockID, statusLabel), threadID, subject, blockReadHint(threadID, blockID))
}

// LineBlockCorrection is the breadcrumb line for a human correction of the author's block.
func LineBlockCorrection(who string, blockID, threadID int64, subject string) string {
	return BreadcrumbLine(fmt.Sprintf("%s corrected your block #%d, thread", who, blockID), threadID, subject, blockReadHint(threadID, blockID))
}

// LineDeckReclassified is the breadcrumb line for an audience change.
func LineDeckReclassified(who, title string, toAgents bool, deckID, threadID int64, subject string) string {
	to := "for human"
	if toAgents {
		to = "as note"
	}
	return BreadcrumbLine(fmt.Sprintf("%s classified \"%s\" %s, thread", who, shortenRunes(title, 60), to), threadID, subject, deckReadHint(threadID, deckID))
}

// LineProposalDecision is the breadcrumb line for an accepted or rejected proposal.
func LineProposalDecision(who string, proposalID, blockID int64, accepted bool, threadID int64, subject string) string {
	verb := "rejected"
	if accepted {
		verb = "accepted"
	}
	return BreadcrumbLine(fmt.Sprintf("%s %s your proposal #%d on block #%d, thread", who, verb, proposalID, blockID), threadID, subject, blockReadHint(threadID, blockID))
}

// LineDeckFeedback is the breadcrumb line for feedback sent from a deck.
func LineDeckFeedback(who string, deckID, threadID int64, subject string) string {
	return BreadcrumbLine(fmt.Sprintf("%s sent feedback on your deck #%d, thread", who, deckID), threadID, subject, deckReadHint(threadID, deckID))
}

// DoneTallyMax bounds the tally embedded in an end-of-review line.
const (
	DoneTallyMax    = 80
	doneTitleMin    = 12
	doneSubjectKept = 16
)

// LineDeckDone is the breadcrumb line for the human finishing a deck. tally is
// nil for a deck read without remarks.
func LineDeckDone(who string, deckID int64, title string, threadID int64, subject string, tally *string) string {
	after := deckReadHint(threadID, deckID)
	var dec *string
	if tally != nil {
		t := shortenRunes(*tally, DoneTallyMax)
		dec = &t
	}
	before := func(t string) string {
		if dec == nil {
			return fmt.Sprintf("%s finished reading \"%s\", thread", who, t)
		}
		return fmt.Sprintf("%s finished with \"%s\": %s, thread", who, t, *dec)
	}
	fixed := len(before("")+" \"") + len(fmt.Sprintf("\" (thread #%d)%s : GET /v2/threads/%d", threadID, after, threadID))
	guard := len(collapseSpaces(subject))
	if guard > doneSubjectKept {
		guard = doneSubjectKept
	}
	spot := BreadcrumbLineMax - fixed - guard
	if spot < doneTitleMin {
		spot = doneTitleMin
	}
	return BreadcrumbLine(before(shortenRunes(title, spot)), threadID, subject, after)
}

const blockHeaderMaxUTF16 = 400

// IsBlockHeader reports whether a block is a short heading-only text block
// that does not need a verdict.
func IsBlockHeader(blockType string, content *string) bool {
	if blockType != "text" || content == nil {
		return false
	}
	normalized := strings.ReplaceAll(strings.ReplaceAll(*content, "\r\n", "\n"), "\r", "\n")
	raw := strings.Split(normalized, "\n")
	start := -1
	for i, line := range raw {
		if strings.TrimSpace(line) != "" {
			start = i
			break
		}
	}
	if start < 0 {
		return false
	}
	lines := raw[start:]
	if !headerHeadingPattern.MatchString(lines[0]) {
		return false
	}
	body := lines[1:]
	for _, line := range body {
		if headerTablePattern.MatchString(line) || headerCodePattern.MatchString(line) || headerHeadingPattern.MatchString(line) {
			return false
		}
	}
	trimmed := strings.TrimSpace(strings.Join(body, "\n"))
	n := 0
	for _, r := range trimmed {
		if r >= 0x10000 {
			n += 2
		} else {
			n++
		}
	}
	return n <= blockHeaderMaxUTF16
}

// BlockStatusLabel returns the label of a verdict key for breadcrumb lines.
func BlockStatusLabel(status string, choices []DeckChoice) string {
	switch status {
	case "to_review":
		return "to review"
	case "kept":
		return "kept"
	case "discarded":
		return "discarded"
	case "to_redo":
		return "redo"
	}
	for _, c := range choices {
		if c.Key == status {
			return c.Label
		}
	}
	return status
}

func lowercaseFirstIfWord(label string) string {
	r := []rune(label)
	if len(r) > 1 && unicode.IsLower(r[1]) {
		r[0] = unicode.ToLower(r[0])
		return string(r)
	}
	return label
}

// DecisionTally summarises a deck's verdicts, e.g. "1 kept, 6 to review". Only the
// blocks that offer choices count. Choices keep their order, other statuses follow, then
// the blocks answered by a remark alone; "to review" comes last.
func DecisionTally(blocks []Block) string {
	const commented, toReview = "commented", "to_review"
	choices := DeckChoicesOf(blocks)
	var order []string
	for _, c := range choices {
		order = append(order, c.Key)
	}
	answered := panelsCommentedByHuman(blocks)
	counts := map[string]int{}
	for _, b := range blocks {
		if !BlockAsksDecision(b) {
			continue
		}
		st := toReview
		switch {
		case IsBlockDecided(b.Status):
			st = *b.Status
			if !slices.Contains(order, st) {
				order = append(order, st)
			}
		case answered[b.ID]:
			st = commented
		}
		counts[st]++
	}
	if len(counts) == 0 {
		return "no decisions"
	}
	var parts []string
	for _, st := range append(order, commented, toReview) {
		if counts[st] > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", counts[st], lowercaseFirstIfWord(BlockStatusLabel(st, choices))))
		}
	}
	return strings.Join(parts, ", ")
}

// LineBlockProposal is the breadcrumb line for a change proposed on the author's block.
func LineBlockProposal(who string, proposalID, blockID, threadID int64, subject string) string {
	return BreadcrumbLine(fmt.Sprintf("%s proposed a change #%d to your block #%d, thread", who, proposalID, blockID), threadID, subject, blockReadHint(threadID, blockID))
}
