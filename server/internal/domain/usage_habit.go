package domain

import "time"

// HabitDays is how many earlier days the last hour is compared with, at the same hour. The
// activity minutes are kept seven days, so the seventh day's hour is never whole.
const HabitDays = 6

// LastHourStart is the first minute of the hour that ends with the current minute.
func LastHourStart(now time.Time) time.Time {
	return now.UTC().Truncate(time.Minute).Add(time.Minute - time.Hour)
}

// HabitDaysMeasured returns on how many of the earlier days the same hour is wholly measured,
// `oldest` being the oldest minute kept: before it nothing is known, which is not the same as
// nothing used.
func HabitDaysMeasured(hourStart time.Time, oldest *time.Time) int {
	if oldest == nil {
		return 0
	}
	days := int(hourStart.Sub(*oldest) / (24 * time.Hour))
	return max(0, min(days, HabitDays))
}
