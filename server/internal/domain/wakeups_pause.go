package domain

import (
	"strconv"
	"strings"
	"time"
)

const (
	// DefaultWakeupsPaused keeps automatic wake-ups active until an owner pauses them.
	DefaultWakeupsPaused = false

	// WakeupResumeOneShotStagger spaces overdue one-shot wake-ups when leaving pause
	// so they fire once without creating a simultaneous burst.
	WakeupResumeOneShotStagger = 10 * time.Second

	// WakeupEndReasonEndedDuringPause records why a recurring wake-up stopped on
	// pause exit because its end time had passed.
	WakeupEndReasonEndedDuringPause = "ended_during_pause"
)

// PausedWakeup holds the scheduling fields of an active wake-up evaluated when
// its owner turns off wake-up pause.
type PausedWakeup struct {
	ID              int64
	FirstFireAt     time.Time
	IntervalSeconds *int
	Days            string
	EndsAt          time.Time
	NextFireAt      time.Time
}

// WakeupResumeActionKind describes how an overdue wake-up is adjusted on pause exit.
type WakeupResumeActionKind string

const (
	WakeupResumeReschedule WakeupResumeActionKind = "reschedule"
	WakeupResumeStop       WakeupResumeActionKind = "stop"
)

// WakeupResumeAction is the deterministic state transition for one overdue wake-up
// when leaving wake-up pause.
type WakeupResumeAction struct {
	ID         int64
	Kind       WakeupResumeActionKind
	NextFireAt *time.Time
	EndReason  string
}

// ComputeNextWakeupFire returns the next occurrence strictly after now for a
// recurring wake-up (fixed interval or ISO-8601 weekday schedule), or nil when
// the wake-up is one-shot or its next occurrence would exceed endsAt.
func ComputeNextWakeupFire(
	firstFireAt time.Time,
	intervalSeconds *int,
	days string,
	endsAt time.Time,
	now time.Time,
	loc *time.Location,
) *time.Time {
	nowUTC := now.UTC()
	endsUTC := endsAt.UTC()

	if intervalSeconds != nil && *intervalSeconds > 0 {
		step := time.Duration(*intervalSeconds) * time.Second
		next := firstFireAt.UTC()
		if !next.After(nowUTC) {
			elapsed := nowUTC.Sub(next)
			jumps := elapsed/step + 1
			next = next.Add(jumps * step)
		}
		if next.After(endsUTC) {
			return nil
		}
		return &next
	}

	if strings.TrimSpace(days) != "" {
		allowed := parseWakeupDayNumbers(days)
		if len(allowed) == 0 {
			return nil
		}
		loc = LocationOrUTC(loc)
		nowLocal := nowUTC.In(loc)
		refLocal := firstFireAt.UTC().In(loc)
		for offset := 0; offset <= 14; offset++ {
			candLocal := time.Date(
				nowLocal.Year(), nowLocal.Month(), nowLocal.Day()+offset,
				refLocal.Hour(), refLocal.Minute(), refLocal.Second(), 0, loc,
			)
			candUTC := candLocal.UTC()
			if !candUTC.After(nowUTC) {
				continue
			}
			if candUTC.After(endsUTC) {
				return nil
			}
			iso := int(candLocal.Weekday())
			if iso == 0 {
				iso = 7
			}
			if allowed[iso] {
				return &candUTC
			}
		}
		return nil
	}

	return nil
}

// PlanWakeupsResume computes the burst-free adjustments to apply atomically when
// an owner transitions wakeups_paused from true to false:
//   - Recurring wake-ups (interval_seconds > 0 or non-empty days) overdue during
//     the pause skip missed occurrences and advance to the next occurrence strictly
//     after now, or stop when ends_at has passed.
//   - One-shot wake-ups overdue during the pause fire once, staggered by 10 seconds
//     starting at now (now + i * 10s).
//   - Wake-ups whose next_fire_at is still strictly in the future are left untouched.
func PlanWakeupsResume(overdue []PausedWakeup, now time.Time, loc *time.Location) []WakeupResumeAction {
	if len(overdue) == 0 {
		return nil
	}
	nowUTC := now.UTC()
	actions := make([]WakeupResumeAction, 0, len(overdue))
	oneShotIdx := 0

	for _, w := range overdue {
		if w.NextFireAt.UTC().After(nowUTC) {
			continue
		}
		isRecurring := (w.IntervalSeconds != nil && *w.IntervalSeconds > 0) || strings.TrimSpace(w.Days) != ""
		if isRecurring {
			next := ComputeNextWakeupFire(w.FirstFireAt, w.IntervalSeconds, w.Days, w.EndsAt, nowUTC, loc)
			if next == nil {
				actions = append(actions, WakeupResumeAction{
					ID:        w.ID,
					Kind:      WakeupResumeStop,
					EndReason: WakeupEndReasonEndedDuringPause,
				})
				continue
			}
			actions = append(actions, WakeupResumeAction{
				ID:         w.ID,
				Kind:       WakeupResumeReschedule,
				NextFireAt: next,
			})
			continue
		}

		staggered := nowUTC.Add(time.Duration(oneShotIdx) * WakeupResumeOneShotStagger)
		oneShotIdx++
		actions = append(actions, WakeupResumeAction{
			ID:         w.ID,
			Kind:       WakeupResumeReschedule,
			NextFireAt: &staggered,
		})
	}
	return actions
}

func parseWakeupDayNumbers(csv string) map[int]bool {
	out := make(map[int]bool)
	for _, part := range strings.Split(csv, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if v, err := strconv.Atoi(part); err == nil && v >= 1 && v <= 7 {
			out[v] = true
		}
	}
	return out
}
