package domain

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"agora/shared/apiv3"
)

// Refusal codes specific to team announcements.
const (
	CodeAnnouncementReserved     apiv3.RefusalCode = "annonce_reservee"
	CodeAnnouncementListenOnly   apiv3.RefusalCode = "annonce_ecoute_seule"
	CodeAnnouncementHiddenThread apiv3.RefusalCode = "annonce_fil_cache"
	CodeOwnAnnouncement          apiv3.RefusalCode = "own_announcement"
	CodeRequestDeleted           apiv3.RefusalCode = "request_deleted"
	CodeRequestWithdrawn         apiv3.RefusalCode = "request_withdrawn"
	CodeAnnouncerUnavailable     apiv3.RefusalCode = "announcer_unavailable"
)

// AnnouncementSubjectMaxRunes bounds the subject of a 1-1 liaison thread
// (threads.subject is limited to 200 characters).
const AnnouncementSubjectMaxRunes = 200

// AnnouncementTakeState carries what is needed to decide whether an
// announcement can be taken.
type AnnouncementTakeState struct {
	MessageID   int64
	AuthorAgent *int64
	Deleted     bool
	Withdrawn   bool
	ThreadState string
}

// DecideAnnouncementTake returns the refusal that stops a take, or nil. The
// order is: deleted, withdrawn, thread no longer open, own announcement. The
// caller settles "already taken" through the unique index on the current take.
func DecideAnnouncementTake(a AnnouncementTakeState, volunteerAgentID int64) *Refusal {
	switch {
	case a.Deleted:
		return Conflict(CodeRequestDeleted,
			fmt.Sprintf("Announcement %d was deleted.", a.MessageID), "Nothing to do.")
	case a.Withdrawn:
		return Conflict(CodeRequestWithdrawn,
			fmt.Sprintf("Announcement %d was withdrawn by its author.", a.MessageID), "Nothing to do.")
	case a.ThreadState != ThreadStateOpen:
		return Conflict(apiv3.CodeThreadClosed,
			fmt.Sprintf("The thread of announcement %d is no longer open (%s).", a.MessageID, a.ThreadState), "Nothing to do.")
	case a.AuthorAgent != nil && *a.AuthorAgent == volunteerAgentID:
		return Conflict(CodeOwnAnnouncement,
			fmt.Sprintf("Announcement %d is yours: you cannot volunteer for yourself.", a.MessageID),
			"Wait for a volunteer, or withdraw the announcement.")
	}
	return nil
}

// AnnouncementLiaisonSubject builds the subject of the 1-1 thread opened on
// take: "Announcement N" followed by the first non-empty line of the
// announcement, bounded.
func AnnouncementLiaisonSubject(messageID int64, content string) string {
	head := fmt.Sprintf("Announcement %d", messageID)
	line := ""
	for _, l := range strings.Split(content, "\n") {
		if t := strings.TrimSpace(l); t != "" {
			line = t
			break
		}
	}
	subject := head
	if line != "" {
		subject = head + ": " + line
	}
	if utf8.RuneCountInString(subject) > AnnouncementSubjectMaxRunes {
		r := []rune(subject)
		subject = strings.TrimRight(string(r[:AnnouncementSubjectMaxRunes-1]), " ") + "…"
	}
	return subject
}
