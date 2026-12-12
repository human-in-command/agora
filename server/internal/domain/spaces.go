package domain

import (
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"agora/shared/apiv3"
)

// Space domain constants.
const (
	// SpaceKeyAll selects every space in a list filter and is reserved so no
	// user-defined space can collide with the unfiltered mode.
	SpaceKeyAll = "all"
	// SpaceKeyDefault is the immutable key of a user's non-deletable default space.
	SpaceKeyDefault = "default"

	// SpaceKeyMax is the maximum length of a normalized space key.
	SpaceKeyMax = 40
	// SpaceLabelMax is the maximum rune length of a space display label.
	SpaceLabelMax = 100
	// SpaceDeletePreviewLimit caps the number of project names listed in a
	// space_in_use 409 pre-flight refusal.
	SpaceDeletePreviewLimit = 10
)

// Space is a user-owned workspace grouping for projects, threads, and sessions.
type Space struct {
	ID           int64
	OwnerUserID  int64
	Key          string
	Label        string
	IsDefault    bool
	ProjectCount int
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// ProjectSpaceRef identifies a project affected by a space operation (such as
// pre-flight confirmation before deleting a space).
type ProjectSpaceRef struct {
	ID          int64
	DisplayName string
}

// SpaceSet describes the spaces an item (project, thread, or session) belongs to.
// When AllSpaces is true, or when Keys contains no valid space key (unclassified
// item with no known project), the item stays visible under every space filter.
type SpaceSet struct {
	Keys      []string
	AllSpaces bool
}

// NormalizeSpaceKey validates and normalizes a space key. A valid key is a
// lowercase ASCII slug of 1..40 characters ([a-z0-9] separated by single
// hyphens), not the reserved "all" mode, and not digits alone (which could be
// confused with a numeric identifier).
func NormalizeSpaceKey(raw string) (string, bool) {
	k := strings.ToLower(strings.TrimSpace(raw))
	if k == "" || len(k) > SpaceKeyMax || k == SpaceKeyAll {
		return "", false
	}
	if strings.Trim(k, "0123456789") == "" {
		return "", false
	}
	prevHyphen := false
	for i := 0; i < len(k); i++ {
		c := k[i]
		isAlphaNum := (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')
		if isAlphaNum {
			prevHyphen = false
			continue
		}
		if c == '-' && i > 0 && i < len(k)-1 && !prevHyphen {
			prevHyphen = true
			continue
		}
		return "", false
	}
	return k, true
}

// DeriveSpaceKey derives a canonical space key from a human-readable label by
// folding common Latin diacritics to ASCII, replacing non-alphanumeric runs
// with single hyphens, truncating to SpaceKeyMax, and validating via
// NormalizeSpaceKey.
func DeriveSpaceKey(label string) (string, bool) {
	var b strings.Builder
	b.Grow(len(label))
	lastHyphen := true
	for _, r := range strings.ToLower(strings.TrimSpace(label)) {
		folded := foldLatinRune(r)
		if folded != "" {
			b.WriteString(folded)
			lastHyphen = false
			continue
		}
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			lastHyphen = false
			continue
		}
		if !lastHyphen {
			b.WriteByte('-')
			lastHyphen = true
		}
	}
	slug := strings.Trim(b.String(), "-")
	if len(slug) > SpaceKeyMax {
		slug = strings.TrimRight(slug[:SpaceKeyMax], "-")
	}
	return NormalizeSpaceKey(slug)
}

func foldLatinRune(r rune) string {
	switch r {
	case 'à', 'á', 'â', 'ã', 'ä', 'å':
		return "a"
	case 'æ':
		return "ae"
	case 'ç':
		return "c"
	case 'è', 'é', 'ê', 'ë':
		return "e"
	case 'ì', 'í', 'î', 'ï':
		return "i"
	case 'ñ':
		return "n"
	case 'ò', 'ó', 'ô', 'õ', 'ö', 'ø':
		return "o"
	case 'œ':
		return "oe"
	case 'ß':
		return "ss"
	case 'ù', 'ú', 'û', 'ü':
		return "u"
	case 'ý', 'ÿ':
		return "y"
	default:
		return ""
	}
}

// CheckSpaceLabel validates and trims a space display label.
func CheckSpaceLabel(label string) (string, *Refusal) {
	clean := strings.TrimSpace(label)
	problem := ""
	switch {
	case clean == "":
		problem = "must not be empty"
	case utf8.RuneCountInString(clean) > SpaceLabelMax:
		problem = fmt.Sprintf("at most %d characters", SpaceLabelMax)
	case strings.ContainsFunc(clean, unicode.IsControl):
		problem = "must be a single line"
	default:
		return clean, nil
	}
	return "", InvalidInput(
		apiv3.CodeInvalidField,
		"This label cannot be given to a space: "+problem+".",
		"Provide a valid space label.",
		apiv3.FieldProblem{Name: "label", Problem: problem},
	)
}

// ParseSpaceMode parses the `context` filter query parameter: empty or "all"
// maps to SpaceKeyAll (unfiltered); otherwise it must be a well-formed space
// key. Existence of the key for a given user is checked at the service layer.
func ParseSpaceMode(raw string) (string, bool) {
	clean := strings.ToLower(strings.TrimSpace(raw))
	if clean == "" || clean == SpaceKeyAll {
		return SpaceKeyAll, true
	}
	return NormalizeSpaceKey(clean)
}

// NormalizeSpaceKeys validates, deduplicates, and sorts a list of space keys.
// It returns ok=false if any key is invalid.
func NormalizeSpaceKeys(in []string) ([]string, bool) {
	seen := make(map[string]bool, len(in))
	out := []string{}
	for _, raw := range in {
		k, ok := NormalizeSpaceKey(raw)
		if !ok {
			return nil, false
		}
		if !seen[k] {
			seen[k] = true
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out, true
}

// UnionSpaceKeys computes the sorted, deduplicated union of valid space keys
// across multiple sets, ignoring malformed or reserved entries.
func UnionSpaceKeys(sets [][]string) []string {
	if len(sets) == 0 {
		return []string{}
	}
	seen := map[string]bool{}
	for _, keys := range sets {
		for _, raw := range keys {
			k, ok := NormalizeSpaceKey(raw)
			if !ok {
				continue
			}
			seen[k] = true
		}
	}
	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// ThreadSpaceSet derives a thread's SpaceSet from its projects' SpaceSets.
// Projects without any valid space key and without AllSpaces contribute nothing
// rather than erasing spaces from classified projects; a thread with no
// classified project stays unclassified (visible under every filter).
func ThreadSpaceSet(projectSets []SpaceSet) SpaceSet {
	if len(projectSets) == 0 {
		return SpaceSet{Keys: []string{}}
	}
	keySets := make([][]string, 0, len(projectSets))
	allSpaces := false
	for _, ps := range projectSets {
		if ps.AllSpaces {
			allSpaces = true
		}
		keySets = append(keySets, ps.Keys)
	}
	return SpaceSet{
		Keys:      UnionSpaceKeys(keySets),
		AllSpaces: allSpaces,
	}
}

// MergeSpaceSets unions the space keys and AllSpaces flag when one repository
// is merged into another.
func MergeSpaceSets(target, source SpaceSet) SpaceSet {
	return SpaceSet{
		Keys:      UnionSpaceKeys([][]string{target.Keys, source.Keys}),
		AllSpaces: target.AllSpaces || source.AllSpaces,
	}
}

// SpaceVisible reports whether an item carrying these space keys and allSpaces
// flag stays in a list filtered by mode: always when unfiltered ("" or "all"),
// always when allSpaces is true, always when the item carries no valid space
// key (unclassified items are never hidden), and otherwise only when it carries
// the requested space key.
func SpaceVisible(keys []string, allSpaces bool, mode string) bool {
	m := strings.ToLower(strings.TrimSpace(mode))
	if m == "" || m == SpaceKeyAll || allSpaces {
		return true
	}
	hasValid := false
	for _, raw := range keys {
		k, ok := NormalizeSpaceKey(raw)
		if !ok {
			continue
		}
		hasValid = true
		if k == m {
			return true
		}
	}
	return !hasValid
}

// SpaceSetVisible reports whether set is visible under the given space filter mode.
func SpaceSetVisible(set SpaceSet, mode string) bool {
	return SpaceVisible(set.Keys, set.AllSpaces, mode)
}

// TeamSpaceVisible reports whether a team stays visible under the space filter
// mode. A team carries no spaces of its own: it is judged on its threads and on
// the availabilities of the user's own agents, staying visible whenever at
// least one of them is visible (or when the team has neither).
func TeamSpaceVisible(threadSets, availabilitySets []SpaceSet, mode string) bool {
	m := strings.ToLower(strings.TrimSpace(mode))
	if m == "" || m == SpaceKeyAll || len(threadSets)+len(availabilitySets) == 0 {
		return true
	}
	for _, s := range threadSets {
		if SpaceSetVisible(s, m) {
			return true
		}
	}
	for _, s := range availabilitySets {
		if SpaceSetVisible(s, m) {
			return true
		}
	}
	return false
}

// ForeignSessionSpaceSet derives the SpaceSet of a foreign (teammate) session
// from the SpaceSets of the threads it participates in. When the session has no
// thread or participates in at least one thread that is visible everywhere
// (AllSpaces or unclassified), it stays visible everywhere alongside that
// thread; otherwise it carries the sorted union of space keys across its threads.
func ForeignSessionSpaceSet(affiliationSets []SpaceSet) SpaceSet {
	if len(affiliationSets) == 0 {
		return SpaceSet{Keys: []string{}}
	}
	seen := map[string]bool{}
	for _, s := range affiliationSets {
		if s.AllSpaces {
			return SpaceSet{Keys: []string{}, AllSpaces: true}
		}
		hasValid := false
		for _, raw := range s.Keys {
			k, ok := NormalizeSpaceKey(raw)
			if !ok {
				continue
			}
			hasValid = true
			seen[k] = true
		}
		if !hasValid {
			return SpaceSet{Keys: []string{}}
		}
	}
	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	sort.Strings(out)
	return SpaceSet{Keys: out}
}

// CheckDeleteSpace enforces the deterministic 409 guardrails before deleting a
// space:
//   - the default space can never be deleted (409 space_is_default);
//   - a space still carrying projects requires explicit confirm=true (409
//     space_in_use listing up to SpaceDeletePreviewLimit sorted project names).
func CheckDeleteSpace(space Space, affected []ProjectSpaceRef, confirm bool) *Refusal {
	if space.IsDefault || strings.EqualFold(strings.TrimSpace(space.Key), SpaceKeyDefault) {
		return Conflict(
			apiv3.CodeSpaceIsDefault,
			"The default space cannot be deleted.",
			"Rename it or delete another space.",
		)
	}
	if len(affected) == 0 || confirm {
		return nil
	}

	names := make([]string, 0, len(affected))
	for _, p := range affected {
		name := strings.TrimSpace(p.DisplayName)
		if name == "" {
			name = fmt.Sprintf("#%d", p.ID)
		}
		names = append(names, name)
	}
	sort.Strings(names)

	previewNames := names
	more := 0
	var preview string
	if len(names) > SpaceDeletePreviewLimit {
		previewNames = names[:SpaceDeletePreviewLimit]
		more = len(names) - SpaceDeletePreviewLimit
		preview = fmt.Sprintf("%s (+%d more)", strings.Join(previewNames, ", "), more)
	} else {
		preview = strings.Join(previewNames, ", ")
	}

	spaceName := strings.TrimSpace(space.Label)
	if spaceName == "" {
		spaceName = space.Key
	}

	return PreFlightRequired(
		apiv3.CodeSpaceInUse,
		fmt.Sprintf("Space %q still carries %d project(s): %s.", spaceName, len(names), preview),
		"Move them to other spaces, or retry with confirm=true: they will fall back to the default space.",
	).WithDetails(map[string]any{
		"space_key":     space.Key,
		"project_count": len(names),
		"projects":      previewNames,
		"more":          more,
	})
}
