package domain

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

const subjectEllipsis = "…"

// SoleThreadParticipant describes a thread participant row for sole-participant checks.
type SoleThreadParticipant struct {
	AgentID        int64
	AgentType      string
	SessionID      *int64
	SessionEndedAt *time.Time
}

// SessionAloneInThread reports whether every participant row in the thread belongs
// exclusively to (agentID, sessionID). An empty participant list returns false.
func SessionAloneInThread(participants []SoleThreadParticipant, agentID, sessionID int64) bool {
	if len(participants) == 0 {
		return false
	}
	for _, p := range participants {
		if p.AgentID != agentID || p.SessionID == nil || *p.SessionID != sessionID {
			return false
		}
	}
	return true
}

// RemainingAloneParticipant returns the sole remaining open non-human agent session
// after a departure, or nil if multiple participants remain, the sole participant is
// human, has no session, or its session has already ended.
func RemainingAloneParticipant(participants []SoleThreadParticipant) *SoleThreadParticipant {
	if len(participants) != 1 {
		return nil
	}
	p := participants[0]
	if isHumanAgentType(p.AgentType) || p.SessionID == nil || p.SessionEndedAt != nil {
		return nil
	}
	cp := p
	return &cp
}

func isHumanAgentType(agentType string) bool {
	t := strings.ToLower(strings.TrimSpace(agentType))
	return t == "human" || t == "humain"
}

// FormatThreadBreadcrumbLine builds a bounded breadcrumb line referencing threadID
// and subject, truncating only the subject with an ellipsis if needed to fit within
// BreadcrumbLineMax runes.
func FormatThreadBreadcrumbLine(before string, threadID int64, subject, after string) string {
	head := fmt.Sprintf("%s #%d « ", before, threadID)
	tail := fmt.Sprintf(" »%s : GET /api/v3/threads/%d", after, threadID)
	room := BreadcrumbLineMax - utf8.RuneCountInString(head) - utf8.RuneCountInString(tail)
	cleanSubj := strings.Join(strings.Fields(subject), " ")
	if room <= 0 {
		cleanSubj = ""
	} else if utf8.RuneCountInString(cleanSubj) > room {
		runes := []rune(cleanSubj)
		if room > 1 {
			cleanSubj = string(runes[:room-1]) + subjectEllipsis
		} else {
			cleanSubj = subjectEllipsis
		}
	}
	out := head + cleanSubj + tail
	if utf8.RuneCountInString(out) > BreadcrumbLineMax {
		out = string([]rune(out)[:BreadcrumbLineMax])
	}
	return out
}

// SoleThreadLine formats the reminder breadcrumb sent to an agent session left alone
// in an open thread after another session departs.
func SoleThreadLine(threadID int64, subject string) string {
	return FormatThreadBreadcrumbLine(
		"Only you left in thread",
		threadID,
		subject,
		fmt.Sprintf(": close it if it has no further purpose (agora close %d), otherwise keep it", threadID),
	)
}
