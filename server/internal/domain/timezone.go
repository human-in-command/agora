package domain

import "time"

// LocationOrUTC returns loc, the instance time zone, or UTC when none is
// configured. The zone is resolved once, at startup (AGORA_TIMEZONE), and passed
// to whatever schedules or displays a local time.
func LocationOrUTC(loc *time.Location) *time.Location {
	if loc == nil {
		return time.UTC
	}
	return loc
}
