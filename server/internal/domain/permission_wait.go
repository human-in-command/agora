package domain

import (
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// Permission wait cards: a session blocked on a tool permission for longer
// than a threshold gets one "For You" card per blockage. The rules below are
// pure (no database, clock or network).
const (
	// ActionTypePermissionWait is the actions.type of a permission wait card.
	// Cards live in the actions table but are never claimed by connectors and
	// never expired by the orphan-action sweeper.
	ActionTypePermissionWait = "permission_wait"

	// PermissionWaitDefaultThreshold is how long a blockage must last before a
	// card is created.
	PermissionWaitDefaultThreshold = 10 * time.Minute

	PermissionToolMaxRunes        = 60
	PermissionDescriptionMaxRunes = 500
)

// PermissionDetails are the activity details that denote a permission wait.
var PermissionDetails = []string{"permission prompt", "sandbox request"}

var permissionControlChars = regexp.MustCompile(`[\x00-\x08\x0b-\x1f\x7f]`)

// PermissionBlock is the optional `permission` block of an activity report: the
// requested tool and what it would do. It is conversation content: it only
// serves the card, shown to the session owner, and is erased when the card
// closes.
type PermissionBlock struct {
	Tool        string
	Description string
}

// IsEmpty reports whether the block carries neither tool nor description.
func (p *PermissionBlock) IsEmpty() bool {
	return p == nil || (p.Tool == "" && p.Description == "")
}

func cleanPermissionText(v string, max int) string {
	v = strings.TrimSpace(permissionControlChars.ReplaceAllString(v, " "))
	if v == "" {
		return ""
	}
	if utf8.RuneCountInString(v) <= max {
		return v
	}
	r := []rune(v)
	return string(r[:max-1]) + "…"
}

// NewPermissionBlock normalizes the tool and description of an activity
// permission block. It never refuses: a long description is cut, control
// characters are replaced. It returns nil when both fields are empty.
func NewPermissionBlock(tool, description string) *PermissionBlock {
	p := &PermissionBlock{
		Tool:        cleanPermissionText(tool, PermissionToolMaxRunes),
		Description: cleanPermissionText(description, PermissionDescriptionMaxRunes),
	}
	if p.IsEmpty() {
		return nil
	}
	return p
}

// PermissionBlockKey returns the key (the start of the wait, RFC 3339 UTC) of
// the permission blockage the activity describes, or "" when the session is not
// waiting for a permission or the start of the wait is unknown.
func PermissionBlockKey(state, detail string, since *time.Time, perm *PermissionBlock) string {
	if state != "waiting" || since == nil || since.IsZero() {
		return ""
	}
	isPermission := !perm.IsEmpty()
	for _, d := range PermissionDetails {
		if strings.EqualFold(strings.TrimSpace(detail), d) {
			isPermission = true
		}
	}
	if !isPermission {
		return ""
	}
	return since.UTC().Format(time.RFC3339Nano)
}

// IsPermissionWaitActivity reports whether a stored activity state and detail
// denote a permission wait (without any permission block).
func IsPermissionWaitActivity(state, detail string) bool {
	if state != "waiting" {
		return false
	}
	for _, d := range PermissionDetails {
		if strings.EqualFold(strings.TrimSpace(detail), d) {
			return true
		}
	}
	return false
}

// OpenPermissionWait is the open card of a session, as the decision needs it.
type OpenPermissionWait struct {
	ID             int64
	Key            string
	HasDescription bool
}

// PermissionWaitLongEnough reports whether the blockage starting at key has
// lasted at least threshold.
func PermissionWaitLongEnough(key string, now time.Time, threshold time.Duration) bool {
	t, err := time.Parse(time.RFC3339Nano, key)
	if err != nil {
		return false
	}
	return now.Sub(t) >= threshold
}

// DecidePermissionWait returns the cards to close and whether to create one,
// given the reported state, the blockage key ("" when none), the session's
// open cards and whether a card (open or closed) already exists for the key.
// An unknown state neither closes nor creates anything; a non-positive
// threshold disables creation (open cards still close).
func DecidePermissionWait(state, key string, open []OpenPermissionWait, existingForKey bool, now time.Time, threshold time.Duration) (closeIDs []int64, create bool) {
	if state == "unknown" {
		return nil, false
	}
	hasOpenForKey := false
	for _, o := range open {
		if key == "" || o.Key != key {
			closeIDs = append(closeIDs, o.ID)
		} else {
			hasOpenForKey = true
		}
	}
	create = threshold > 0 && key != "" && !existingForKey && !hasOpenForKey &&
		PermissionWaitLongEnough(key, now, threshold)
	return closeIDs, create
}
