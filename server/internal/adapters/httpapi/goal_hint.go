package httpapi

import "agora/server/internal/domain"

// DetectVolatileGoalHint inspects a thread goal and returns a non-blocking hint
// when the text looks like a volatile status log, ticket list, or commit list
// rather than a stable compass. Returns an empty string for normal targeted or
// ongoing goals.
func DetectVolatileGoalHint(goal string) string {
	return domain.DetectVolatileGoalHint(goal)
}
