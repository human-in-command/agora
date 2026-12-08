package domain

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"agora/shared/apiv3"
)

// Canonical thread goal staleness thresholds shared by every surface
// (write-time conduct reminders, GET /threads, GET /threads/{id}, welcome
// sheets, and handoff inventories).
const (
	DefaultGoalStaleDays     = 3
	DefaultGoalStaleMessages = 40
)

// CodeNoGoal is returned (HTTP 409) when attempting to confirm a thread that
// does not have a goal set.
const CodeNoGoal apiv3.RefusalCode = "no_goal"

// GoalIsStale reports whether a thread's goal needs review: the thread has a
// non-empty goal, at least DefaultGoalStaleDays have elapsed since reviewedAt,
// and at least DefaultGoalStaleMessages non-system messages have been posted
// since reviewedAt.
func GoalIsStale(goal string, reviewedAt *time.Time, messagesSince int, now time.Time) bool {
	if strings.TrimSpace(goal) == "" || reviewedAt == nil {
		return false
	}
	if messagesSince < DefaultGoalStaleMessages {
		return false
	}
	return now.Sub(*reviewedAt) >= time.Duration(DefaultGoalStaleDays)*24*time.Hour
}

// GoalReviewedAt returns the effective review timestamp of a thread's goal:
// goalReviewedAt when recorded, falling back to createdAt when the thread
// carries a non-empty goal. Returns nil when the thread has no goal.
func GoalReviewedAt(goal string, goalReviewedAt *time.Time, createdAt time.Time) *time.Time {
	if strings.TrimSpace(goal) == "" {
		return nil
	}
	if goalReviewedAt != nil && !goalReviewedAt.IsZero() {
		t := goalReviewedAt.UTC()
		return &t
	}
	if !createdAt.IsZero() {
		t := createdAt.UTC()
		return &t
	}
	return nil
}

// GoalShortDate formats a goal review timestamp as DD/MM in UTC, or returns an
// empty string when reviewedAt is nil or zero.
func GoalShortDate(reviewedAt *time.Time) string {
	if reviewedAt == nil || reviewedAt.IsZero() {
		return ""
	}
	return reviewedAt.UTC().Format("02/01")
}

// ValidateGoal trims and validates a single-line thread goal (1..300 runes).
func ValidateGoal(raw string) (string, error) {
	goal := strings.TrimSpace(raw)
	if n := utf8.RuneCountInString(goal); n < 1 || n > 300 || strings.ContainsAny(goal, "\r\n") {
		return "", InvalidInput(
			apiv3.CodeInvalidField,
			"Thread goal must be a single line between 1 and 300 characters.",
			"Provide a valid goal.",
			apiv3.FieldProblem{Name: "goal", Problem: "must be 1..300 single-line characters"},
		)
	}
	return goal, nil
}

// GoalUpdateDecision holds the pure outcome of setting or confirming a goal.
type GoalUpdateDecision struct {
	TargetGoal string
	OldGoal    string
	Confirmed  bool
}

// DecideGoalUpdate determines whether a goal mutation changes the stored goal
// text or confirms the current goal without rewriting it. Resubmitting the
// unchanged goal produces the same confirmation outcome as confirmOnly=true.
func DecideGoalUpdate(threadID int64, currentGoal, requestedGoal string, confirmOnly bool) (GoalUpdateDecision, error) {
	oldTrimmed := strings.TrimSpace(currentGoal)
	if confirmOnly {
		if oldTrimmed == "" {
			return GoalUpdateDecision{}, Conflict(
				CodeNoGoal,
				"This thread has no goal to confirm.",
				fmt.Sprintf("Set a goal first with `agora goal %d \"<stable deliverable or scope>\"`.", threadID),
			)
		}
		return GoalUpdateDecision{
			TargetGoal: oldTrimmed,
			OldGoal:    oldTrimmed,
			Confirmed:  true,
		}, nil
	}
	validated, err := ValidateGoal(requestedGoal)
	if err != nil {
		return GoalUpdateDecision{}, err
	}
	if oldTrimmed != "" && validated == oldTrimmed {
		return GoalUpdateDecision{
			TargetGoal: oldTrimmed,
			OldGoal:    oldTrimmed,
			Confirmed:  true,
		}, nil
	}
	return GoalUpdateDecision{
		TargetGoal: validated,
		OldGoal:    oldTrimmed,
		Confirmed:  false,
	}, nil
}

// ThreadGoalResult captures the durable outcome of setting or confirming a
// thread goal.
type ThreadGoalResult struct {
	ThreadID        int64
	Subject         string
	State           string
	Goal            string
	Confirmed       bool
	ReviewedAt      time.Time
	ReviewedBy      string
	SystemMessageID int64
}
