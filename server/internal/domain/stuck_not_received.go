package domain

import "time"

// Defaults for "message not received" detection (#1039): a session looks
// online while its heartbeat is fresh, and delivery is at fault once its
// thread receipts stay behind a message of its open thread beyond a few
// minutes. Silence itself is never a fault.
const (
	DefaultNotReceivedMaxOnlineAge = 5 * time.Minute
	DefaultNotReceivedMinLag       = 5 * time.Minute
)

// MessageNotReceivedInput captures the durable facts about one open session
// whose thread receipts lag behind a thread message.
type MessageNotReceivedInput struct {
	LastSeenAt   time.Time
	LaggingSince *time.Time
}

// EvaluateMessageNotReceived reports how long the first unreceived message
// has been waiting and whether delivery counts as faulty: the session is
// online (fresh heartbeat) and that message has waited at least minLag.
func EvaluateMessageNotReceived(in MessageNotReceivedInput, now time.Time, maxOnlineAge, minLag time.Duration) (time.Duration, bool) {
	if in.LastSeenAt.IsZero() || now.Sub(in.LastSeenAt) > maxOnlineAge {
		return 0, false
	}
	if in.LaggingSince == nil {
		return 0, false
	}
	lag := now.Sub(*in.LaggingSince)
	if lag < minLag {
		return 0, false
	}
	return lag, true
}
