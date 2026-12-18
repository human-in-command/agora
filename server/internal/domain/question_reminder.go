package domain

import "time"

// Reminder delays offered on a question card. The list is closed.
const (
	ReminderDelayHour = "1h"
	ReminderDelayDay  = "1d"
	ReminderDelayWeek = "1w"
)

// ReminderRank is where a question card stands for one person at a given time.
type ReminderRank string

const (
	// ReminderRankNormal: no reminder; the card sits in the pile by age.
	ReminderRankNormal ReminderRank = "normal"
	// ReminderRankHidden: a reminder in the future; the card is out of the pile.
	ReminderRankHidden ReminderRank = "hidden"
	// ReminderRankTop: the reminder time has passed; the card goes first.
	ReminderRankTop ReminderRank = "top"
)

// ReminderDelayDuration returns the duration of a delay key and whether the key
// belongs to the closed list.
func ReminderDelayDuration(delay string) (time.Duration, bool) {
	switch delay {
	case ReminderDelayHour:
		return time.Hour, true
	case ReminderDelayDay:
		return 24 * time.Hour, true
	case ReminderDelayWeek:
		return 7 * 24 * time.Hour, true
	}
	return 0, false
}

// ReminderRankAt computes the rank of a card from its reminder time.
func ReminderRankAt(remindAt *time.Time, now time.Time) ReminderRank {
	if remindAt == nil {
		return ReminderRankNormal
	}
	if remindAt.After(now) {
		return ReminderRankHidden
	}
	return ReminderRankTop
}
