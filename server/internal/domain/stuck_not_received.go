package domain

import (
	"strings"
	"time"
)

// Defaults for "message not received" detection (#1039): a session looks
// online while its heartbeat is fresh, and delivery is at fault once its
// thread receipts stay behind a message of its open thread beyond a few
// minutes. Silence itself is never a fault.
const (
	DefaultNotReceivedMaxOnlineAge = 5 * time.Minute
	DefaultNotReceivedMinLag       = 5 * time.Minute

	// ActivityStaleWindow and InTurnBusyWindow are the activity windows shared
	// by the message screen and the not-received detector, so both sides apply
	// exactly one busy rule and never diverge.
	ActivityStaleWindow = 600 * time.Second
	InTurnBusyWindow    = 180 * time.Second
)

// DeliveryLevel is the delivery level of one message for one session,
// mirroring deliveryEl in the message card (web/js/messages-card.js:60):
// read > delivered > busy > waiting.
type DeliveryLevel string

const (
	DeliveryLevelWaiting   DeliveryLevel = "waiting"   // not yet delivered
	DeliveryLevelDelivered DeliveryLevel = "delivered" // delivered to a live session's inbox, not yet taken
	DeliveryLevelBusy      DeliveryLevel = "busy"      // delivered, agent busy
	DeliveryLevelRead      DeliveryLevel = "read"      // read
)

// MessageDeliveryInput carries the facts needed to judge one message's
// delivery level, exactly like deliveryEl: the receipt cursor, the reads_from
// floor, the session's inbox_msg_cursor and whether the agent is occupied.
type MessageDeliveryInput struct {
	MessageID      int64
	ReceivedUpto   int64
	ReadsFrom      int64
	InboxMsgCursor int64
	Busy           bool
}

// MessageDeliveryLevel returns the delivery level of one message for one
// session. The domain never reads a clock; all comparison timestamps are
// handed in by the caller.
func MessageDeliveryLevel(in MessageDeliveryInput) DeliveryLevel {
	if in.ReceivedUpto >= in.MessageID && in.MessageID >= in.ReadsFrom {
		return DeliveryLevelRead
	}
	if in.MessageID >= in.ReadsFrom && in.MessageID > in.InboxMsgCursor {
		if in.Busy {
			return DeliveryLevelBusy
		}
		return DeliveryLevelDelivered
	}
	return DeliveryLevelWaiting
}

// MessageNotReceivedInput captures the durable facts about one open session
// whose thread receipts lag behind a thread message, plus the delivery level
// and the last busy instant needed to judge whether the lag is a delivery
// fault. All timestamps are UTC. The domain never reads a clock: Now is
// handed in by the caller.
type MessageNotReceivedInput struct {
	LastSeenAt   time.Time
	LaggingSince *time.Time
	Level        DeliveryLevel
	LastBusyAt   *time.Time
}

// EvaluateMessageNotReceived reports how long the first unreceived message
// has been waiting and whether delivery counts as faulty: the session is
// online (fresh heartbeat) and that message has waited at least minLag.
//
// Delivery levels mirror the message card (deliveryEl):
//   - delivered, agent busy is never a failure;
//   - a message waiting (never delivered) alerts after minLag;
//   - a message delivered to an agent at rest alerts after minLag, counted
//     from the return to rest (LastBusyAt), not from message creation.
//
// A read message cannot arrive here: the receipts already passed it.
func EvaluateMessageNotReceived(in MessageNotReceivedInput, now time.Time, maxOnlineAge, minLag time.Duration) (time.Duration, bool) {
	if in.LastSeenAt.IsZero() || now.Sub(in.LastSeenAt) > maxOnlineAge {
		return 0, false
	}
	if in.LaggingSince == nil {
		return 0, false
	}
	switch in.Level {
	case DeliveryLevelBusy:
		// delivered, agent busy: never a failure; the acknowledgement arrives
		// at the end of the turn.
		return 0, false
	case DeliveryLevelRead:
		// already read: the receipts already passed it.
		return 0, false
	}
	start := *in.LaggingSince
	if in.Level == DeliveryLevelDelivered && in.LastBusyAt != nil && in.LastBusyAt.After(start) {
		// delivered to an agent at rest: count from the return to rest.
		start = *in.LastBusyAt
	}
	lag := now.Sub(start)
	if lag < minLag {
		return 0, false
	}
	return lag, true
}

// PresenceFacts carries the volatile presence facts needed to judge whether a
// session is occupied. The domain never reads a clock: Now is handed in by the
// caller, and the domain does not import ports, so the facts travel as a plain
// struct.
type PresenceFacts struct {
	InTurn        *bool
	ActivityState string
	ActivityAt    *time.Time
	LastSeenAt    time.Time
	// Ended reports whether the session has ended. An ended session's activity
	// never goes stale.
	Ended bool
}

// SessionBusy is the message screen's busy rule: a fresh "working" activity,
// or an in_turn flag whose LastSeenAt is non-zero and within InTurnBusyWindow.
// The pulse alive_busy and the explicit busy presence are not part of this
// rule; the httpapi layer adds them on top when it needs them.
func SessionBusy(f PresenceFacts, now time.Time) bool {
	if NormalizeActivityState(f.ActivityState) == "working" && !activityStale(f, now) {
		return true
	}
	return f.InTurn != nil && *f.InTurn && !f.LastSeenAt.IsZero() &&
		now.Sub(f.LastSeenAt) <= InTurnBusyWindow
}

// activityStale reports whether the activity reference is older than
// ActivityStaleWindow. An ended session is never stale.
func activityStale(f PresenceFacts, now time.Time) bool {
	if f.Ended {
		return false
	}
	ref := f.ActivityAt
	if ref == nil && !f.LastSeenAt.IsZero() {
		t := f.LastSeenAt
		ref = &t
	}
	return ref != nil && now.Sub(*ref) > ActivityStaleWindow
}

// NormalizeActivityState canonicalizes an activity state string shared by the
// domain, the httpapi layer and the app layer.
func NormalizeActivityState(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "travaille":
		return "working"
	case "attend":
		return "waiting"
	case "inactif":
		return "idle"
	case "inconnu":
		return "unknown"
	default:
		return strings.ToLower(strings.TrimSpace(raw))
	}
}
