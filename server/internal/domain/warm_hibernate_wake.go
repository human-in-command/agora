package domain

import "time"

// MessageWakesHibernatedSession reports whether a message posted in a thread
// wakes a hibernated session. A human message always wakes it. An agent message
// wakes it only when it asks the session something: a request addressed to the
// session (or to its agent), or a reply to one of its messages. A default reply
// target is not a reply the author chose, so it does not count.
func MessageWakesHibernatedSession(humanAuthor bool, msg Message, sessionID, agentID int64, replyParentSession *int64) bool {
	if humanAuthor {
		return true
	}
	if replyParentSession != nil && !msg.ReplyToDefaulted && *replyParentSession == sessionID {
		return true
	}
	for _, rs := range msg.RequestStatuses {
		if rs.SessionID != nil {
			if *rs.SessionID == sessionID {
				return true
			}
			continue
		}
		if agentID > 0 && rs.AgentID == agentID {
			return true
		}
	}
	return false
}

// QuotaWindowsExhausted reports whether a subscription has an active quota
// window at the wall. A window past its reset is empty again; a window without
// a measure does not count as exhausted.
func QuotaWindowsExhausted(windows []QuotaWindow, now time.Time) bool {
	for _, w := range windows {
		if w.Utilization == nil {
			continue
		}
		if w.ResetsAt != nil && !w.ResetsAt.After(now) {
			continue
		}
		if *w.Utilization >= WallThreshold {
			return true
		}
	}
	return false
}

// ToolOutOfCredit reports whether every subscription serving a tool is
// exhausted. groups holds the quota windows of each such subscription. Without
// any subscription serving the tool it is not out of credit: the launch checks
// refuse that case on their own.
func ToolOutOfCredit(groups [][]QuotaWindow, now time.Time) bool {
	if len(groups) == 0 {
		return false
	}
	for _, g := range groups {
		if !QuotaWindowsExhausted(g, now) {
			return false
		}
	}
	return true
}
