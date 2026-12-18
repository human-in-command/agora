package httpapi

import "agora/server/internal/domain"

// boxDelivery is one session's delivery facts for a thread: its inbox cursor,
// the reads_from floor of the thread, and whether it is occupied.
type boxDelivery struct {
	sessionID int64
	boxUpto   int64
	readsFrom int64
	busy      bool
}

// messageDeliveryFlags returns the "remis" and "busy" flags of one message for
// the thread page, from the read state and the sessions' delivery facts. Each
// session's level comes from domain.MessageDeliveryLevel, the same rule the
// not-received detector applies.
func messageDeliveryFlags(mid int64, isRead bool, boxes []boxDelivery) (delivered, busy bool) {
	delivered = isRead
	if isRead {
		return delivered, false
	}
	for _, br := range boxes {
		level := domain.MessageDeliveryLevel(domain.MessageDeliveryInput{
			MessageID:      mid,
			ReadsFrom:      br.readsFrom,
			InboxMsgCursor: br.boxUpto,
			Busy:           br.busy,
		})
		if level == domain.DeliveryLevelDelivered || level == domain.DeliveryLevelBusy {
			delivered = true
		}
		if level == domain.DeliveryLevelBusy {
			busy = true
		}
	}
	return delivered, busy
}
