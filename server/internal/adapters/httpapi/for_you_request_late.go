package httpapi

import (
	"fmt"
	"time"

	"agora/server/internal/ports"
)

func computeRequestLate(q ports.UIPendingRequest, now time.Time, lateAfterMin int) *string {
	if q.CreatedAt.IsZero() {
		return nil
	}
	waited := int(now.Sub(q.CreatedAt).Minutes())
	threshold := lateAfterMin
	if q.StartedAt != nil && q.ETAMinutes != nil && *q.ETAMinutes > 0 {
		threshold = *q.ETAMinutes
	}
	if waited < threshold {
		return nil
	}
	step := "not received yet"
	if q.StartedAt != nil {
		step = "in progress"
	} else if q.ReceivedAt != nil {
		step = "received, not done"
	}
	late := fmt.Sprintf("%s for %d min after request", step, waited)
	return &late
}
