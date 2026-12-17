package app

// Why a participant entered a thread: what the joiner or the inviter says, kept
// with the event and said in its line (#943).

import (
	"context"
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

// entryActor is who a join or invite line names: the role first, the handle in
// the detail. ref keeps the role after '#', the form the interface reads; name
// is what a sentence says.
type entryActor struct {
	ref  string
	name string
}

func newEntryActor(handle, role string) entryActor {
	handle = strings.TrimSpace(handle)
	role = strings.TrimSpace(role)
	if role == "" {
		return entryActor{ref: handle, name: handle}
	}
	return entryActor{ref: handle + "#" + role, name: role}
}

// actorEntry names the acting session; its role comes from its participant row.
func (s *MessagingService) actorEntry(ctx context.Context, threadID int64, me resolvedActorIdentity) entryActor {
	handle := strings.TrimSpace(me.handle)
	if handle == "" || threadID <= 0 || me.sessionID == nil || *me.sessionID <= 0 {
		return newEntryActor(handle, "")
	}
	p, found, err := s.repo.FindParticipant(ctx, threadID, me.agentID, me.sessionID)
	if err != nil || !found {
		return newEntryActor(handle, "")
	}
	return newEntryActor(handle, p.SessionRole)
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
