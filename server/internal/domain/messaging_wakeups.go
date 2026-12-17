package domain

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"agora/shared/apiv3"
)

// Wake-up scheduling: bodies, clock parsing and recurrence specs.

// Wakeup represents a scheduled thread reminder persisted in PostgreSQL.
type Wakeup struct {
	ID                 int64
	ThreadID           int64
	Number             int
	Body               string
	FirstFireAt        time.Time
	IntervalSeconds    *int
	Days               string
	EndsAt             time.Time
	NextFireAt         *time.Time
	FireCount          int
	LastFiredAt        *time.Time
	LastMessageID      *int64
	LastDeliveredCount *int
	SetByAgent         int64
	SetBySession       *int64
	SetByName          string
	SetByMachine       string
	SetAt              time.Time
	State              string
	EndReason          string
	FinishedAt         *time.Time
}

// SetByHandle returns the canonical handle of the agent that scheduled this wakeup.
func (w Wakeup) SetByHandle() string {
	if w.SetByName == "" {
		return ""
	}
	if w.SetByMachine == "" {
		return w.SetByName
	}
	return w.SetByName + "@" + w.SetByMachine
}

// ValidateWakeupBody checks that a wakeup reminder body satisfies schema bounds.
func ValidateWakeupBody(raw string) (string, *Refusal) {
	body := strings.TrimSpace(raw)
	n := utf8.RuneCountInString(body)
	if n < 1 || n > maxWakeupBodyLen {
		return "", InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("Wakeup body must be between 1 and %d characters.", maxWakeupBodyLen),
			"Provide a non-empty reminder body.",
			apiv3.FieldProblem{Name: "body", Problem: fmt.Sprintf("must be between 1 and %d characters", maxWakeupBodyLen)},
		)
	}
	return body, nil
}

// WakeupScheduleSpec holds all supported wakeup scheduling inputs from both
// the CLI and the web UI (relative delay, wall-clock time-of-day, timestamp,
// weekday recurrence, interval recurrence, end timestamp/duration, or count).
type WakeupScheduleSpec struct {
	In            string
	To            string
	At            string
	Every         string
	EveryInterval string
	Until         string
	Times         *int
	// Location is the zone of the times of day, dates and weekdays above (nil: UTC).
	Location *time.Location
}

// WakeupScheduleResult holds the resolved wakeup schedule ready for storage or preview.
type WakeupScheduleResult struct {
	FirstFireAt     time.Time
	IntervalSeconds *int
	Days            string
	EndsAt          time.Time
	Count           int
}

// ParseWakeupSchedule computes the first fire time, optional recurring interval,
// and end time for a wakeup relative to now.
func ParseWakeupSchedule(inRaw, atRaw, everyIntervalRaw, untilRaw string, now time.Time) (time.Time, *int, time.Time, *Refusal) {
	res, ref := ParseWakeupScheduleSpec(WakeupScheduleSpec{
		In:            inRaw,
		At:            atRaw,
		EveryInterval: everyIntervalRaw,
		Until:         untilRaw,
	}, now)
	if ref != nil {
		return time.Time{}, nil, time.Time{}, ref
	}
	return res.FirstFireAt, res.IntervalSeconds, res.EndsAt, nil
}

// ParseWakeupScheduleSpec resolves a full wakeup schedule including time-of-day
// (`to`), weekday recurrence (`every`), and occurrence counts (`times`).
func ParseWakeupScheduleSpec(spec WakeupScheduleSpec, now time.Time) (WakeupScheduleResult, *Refusal) {
	inStr := strings.TrimSpace(spec.In)
	toStr := strings.TrimSpace(spec.To)
	atStr := strings.TrimSpace(spec.At)
	everyStr := strings.TrimSpace(spec.Every)
	everyIntervalStr := strings.TrimSpace(spec.EveryInterval)
	untilStr := strings.TrimSpace(spec.Until)

	loc := LocationOrUTC(spec.Location)
	nowUTC := now.UTC()
	nowLocal := nowUTC.In(loc)

	var (
		daysCSV     string
		allowedDays map[int]bool
	)
	if everyStr != "" {
		if everyIntervalStr != "" {
			return WakeupScheduleResult{}, InvalidInput(
				apiv3.CodeInvalidField,
				"Specify either 'every' (weekdays) or 'every_interval' (duration), not both.",
				"Provide only one recurrence mode.",
			)
		}
		var ref *Refusal
		daysCSV, allowedDays, ref = parseWakeupWeekdays(everyStr)
		if ref != nil {
			return WakeupScheduleResult{}, ref
		}
	}

	firstCount := 0
	if inStr != "" {
		firstCount++
	}
	if toStr != "" {
		firstCount++
	}
	if atStr != "" {
		firstCount++
	}
	if firstCount == 0 {
		return WakeupScheduleResult{}, InvalidInput(
			apiv3.CodeInvalidField,
			"Wakeup requires one of 'in' (relative delay), 'to' (time of day), or 'at' (timestamp).",
			"Provide 'in' (for example '30m'), 'to' (for example '09:00'), or 'at' (RFC3339 or 'YYYY-MM-DD HH:MM').",
			apiv3.FieldProblem{Name: "in", Problem: "is required when 'to' and 'at' are omitted"},
		)
	}
	if firstCount > 1 {
		return WakeupScheduleResult{}, InvalidInput(
			apiv3.CodeInvalidField,
			"Specify only one of 'in', 'to', or 'at'.",
			"Provide a single first due time.",
		)
	}
	if daysCSV != "" && toStr == "" && atStr == "" {
		return WakeupScheduleResult{}, InvalidInput(
			apiv3.CodeInvalidField,
			"Weekday recurrence ('every') requires a time of day ('to').",
			"Provide 'to' such as '09:00' alongside 'every'.",
			apiv3.FieldProblem{Name: "to", Problem: "is required when 'every' is set"},
		)
	}

	firstFire, ref := wakeupFirstFire(inStr, toStr, atStr, allowedDays, loc, nowUTC, nowLocal)
	if ref != nil {
		return WakeupScheduleResult{}, ref
	}
	intervalSec, ref := wakeupInterval(everyIntervalStr)
	if ref != nil {
		return WakeupScheduleResult{}, ref
	}
	recurring := intervalSec != nil || daysCSV != ""
	if untilStr != "" && spec.Times != nil {
		return WakeupScheduleResult{}, InvalidInput(
			apiv3.CodeInvalidField,
			"Specify either 'until' or 'times', not both.",
			"Provide only one end condition for a recurring wakeup.",
		)
	}
	endsAt, count, ref := wakeupEndsAndCount(spec, untilStr, firstFire, intervalSec, allowedDays, loc, nowUTC, nowLocal, recurring)
	if ref != nil {
		return WakeupScheduleResult{}, ref
	}

	return WakeupScheduleResult{
		FirstFireAt:     firstFire,
		IntervalSeconds: intervalSec,
		Days:            daysCSV,
		EndsAt:          endsAt,
		Count:           count,
	}, nil
}

// wakeupFirstFire resolves the first fire time from exactly one of 'in', 'to'
// or 'at'.
func wakeupFirstFire(inStr, toStr, atStr string, allowedDays map[int]bool, loc *time.Location, nowUTC, nowLocal time.Time) (time.Time, *Refusal) {
	switch {
	case inStr != "":
		dur, err := parseFlexibleDuration(inStr)
		if err != nil || int(dur.Seconds()) < minWakeupIntervalSec {
			return time.Time{}, InvalidInput(
				apiv3.CodeInvalidField,
				fmt.Sprintf("Invalid relative delay %q (minimum %ds).", inStr, minWakeupIntervalSec),
				"Use a positive duration of at least 1 minute such as '30m', '1h30', '2h', '1d', '2w', '6mo', or '2y'.",
				apiv3.FieldProblem{Name: "in", Problem: "must be a valid duration of at least 60s"},
			)
		}
		return nowUTC.Add(dur), nil
	case toStr != "":
		hour, minute, ok := parseClockHHMM(toStr)
		if !ok {
			return time.Time{}, InvalidInput(
				apiv3.CodeInvalidField,
				fmt.Sprintf("Invalid time of day %q.", toStr),
				"Use 24-hour HH:MM format such as '09:00' or '14:30'.",
				apiv3.FieldProblem{Name: "to", Problem: "must be HH:MM"},
			)
		}
		cand := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), hour, minute, 0, 0, loc)
		if !cand.After(nowLocal) {
			cand = cand.AddDate(0, 0, 1)
		}
		if len(allowedDays) > 0 {
			for i := 0; i < 7; i++ {
				if allowedDays[isoWeekday(cand.Weekday())] {
					break
				}
				cand = cand.AddDate(0, 0, 1)
			}
		}
		return cand.UTC(), nil
	default:
		parsed, ok := parseWakeupAtTimestamp(atStr, loc, nowLocal)
		if !ok {
			return time.Time{}, InvalidInput(
				apiv3.CodeInvalidField,
				fmt.Sprintf("Invalid timestamp %q.", atStr),
				"Use an RFC3339 timestamp or 'YYYY-MM-DD HH:MM'.",
				apiv3.FieldProblem{Name: "at", Problem: "must be a valid timestamp"},
			)
		}
		return parsed.UTC(), nil
	}
}

// wakeupInterval parses the 'every_interval' recurrence duration.
func wakeupInterval(everyIntervalStr string) (*int, *Refusal) {
	if everyIntervalStr == "" {
		return nil, nil
	}
	dur, err := parseFlexibleDuration(everyIntervalStr)
	if err != nil || int(dur.Seconds()) < minWakeupIntervalSec {
		return nil, InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("Recurring interval must be at least %d seconds.", minWakeupIntervalSec),
			"Provide a duration of at least '1m' for every_interval.",
			apiv3.FieldProblem{Name: "every_interval", Problem: "must be at least 60s"},
		)
	}
	sec := int(dur.Seconds())
	return &sec, nil
}

// wakeupEndsAndCount resolves the end time and occurrence count from 'times'
// or 'until'.
func wakeupEndsAndCount(spec WakeupScheduleSpec, untilStr string, firstFire time.Time, intervalSec *int, allowedDays map[int]bool, loc *time.Location, nowUTC, nowLocal time.Time, recurring bool) (time.Time, int, *Refusal) {
	if spec.Times != nil {
		return wakeupEndsByTimes(*spec.Times, firstFire, intervalSec, allowedDays, loc, recurring)
	}
	if untilStr != "" {
		return wakeupEndsByUntil(untilStr, firstFire, intervalSec, allowedDays, loc, nowUTC, nowLocal)
	}
	if recurring {
		return time.Time{}, 0, InvalidInput(
			apiv3.CodeInvalidField,
			"A recurring wakeup requires 'until' or 'times' to bound its schedule.",
			"Specify an end date/duration in 'until' or an occurrence count in 'times'.",
			apiv3.FieldProblem{Name: "until", Problem: "is required when recurring without 'times'"},
		)
	}
	return firstFire, 1, nil
}

// wakeupEndsByTimes bounds the schedule by an occurrence count.
func wakeupEndsByTimes(timesVal int, firstFire time.Time, intervalSec *int, allowedDays map[int]bool, loc *time.Location, recurring bool) (time.Time, int, *Refusal) {
	if timesVal < 1 || timesVal > maxWakeupTimes {
		return time.Time{}, 0, InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("Occurrence count 'times' must be between 1 and %d.", maxWakeupTimes),
			"Provide a valid positive integer for 'times'.",
			apiv3.FieldProblem{Name: "times", Problem: fmt.Sprintf("must be between 1 and %d", maxWakeupTimes)},
		)
	}
	if !recurring && timesVal > 1 {
		return time.Time{}, 0, InvalidInput(
			apiv3.CodeInvalidField,
			"A repetition ('every' or 'every_interval') is required when 'times' > 1.",
			"Specify 'every' or 'every_interval' alongside 'times'.",
			apiv3.FieldProblem{Name: "times", Problem: "requires a recurrence"},
		)
	}
	endsAt := firstFire
	if intervalSec != nil {
		endsAt = firstFire.Add(time.Duration(timesVal-1) * time.Duration(*intervalSec) * time.Second)
	} else if len(allowedDays) > 0 {
		cur := firstFire.In(loc)
		seen := 1
		for seen < timesVal {
			cur = cur.AddDate(0, 0, 1)
			if allowedDays[isoWeekday(cur.Weekday())] {
				seen++
			}
		}
		endsAt = cur.UTC()
	}
	return endsAt, timesVal, nil
}

// wakeupEndsByUntil bounds the schedule by an end time and derives the count.
func wakeupEndsByUntil(untilStr string, firstFire time.Time, intervalSec *int, allowedDays map[int]bool, loc *time.Location, nowUTC, nowLocal time.Time) (time.Time, int, *Refusal) {
	parsedEnd, ok := parseWakeupUntil(untilStr, loc, nowLocal, nowUTC)
	if !ok {
		return time.Time{}, 0, InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("Invalid 'until' value %q.", untilStr),
			"Provide an RFC3339 timestamp, date ('YYYY-MM-DD'), time ('HH:MM'), or positive duration for 'until'.",
			apiv3.FieldProblem{Name: "until", Problem: "must be a valid timestamp, date, or positive duration"},
		)
	}
	endsAt := parsedEnd.UTC()
	if endsAt.Before(firstFire) {
		return time.Time{}, 0, InvalidInput(
			apiv3.CodeInvalidField,
			"Wakeup end time cannot be earlier than the first fire time.",
			"Set 'until' to a time at or after the first fire time.",
			apiv3.FieldProblem{Name: "until", Problem: "must be >= first_fire_at"},
		)
	}
	count := 1
	if intervalSec != nil {
		count = int(endsAt.Sub(firstFire)/(time.Duration(*intervalSec)*time.Second)) + 1
	} else if len(allowedDays) > 0 {
		cur := firstFire.In(loc)
		c := 0
		for !cur.UTC().After(endsAt) && c < maxWakeupTimes {
			if allowedDays[isoWeekday(cur.Weekday())] {
				c++
			}
			cur = cur.AddDate(0, 0, 1)
		}
		if c > 0 {
			count = c
		}
	}
	return endsAt, count, nil
}
