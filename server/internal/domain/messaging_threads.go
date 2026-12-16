package domain

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"agora/shared/apiv3"
)

// Thread lifecycle validations and agent target parsing.

// Decision records a governance event or conclusion attached to a thread.
type Decision struct {
	ID          int64
	ThreadID    int64
	Kind        string
	Text        string
	SaidByHuman bool
	AuthorAgent *int64
	SessionID   *int64
	MessageID   *int64
	CreatedAt   time.Time
}

// Breadcrumb is an out-of-band notification delivered to an agent or session.
type Breadcrumb struct {
	ID        int64
	ToAgent   int64
	ThreadID  *int64
	Kind      string
	Line      string
	FromAgent *int64
	CreatedAt time.Time
	ToSession *int64
}

// ThreadReceipt records the highest message ID read by a session in a thread.
type ThreadReceipt struct {
	SessionID    int64
	ThreadID     int64
	ReceivedUpto int64
	ReceivedAt   time.Time
	Mode         string
}

// AgentTarget is a parsed participant or recipient reference such as
// "agent@machine#code", "agent@machine", or "#code".
type AgentTarget struct {
	Raw         string
	AgentName   string
	MachineName string
	SessionCode string
}

// ValidateThreadSubject checks that a thread subject satisfies schema and API bounds.
func ValidateThreadSubject(raw string) (string, *Refusal) {
	subject := strings.TrimSpace(raw)
	n := utf8.RuneCountInString(subject)
	if n < apiv3.SubjectMinLen || n > apiv3.SubjectMaxLen {
		return "", InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("Subject must be between %d and %d characters.", apiv3.SubjectMinLen, apiv3.SubjectMaxLen),
			fmt.Sprintf("Provide a subject between %d and %d characters.", apiv3.SubjectMinLen, apiv3.SubjectMaxLen),
			apiv3.FieldProblem{Name: "subject", Problem: fmt.Sprintf("must be between %d and %d characters", apiv3.SubjectMinLen, apiv3.SubjectMaxLen)},
		)
	}
	return subject, nil
}

// ValidateThreadGoal checks an optional thread goal against database bounds.
func ValidateThreadGoal(raw string) (string, *Refusal) {
	goal := strings.TrimSpace(raw)
	if goal == "" {
		return "", nil
	}
	if utf8.RuneCountInString(goal) > maxThreadGoalLen {
		return "", InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("Goal must be at most %d characters.", maxThreadGoalLen),
			fmt.Sprintf("Shorten the goal to %d characters or fewer.", maxThreadGoalLen),
			apiv3.FieldProblem{Name: "goal", Problem: fmt.Sprintf("must be at most %d characters", maxThreadGoalLen)},
		)
	}
	return goal, nil
}

// ValidateThreadAccess validates the optional thread access mode.
func ValidateThreadAccess(raw string) (string, *Refusal) {
	access := strings.ToLower(strings.TrimSpace(raw))
	if access == "" {
		return ThreadAccessFree, nil
	}
	if access != ThreadAccessInvitation && access != ThreadAccessFree {
		return "", InvalidInput(
			apiv3.CodeInvalidField,
			"Thread access must be 'invitation' or 'free'.",
			"Use 'invitation' or 'free' for the access field.",
			apiv3.FieldProblem{Name: "access", Problem: "must be 'invitation' or 'free'"},
		)
	}
	return access, nil
}

// ResolveInitialThreadAccess resolves the initial access mode for a newly
// created thread according to its scope: personal defaults to "free", team
// defaults to "invitation" and forbids "free".
func ResolveInitialThreadAccess(raw, scope string) (string, *Refusal) {
	access := strings.ToLower(strings.TrimSpace(raw))
	if access != "" && access != ThreadAccessInvitation && access != ThreadAccessFree {
		return "", InvalidInput(
			apiv3.CodeInvalidField,
			"Thread access must be 'invitation' or 'free'.",
			"Use 'invitation' or 'free' for the access field.",
			apiv3.FieldProblem{Name: "access", Problem: "must be 'invitation' or 'free'"},
		)
	}
	if scope != ThreadScopePersonal {
		if access == ThreadAccessFree {
			return "", Conflict(
				apiv3.CodeTeamAccess,
				"A team thread is never open-access: entry is only via an availability or an invitation.",
				"Leave the thread on 'invitation'.",
			)
		}
		return ThreadAccessInvitation, nil
	}
	if access == "" {
		return ThreadAccessFree, nil
	}
	return access, nil
}

// ValidateMessageContent checks that a message body is non-empty and within limits.
func ValidateMessageContent(raw string) (string, *Refusal) {
	content := strings.TrimSpace(raw)
	n := utf8.RuneCountInString(content)
	if n < apiv3.MessageMinLen || n > apiv3.MessageMaxLen {
		return "", InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("Message content must be between %d and %d characters.", apiv3.MessageMinLen, apiv3.MessageMaxLen),
			fmt.Sprintf("Provide message content between %d and %d characters.", apiv3.MessageMinLen, apiv3.MessageMaxLen),
			apiv3.FieldProblem{Name: "content", Problem: fmt.Sprintf("must be between %d and %d characters", apiv3.MessageMinLen, apiv3.MessageMaxLen)},
		)
	}
	return content, nil
}

// ValidateMessageSummary checks an optional message summary.
func ValidateMessageSummary(raw string) (string, *Refusal) {
	summary := strings.TrimSpace(raw)
	if summary == "" {
		return "", nil
	}
	if utf8.RuneCountInString(summary) > apiv3.SummaryMaxLen {
		return "", InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("Summary must be at most %d characters.", apiv3.SummaryMaxLen),
			fmt.Sprintf("Shorten the summary to %d characters or fewer.", apiv3.SummaryMaxLen),
			apiv3.FieldProblem{Name: "summary", Problem: fmt.Sprintf("must be at most %d characters", apiv3.SummaryMaxLen)},
		)
	}
	return summary, nil
}

// ValidateRequestTransition validates a state transition on a recipient's request status.
// Allowed transitions:
//   - pending -> in_progress
//   - pending -> done (with non-empty result)
//   - in_progress -> in_progress (updates ETA)
//   - in_progress -> done (with non-empty result)
//   - done -> anything is rejected with CodeAlreadyDone (409).
func ValidateRequestTransition(current RequestStatus, targetState, result string, etaMinutes *int) (string, string, *Refusal) {
	state := strings.ToLower(strings.TrimSpace(targetState))
	if state != RequestStateInProgress && state != RequestStateDone {
		return "", "", InvalidInput(
			apiv3.CodeInvalidField,
			"Request status state must be 'in_progress' or 'done'.",
			"Set state to 'in_progress' or 'done'.",
			apiv3.FieldProblem{Name: "state", Problem: "must be 'in_progress' or 'done'"},
		)
	}
	if current.DoneAt != nil {
		return "", "", Conflict(
			apiv3.CodeAlreadyDone,
			"This request is already marked as done.",
			"No further status updates are allowed once a request is done.",
		)
	}
	if etaMinutes != nil && *etaMinutes <= 0 {
		return "", "", InvalidInput(
			apiv3.CodeInvalidField,
			"ETA must be a positive number of minutes.",
			"Provide a positive integer for eta_minutes or omit it.",
			apiv3.FieldProblem{Name: "eta_minutes", Problem: "must be greater than 0"},
		)
	}
	cleanResult := strings.TrimSpace(result)
	if state == RequestStateDone {
		if cleanResult == "" {
			return "", "", InvalidInput(
				apiv3.CodeInvalidField,
				"A non-empty result is required when marking a request done.",
				"Provide a concise one-line result describing the outcome.",
				apiv3.FieldProblem{Name: "result", Problem: "is required when state is 'done'"},
			)
		}
		if utf8.RuneCountInString(cleanResult) > apiv3.LineMaxLen {
			return "", "", InvalidInput(
				apiv3.CodeLineTooLong,
				fmt.Sprintf("Result must be at most %d characters.", apiv3.LineMaxLen),
				fmt.Sprintf("Shorten the result to %d characters or fewer.", apiv3.LineMaxLen),
				apiv3.FieldProblem{Name: "result", Problem: fmt.Sprintf("must be at most %d characters", apiv3.LineMaxLen)},
			)
		}
	}
	return state, cleanResult, nil
}

// ValidateThreadClose enforces thread close invariants and pre-flight confirmation
// when open requests remain.
func ValidateThreadClose(thread Thread, conclusion string, confirm bool, pendingRequests int) (string, *Refusal) {
	if thread.State == ThreadStateArchived {
		return "", Conflict(
			apiv3.CodeThreadArchived,
			"This thread is archived and cannot be closed.",
			"Archived threads are read-only.",
		)
	}
	if thread.State == ThreadStateClosed {
		return "", Conflict(
			apiv3.CodeAlreadyClosed,
			"This thread is already closed.",
			"No action is needed; reopen the thread if work must continue.",
		)
	}
	clean := strings.TrimSpace(conclusion)
	if clean == "" {
		return "", InvalidInput(
			apiv3.CodeInvalidField,
			"A conclusion is required to close a thread.",
			"Provide a concise conclusion summarizing the outcome.",
			apiv3.FieldProblem{Name: "conclusion", Problem: "is required"},
		)
	}
	if utf8.RuneCountInString(clean) > apiv3.LineMaxLen {
		return "", InvalidInput(
			apiv3.CodeLineTooLong,
			fmt.Sprintf("Conclusion must be at most %d characters.", apiv3.LineMaxLen),
			fmt.Sprintf("Shorten the conclusion to %d characters or fewer.", apiv3.LineMaxLen),
			apiv3.FieldProblem{Name: "conclusion", Problem: fmt.Sprintf("must be at most %d characters", apiv3.LineMaxLen)},
		)
	}
	if pendingRequests > 0 && !confirm {
		return "", PreFlightRequired(
			apiv3.CodePendingRequests,
			fmt.Sprintf("This thread still has %d open request(s).", pendingRequests),
			"Resolve the open requests first or retry with confirm=true.",
		)
	}
	return clean, nil
}

// ValidateThreadReopen enforces thread reopen invariants.
func ValidateThreadReopen(thread Thread, reason string) (string, *Refusal) {
	if thread.State == ThreadStateArchived {
		return "", Conflict(
			apiv3.CodeThreadArchived,
			"This thread is archived and cannot be reopened.",
			"Open a new thread referring to this one instead.",
		)
	}
	if thread.State == ThreadStateOpen {
		return "", Conflict(
			apiv3.CodeAlreadyOpen,
			"This thread is already open.",
			"You can post messages directly in this thread.",
		)
	}
	clean := strings.TrimSpace(reason)
	if utf8.RuneCountInString(clean) > apiv3.LineMaxLen {
		return "", InvalidInput(
			apiv3.CodeLineTooLong,
			fmt.Sprintf("Reopen reason must be at most %d characters.", apiv3.LineMaxLen),
			fmt.Sprintf("Shorten the reason to %d characters or fewer.", apiv3.LineMaxLen),
			apiv3.FieldProblem{Name: "reason", Problem: fmt.Sprintf("must be at most %d characters", apiv3.LineMaxLen)},
		)
	}
	return clean, nil
}

// RefuseLostThreadTransition returns the 409 refusal for a guarded thread
// state transition whose UPDATE matched no row because another writer changed
// the state after it was validated: current is the state re-read from storage
// once the update missed, target the state the transition tried to apply. The
// refusals mirror the pre-flight validators so a transition lost to a
// concurrent writer surfaces the same why and what_to_do instead of silently
// overwriting the newer state.
func RefuseLostThreadTransition(current, target string) *Refusal {
	switch target {
	case ThreadStateClosed: // a close that no longer applies
		if current == ThreadStateClosed {
			return Conflict(
				apiv3.CodeAlreadyClosed,
				"This thread is already closed.",
				"No action is needed; reopen the thread if work must continue.",
			)
		}
		return Conflict(
			apiv3.CodeThreadArchived,
			"This thread is archived and cannot be closed.",
			"Archived threads are read-only.",
		)
	case ThreadStateOpen: // a reopen that no longer applies
		if current == ThreadStateOpen {
			return Conflict(
				apiv3.CodeAlreadyOpen,
				"This thread is already open.",
				"You can post messages directly in this thread.",
			)
		}
		return Conflict(
			apiv3.CodeThreadArchived,
			"This thread is archived and cannot be reopened.",
			"Open a new thread referring to this one instead.",
		)
	default:
		return Conflict(
			apiv3.CodeThreadClosed,
			"This thread's state changed while it was being updated.",
			"Reload the thread and retry.",
		)
	}
}

// validateSessionCodeSuffix returns a refusal when the text after '#' is not a
// 5-character session code. Purely numeric suffixes (thread or message numbers)
// get a dedicated explanation.
func validateSessionCodeSuffix(code, example string) *Refusal {
	if len(code) == 5 {
		return nil
	}
	numeric := code != ""
	for _, c := range code {
		if c < '0' || c > '9' {
			numeric = false
			break
		}
	}
	if numeric {
		return InvalidInput(
			apiv3.CodeUnreadableAddress,
			fmt.Sprintf("#%s is a number, not a session code.", code),
			"Address a session with its 5-character #<code> as shown by `odea pulse`, for example "+example+".",
		)
	}
	return InvalidInput(
		apiv3.CodeUnreadableAddress,
		"Session code must be 5 characters after '#'.",
		"Use "+example+" with a valid 5-character session code from `odea pulse`.",
	)
}

// ParseAgentTarget parses a participant or recipient reference.
// Accepted forms:
//   - "agent@machine#code"
//   - "agent@machine"
//   - "#code"
func ParseAgentTarget(raw string) (AgentTarget, *Refusal) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return AgentTarget{}, InvalidInput(
			apiv3.CodeUnreadableAddress,
			"Agent reference cannot be empty.",
			"Provide an address in the form agent@machine or agent@machine#code.",
		)
	}
	out := AgentTarget{Raw: s}
	if strings.HasPrefix(s, "#") {
		code := strings.TrimSpace(s[1:])
		if ref := validateSessionCodeSuffix(code, "#<code>"); ref != nil {
			return AgentTarget{}, ref
		}
		out.SessionCode = strings.ToLower(code)
		return out, nil
	}

	addr := s
	if hash := strings.IndexByte(s, '#'); hash >= 0 {
		addr = strings.TrimSpace(s[:hash])
		code := strings.TrimSpace(s[hash+1:])
		if ref := validateSessionCodeSuffix(code, "agent@machine#<code>"); ref != nil {
			return AgentTarget{}, ref
		}
		out.SessionCode = strings.ToLower(code)
	}

	at := strings.IndexByte(addr, '@')
	if at <= 0 || at == len(addr)-1 {
		return AgentTarget{}, InvalidInput(
			apiv3.CodeUnreadableAddress,
			fmt.Sprintf("Invalid agent address %q.", raw),
			"Provide an address in the form agent@machine or agent@machine#code.",
		)
	}
	out.AgentName = strings.TrimSpace(addr[:at])
	out.MachineName = strings.TrimSpace(addr[at+1:])
	if out.AgentName == "" || out.MachineName == "" {
		return AgentTarget{}, InvalidInput(
			apiv3.CodeUnreadableAddress,
			fmt.Sprintf("Invalid agent address %q.", raw),
			"Provide an address in the form agent@machine or agent@machine#code.",
		)
	}
	return out, nil
}
