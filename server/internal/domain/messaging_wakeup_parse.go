package domain

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"agora/shared/apiv3"
)

// Low-level wake-up parsing: clocks, timestamps, weekdays and flexible durations.

func parseClockHHMM(raw string) (int, int, bool) {
	m := wakeupClockRE.FindStringSubmatch(strings.TrimSpace(raw))
	if m == nil {
		return 0, 0, false
	}
	h, err1 := strconv.Atoi(m[1])
	if err1 != nil || h < 0 || h > 23 {
		return 0, 0, false
	}
	minStr := m[2]
	if minStr == "" {
		minStr = m[3]
	}
	mi := 0
	if minStr != "" {
		var err2 error
		mi, err2 = strconv.Atoi(minStr)
		if err2 != nil || mi < 0 || mi > 59 {
			return 0, 0, false
		}
	}
	return h, mi, true
}

func parseWakeupAtTimestamp(raw string, loc *time.Location, nowLocal time.Time) (time.Time, bool) {
	if ts, err := time.Parse(time.RFC3339, raw); err == nil {
		return ts.UTC(), true
	}
	for _, layout := range []string{"2006-01-02 15:04", "2006-01-02T15:04", "2006-01-02 15:04:05"} {
		if ts, err := time.ParseInLocation(layout, raw, loc); err == nil {
			return ts.UTC(), true
		}
	}
	// Support "YYYY-MM-DD <clock>" and "DD/MM[/YYYY] <clock>" (including 9h / 14h30).
	if parts := strings.Fields(raw); len(parts) == 2 {
		if ts, ok := parseDatedClock(parts[0], parts[1], loc, nowLocal); ok {
			return ts, true
		}
	}
	return time.Time{}, false
}

// parseDatedClock combines a date ("YYYY-MM-DD" or "DD/MM[/YYYY]") with a clock
// time; a slash date without year rolls to next year when already past.
func parseDatedClock(dateRaw, clockRaw string, loc *time.Location, nowLocal time.Time) (time.Time, bool) {
	h, mi, ok := parseClockHHMM(clockRaw)
	if !ok {
		return time.Time{}, false
	}
	if d, err := time.ParseInLocation("2006-01-02", dateRaw, loc); err == nil {
		cand := time.Date(d.Year(), d.Month(), d.Day(), h, mi, 0, 0, loc)
		return cand.UTC(), true
	}
	if !strings.Contains(dateRaw, "/") {
		return time.Time{}, false
	}
	dm := strings.Split(dateRaw, "/")
	if len(dm) != 2 && len(dm) != 3 {
		return time.Time{}, false
	}
	day, err1 := strconv.Atoi(dm[0])
	mo, err2 := strconv.Atoi(dm[1])
	yr := nowLocal.Year()
	explicitYear := false
	err3 := error(nil)
	if len(dm) == 3 {
		yr, err3 = strconv.Atoi(dm[2])
		explicitYear = true
	}
	if err1 != nil || err2 != nil || err3 != nil || day < 1 || day > 31 || mo < 1 || mo > 12 {
		return time.Time{}, false
	}
	cand := time.Date(yr, time.Month(mo), day, h, mi, 0, 0, loc)
	if !explicitYear && !cand.After(nowLocal) {
		cand = cand.AddDate(1, 0, 0)
	}
	return cand.UTC(), true
}

func parseWakeupUntil(raw string, loc *time.Location, nowLocal, nowUTC time.Time) (time.Time, bool) {
	if ts, err := time.Parse(time.RFC3339, raw); err == nil {
		return ts.UTC(), true
	}
	for _, layout := range []string{"2006-01-02 15:04", "2006-01-02T15:04", "2006-01-02 15:04:05"} {
		if ts, err := time.ParseInLocation(layout, raw, loc); err == nil {
			return ts.UTC(), true
		}
	}
	if ts, err := time.ParseInLocation("2006-01-02", raw, loc); err == nil {
		endOfDay := time.Date(ts.Year(), ts.Month(), ts.Day(), 23, 59, 59, 0, loc)
		return endOfDay.UTC(), true
	}
	// Bare durations such as "3h" or "1h30" (without ':', '/', or '-') take
	// precedence over clock times in 'until', while colon times such as "18:00"
	// resolve to the next matching wall-clock time.
	if !strings.ContainsAny(raw, ":/-") {
		if dur, err := parseFlexibleDuration(raw); err == nil && dur > 0 {
			return nowUTC.Add(dur), true
		}
	}
	if h, m, ok := parseClockHHMM(raw); ok {
		cand := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), h, m, 0, 0, loc)
		if !cand.After(nowLocal) {
			cand = cand.AddDate(0, 0, 1)
		}
		return cand.UTC(), true
	}
	if dur, err := parseFlexibleDuration(raw); err == nil && dur > 0 {
		return nowUTC.Add(dur), true
	}
	return time.Time{}, false
}

func isoWeekday(wd time.Weekday) int {
	if wd == time.Sunday {
		return 7
	}
	return int(wd)
}

func parseWakeupWeekdays(raw string) (string, map[int]bool, *Refusal) {
	// ISO-8601 weekday numbers: 1=Monday .. 7=Sunday.
	nameToDay := map[string]int{
		"1": 1, "mon": 1, "monday": 1, "lun": 1, "lundi": 1,
		"2": 2, "tue": 2, "tuesday": 2, "mar": 2, "mardi": 2,
		"3": 3, "wed": 3, "wednesday": 3, "mer": 3, "mercredi": 3,
		"4": 4, "thu": 4, "thursday": 4, "jeu": 4, "jeudi": 4,
		"5": 5, "fri": 5, "friday": 5, "ven": 5, "vendredi": 5,
		"6": 6, "sat": 6, "saturday": 6, "sam": 6, "samedi": 6,
		"7": 7, "sun": 7, "sunday": 7, "dim": 7, "dimanche": 7,
	}
	groups := map[string][]int{
		"weekdays": {1, 2, 3, 4, 5},
		"weekend":  {6, 7},
		"daily":    {1, 2, 3, 4, 5, 6, 7},
	}
	allowed := make(map[int]bool)
	for _, token := range strings.Split(raw, ",") {
		t := strings.TrimSpace(strings.ToLower(token))
		if t == "" {
			continue
		}
		if days, ok := groups[t]; ok {
			for _, d := range days {
				allowed[d] = true
			}
			continue
		}
		d, ok := nameToDay[t]
		if !ok {
			return "", nil, InvalidInput(
				apiv3.CodeInvalidField,
				fmt.Sprintf("Unknown weekday %q in 'every'.", token),
				"Use comma-separated weekdays such as 'mon,thu', or 'weekdays', 'weekend', 'daily'.",
				apiv3.FieldProblem{Name: "every", Problem: "contains an unknown weekday"},
			)
		}
		allowed[d] = true
	}
	if len(allowed) == 0 {
		return "", nil, InvalidInput(
			apiv3.CodeInvalidField,
			"Weekday list 'every' cannot be empty.",
			"Provide at least one weekday such as 'mon,thu'.",
			apiv3.FieldProblem{Name: "every", Problem: "must contain at least one weekday"},
		)
	}
	sorted := make([]int, 0, len(allowed))
	for d := range allowed {
		sorted = append(sorted, d)
	}
	sort.Ints(sorted)
	parts := make([]string, len(sorted))
	for i, d := range sorted {
		parts[i] = strconv.Itoa(d)
	}
	return strings.Join(parts, ","), allowed, nil
}

type wakeupDurationUnit struct {
	suffix  string
	seconds int64
	isHour  bool
}

// Ordered longest-first so multi-letter units match before their prefixes.
var wakeupDurationUnits = []wakeupDurationUnit{
	{"minutes", 60, false}, {"minute", 60, false}, {"mins", 60, false}, {"min", 60, false}, {"mn", 60, false},
	{"hours", 3600, true}, {"hour", 3600, true}, {"hrs", 3600, true}, {"hr", 3600, true},
	{"months", 30 * 86400, false}, {"month", 30 * 86400, false}, {"mois", 30 * 86400, false}, {"mos", 30 * 86400, false}, {"mo", 30 * 86400, false},
	{"weeks", 7 * 86400, false}, {"week", 7 * 86400, false}, {"wks", 7 * 86400, false}, {"wk", 7 * 86400, false}, {"sem", 7 * 86400, false},
	{"years", 365 * 86400, false}, {"year", 365 * 86400, false}, {"yrs", 365 * 86400, false}, {"yr", 365 * 86400, false},
	{"ans", 365 * 86400, false}, {"an", 365 * 86400, false},
	{"days", 86400, false}, {"day", 86400, false},
	{"y", 365 * 86400, false}, {"a", 365 * 86400, false},
	{"m", 60, false}, {"h", 3600, true}, {"j", 86400, false}, {"d", 86400, false}, {"w", 7 * 86400, false},
}

// matchDurationUnit matches the duration unit starting at s[i]; it returns the
// index after the unit, its seconds, whether it is the hour unit, and whether a
// unit matched at all.
func matchDurationUnit(s string, i int) (next int, unitSec int64, isHour, matched bool) {
	rest := s[i:]
	for _, u := range wakeupDurationUnits {
		if !strings.HasPrefix(rest, u.suffix) {
			continue
		}
		// Ensure the next character after the unit is either end-of-string or a digit.
		nextIdx := i + len(u.suffix)
		if nextIdx < len(s) && (s[nextIdx] < '0' || s[nextIdx] > '9') {
			continue
		}
		return nextIdx, u.seconds, u.isHour, true
	}
	return i, 0, false, false
}

func parseFlexibleDuration(raw string) (time.Duration, error) {
	s := strings.ReplaceAll(strings.TrimSpace(strings.ToLower(raw)), " ", "")
	if s == "" {
		return 0, fmt.Errorf("empty duration")
	}
	var totalSec int64
	i := 0
	prevWasHour := false
	for i < len(s) {
		// Parse leading digits.
		numStart := i
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		if i == numStart {
			return 0, fmt.Errorf("invalid duration %q", raw)
		}
		n, err := strconv.ParseInt(s[numStart:i], 10, 64)
		if err != nil {
			return 0, fmt.Errorf("invalid duration %q: %w", raw, err)
		}
		// Bare trailing 1..2 digit minutes immediately after an hour unit (e.g. "1h30").
		if i == len(s) {
			if prevWasHour && (i-numStart) <= 2 {
				totalSec += n * 60
				break
			}
			return 0, fmt.Errorf("missing unit in duration %q", raw)
		}
		// Match unit suffix (longest match first).
		next, unitSec, isHour, matched := matchDurationUnit(s, i)
		if !matched {
			return 0, fmt.Errorf("unknown unit in duration %q", raw)
		}
		totalSec += n * unitSec
		i = next
		prevWasHour = isHour
	}
	if totalSec < minWakeupIntervalSec {
		return 0, fmt.Errorf("duration %q is below minimum %ds", raw, minWakeupIntervalSec)
	}
	return time.Duration(totalSec) * time.Second, nil
}
