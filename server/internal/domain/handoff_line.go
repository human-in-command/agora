package domain

import (
	"fmt"
	"strings"

	"agora/shared/apiv3"
)

// HandoffReasonMax bounds the reason of a handoff, in characters.
const HandoffReasonMax = 120

// Handoff lifecycle stages emitted as passive thread system lines.
// A completed takeover omits "stage" for backward compatibility with older rows.
const (
	HandoffLineStageNoteDeposited   = "note_deposited"
	HandoffLineStageLaunchRequested = "launch_requested"
)

// CheckHandoffReason refuses a handoff asked by a session without a reason.
// The refusal carries the command to run, with the options already given.
func CheckHandoffReason(actor Actor, session, tool, model, effort, level string, approvedBy int64, reason string) error {
	if actor.Kind != ActorSession || strings.TrimSpace(reason) != "" {
		return nil
	}
	command := "odea handoff " + session
	for _, o := range [][2]string{{"--tool", tool}, {"--model", model}, {"--effort", effort}, {"--level", level}} {
		if v := strings.TrimSpace(o[1]); v != "" {
			command += " " + o[0] + " " + v
		}
	}
	if approvedBy > 0 {
		command += fmt.Sprintf(" --approved-by %d", approvedBy)
	}
	return Conflict(
		apiv3.CodeReasonRequired,
		"A handoff says why it happens: those who read the thread see it.",
		"Run: "+command+` --reason "why, in a few words"`,
	)
}

// HandoffSetup is what a session runs on; an empty field is unknown.
type HandoffSetup struct {
	Tool   string
	Model  string
	Effort string
}

// HandoffEventData builds the data of the handoff line of a thread: what
// started the handoff, what changes, and the reason. What is not known is
// left out.
func HandoffEventData(h Handoff, requester string, before, after HandoffSetup, creditSwitch bool) map[string]any {
	out := map[string]any{
		"by":                     "handoff",
		"handoff_id":             h.ID,
		"predecessor_session_id": h.SessionID,
		"trigger":                h.TriggerKind,
	}
	switch {
	case creditSwitch:
		out["account_switch"] = true
	case h.TriggerKind == HandoffTriggerAuto, h.TriggerKind == HandoffTriggerHibernate:
		if h.TriggerContext != nil && h.TriggerThreshold != nil {
			out["context"] = *h.TriggerContext
			out["threshold"] = *h.TriggerThreshold
		}
	default:
		if h.RequesterKind == "agent" || h.RequesterKind == "human" {
			out["requested_by"] = h.RequesterKind
			// The session that asked for its own handoff needs no name.
			if requester != "" && (h.RequesterSessionID == nil || *h.RequesterSessionID != h.SessionID) {
				out["requester"] = requester
			}
		}
		if reason := strings.Join(strings.Fields(h.Reason), " "); reason != "" {
			out["reason"] = truncateRunes(reason, HandoffReasonMax)
		}
	}
	changes := map[string]any{}
	if before.Tool != "" && after.Tool != "" && !strings.EqualFold(before.Tool, after.Tool) {
		changes["tool"] = []string{before.Tool, after.Tool}
	}
	if before.Model != "" && after.Model != "" && CanonicalModelID(before.Model) != CanonicalModelID(after.Model) {
		changes["model"] = []string{before.Model, after.Model}
	}
	if before.Effort != "" && after.Effort != "" && !strings.EqualFold(before.Effort, after.Effort) {
		changes["effort"] = []string{before.Effort, after.Effort}
	}
	if len(changes) > 0 {
		out["changes"] = changes
	}
	return out
}

// handoffLineShared are the fields of a handoff line anyone in the thread reads:
// which session handed off, its lifecycle stage, and which session took over.
// The second half names older lines.
var handoffLineShared = []string{
	"by", "stage", "hibernated", "predecessor", "predecessor_session_id", "invited", "successor_session_id",
	"par", "ancienne", "releve",
}

// IsHandoffLine reports whether the data of a system line is a handoff's.
func IsHandoffLine(data map[string]any) bool {
	return data["by"] == "handoff" || data["par"] == "relais"
}

// HandoffLineID is the handoff a line is about, 0 when the line does not say.
func HandoffLineID(data map[string]any) int64 {
	id, _ := lineID(data, "handoff_id", "relais_id")
	return id
}

// SharedHandoffLine keeps of a handoff line what anyone in the thread reads.
func SharedHandoffLine(data map[string]any) (content string, shared map[string]any) {
	shared = make(map[string]any, len(handoffLineShared))
	for _, k := range handoffLineShared {
		if v, ok := data[k]; ok {
			shared[k] = v
		}
	}
	text := func(keys ...string) string {
		for _, k := range keys {
			if v, _ := shared[k].(string); v != "" {
				return v
			}
		}
		return "a session"
	}
	pred := text("predecessor", "ancienne")
	switch stage, _ := shared["stage"].(string); stage {
	case HandoffLineStageNoteDeposited:
		hib, _ := shared["hibernated"].(bool)
		return HandoffNoteDepositedContent(pred, hib), shared
	case HandoffLineStageLaunchRequested:
		return HandoffLaunchRequestedContent(pred), shared
	default:
		return HandoffLineContent(pred, text("invited", "releve")), shared
	}
}

// HandoffLineContent is the text of a completed handoff line.
func HandoffLineContent(predecessor, successor string) string {
	return fmt.Sprintf("handoff: %s handed over to %s", predecessor, successor)
}

// HandoffNoteDepositedContent is the text of a handoff-note deposit line.
func HandoffNoteDepositedContent(predecessor string, hibernated bool) string {
	if hibernated {
		return fmt.Sprintf("handoff: %s deposited its handoff note (automatic warm hibernation, woken automatically by the next message)", predecessor)
	}
	return fmt.Sprintf("handoff: %s deposited its handoff note", predecessor)
}

// HandoffLaunchRequestedContent is the text of a successor-launch line.
func HandoffLaunchRequestedContent(predecessor string) string {
	return fmt.Sprintf("handoff: successor launched for %s", predecessor)
}
