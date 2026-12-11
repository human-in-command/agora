package domain

import (
	"math"
	"sort"
	"time"
)

const (
	quotaLongerThanWeek = 8 * 24 * time.Hour
	quotaMonthMinReach  = 24 * time.Hour
)

// QuotaMonthStart returns when the running period of a window longer than a week began:
// the last reset seen in its readings, or else a month before the next one. Nil for a
// shorter window. The length of the window decides, never who sells it.
func QuotaMonthStart(window string, readings []QuotaReading) *time.Time {
	switch NormalizeQuotaWindow(window) {
	case "month", "cycle":
	default:
		return nil
	}
	if len(readings) == 0 {
		return nil
	}
	last := readings[len(readings)-1]
	if last.ResetsAt == nil {
		return nil
	}
	start := monthBefore(*last.ResetsAt)
	for i := len(readings) - 2; i >= 0; i-- {
		if r := readings[i].ResetsAt; r != nil && !r.After(last.At) {
			if r.After(start) {
				start = *r
			}
			break
		}
	}
	if last.ResetsAt.Sub(start) < quotaLongerThanWeek {
		return nil
	}
	return &start
}

// QuotaPeriodReadings returns the readings of the running period alone: those that await
// the same reset as the last one.
func QuotaPeriodReadings(readings []QuotaReading) []QuotaReading {
	var out []QuotaReading
	for _, r := range readings {
		end := readings[len(readings)-1].ResetsAt
		if r.ResetsAt != nil && end != nil && r.ResetsAt.Sub(*end).Abs() < time.Hour {
			out = append(out, r)
		}
	}
	return out
}

// monthBefore is the same day of the month before, or its last day when it is shorter.
func monthBefore(t time.Time) time.Time {
	before := t.AddDate(0, -1, 0)
	if before.Day() != t.Day() {
		before = before.AddDate(0, 0, -before.Day())
	}
	return before
}

// dayPaces returns two paces at t, in points per hour: that of the last seven days without
// the busiest of them, and that of the last day.
func (b quotaBurn) dayPaces(t time.Time, usual float64) (calm, lastDay float64) {
	const day = 24 * time.Hour
	from := t.Add(-quotaUsualSpan)
	if from.Before(b.at[0]) {
		from = b.at[0]
	}
	busiest := 0.0
	for end := t; !end.Add(-day).Before(from); end = end.Add(-time.Hour) {
		busiest = math.Max(busiest, b.until(end)-b.until(end.Add(-day)))
	}
	lastDay = (b.until(t) - b.until(t.Add(-day))) / day.Hours()
	rest := t.Sub(from).Hours() - day.Hours()
	if rest <= 0 {
		return usual, lastDay
	}
	return math.Max(0, (b.until(t)-b.until(from)-busiest)/rest), lastDay
}

// ForecastMonth projects a window longer than a week to its reset. A month is rarely known
// three times over, so this one goes to the end with the history it has: the pace of the
// last seven days, between the misses that pace would have made earlier over the longest
// stretch the history can check. One day alone does not make a month: the slow case leaves
// out the busiest day of the week, the fast one keeps the pace of the last day. They widen in proportion to the time left, so a short
// history gives a wide range rather than a figure that moves every day. `readings` are
// sorted from oldest to newest.
func ForecastMonth(readings []QuotaReading, now time.Time) *QuotaForecast {
	last, full := lastReading(readings, now)
	if full || last == nil {
		return fullForecast(last)
	}
	b := newQuotaBurn(readings)
	recent, usual := b.paces(last.At)
	f := &QuotaForecast{Verdict: QuotaUnknown, RecentPace: recent, UsualPace: usual}
	goal := last.ResetsAt.Sub(last.At)
	reach := (last.At.Sub(b.at[0]) - quotaWarmUp) / quotaSpansPerGoal
	if reach > goal {
		reach = goal
	}
	if reach < quotaMonthMinReach {
		return f
	}
	var misses []float64
	for t := b.at[0].Add(quotaWarmUp); !t.Add(reach).After(last.At); t = t.Add(time.Hour) {
		_, then := b.paces(t)
		misses = append(misses, (b.until(t.Add(reach))-b.until(t))/reach.Hours()-then)
	}
	sort.Float64s(misses)
	slow := math.Max(0, usual+math.Min(0, quantile(misses, quotaMarginLow)))
	fast := usual + math.Max(0, quantile(misses, quotaMarginHigh))
	calm, last24 := b.dayPaces(last.At, usual)
	slow, fast = math.Min(slow, calm), math.Max(fast, last24)
	f.Points = []QuotaForecastPoint{
		{At: last.At, Low: last.Utilization, Mid: last.Utilization, High: last.Utilization},
		{At: *last.ResetsAt,
			Low:  last.Utilization + slow*goal.Hours(),
			Mid:  last.Utilization + usual*goal.Hours(),
			High: last.Utilization + readingRounding(readings) + fast*goal.Hours()},
	}
	f.conclude(true)
	return f
}
