package app

// Why a participant entered a thread: what the joiner or the inviter says, kept
// with the event and said in its line (#943).

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

// EntryReasonLimit bounds the reason kept with a join or an invite.
const EntryReasonLimit = 200

// joinEntryReason checks the caller of a join and returns the reason it gives:
// an agent must say why it enters, a person never has to (#943).
func joinEntryReason(actor domain.Actor, threadID int64, raw string) (string, error) {
	if !actor.IsAuthenticated() {
		return "", domain.ErrUnauthorized
	}
	return validateEntryReason(actor, raw, fmt.Sprintf("odea join %d \"<why you enter>\"", threadID))
}

// validateEntryReason returns the trimmed reason. An agent must say why it
// enters; a person never has to. command is what the refusal tells to rerun.
func validateEntryReason(actor domain.Actor, raw, command string) (string, error) {
	reason := strings.TrimSpace(raw)
	if reason == "" {
		if actor.Kind != domain.ActorSession {
			return "", nil
		}
		return "", domain.InvalidInput(
			apiv3.CodeReasonRequired,
			"A reason is required: say in one line why you enter this thread.",
			fmt.Sprintf("Rerun with the reason, 1 to %d characters: %s", EntryReasonLimit, command),
			apiv3.FieldProblem{Name: "reason", Problem: "required for an agent"},
		)
	}
	if utf8.RuneCountInString(reason) > EntryReasonLimit {
		return "", domain.InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("The reason must be at most %d characters.", EntryReasonLimit),
			"Shorten it to one line.",
			apiv3.FieldProblem{Name: "reason", Problem: fmt.Sprintf("must be <= %d characters", EntryReasonLimit)},
		)
	}
	return reason, nil
}

// withLineSession records the session a line speaks of, next to the agent it
// names: an agent is not a session, and the role a line reads is that one's
// (#943). A nil session says nothing, and a line without a session reads no role.
func withLineSession(ev map[string]any, key string, sessionID *int64) {
	if sessionID == nil || *sessionID <= 0 {
		return
	}
	ev[key] = *sessionID
}

// entryReasonNote is the tail a sentence adds when a reason is known.
func entryReasonNote(reason string) string {
	if reason == "" {
		return ""
	}
	return ": " + reason
}

// entryReasonTail is the same tail for a sentence that already carries a colon.
func entryReasonTail(reason string) string {
	if reason == "" {
		return ""
	}
	return " — reason: " + reason
}
