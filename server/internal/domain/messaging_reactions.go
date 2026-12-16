package domain

import (
	"fmt"
	"strings"
	"time"
	"unicode"

	"agora/shared/apiv3"
)

// Message reactions: emoji validation, aliasing and grouping.

// Reaction represents an emoji reaction placed by a session or human user on a message.
type Reaction struct {
	ID          int64
	MessageID   int64
	ThreadID    int64
	UserID      *int64
	AgentID     int64
	SessionID   *int64
	AgentName   string
	MachineName string
	SessionCode string
	Emoji       string
	CreatedAt   time.Time
}

// ActorHandle returns the canonical handle of the reacting actor.
func (r Reaction) ActorHandle() string {
	if r.AgentName == "" {
		return ""
	}
	if r.MachineName == "" {
		return r.AgentName
	}
	return r.AgentName + "@" + r.MachineName
}

// ReactionWho identifies a single reactor for UI tooltips.
type ReactionWho struct {
	Name string
	Me   bool
}

// ReactionGroup aggregates reactions by emoji for API responses.
type ReactionGroup struct {
	Emoji  string
	Count  int
	Actors []string
	Who    []ReactionWho
	Mine   bool
}

var reactionPalette = map[string]string{
	"👍":  "Agreed",
	"❤️": "Love it",
	"🎉":  "Well done",
	"👏":  "Bravo",
	"🙏":  "Thanks",
	"✅":  "Approved",
	"👀":  "Looking",
	"🤔":  "To think about",
	"🚀":  "Go ahead",
	"⚠️": "Warning",
	"😕":  "Not convinced",
	"👎":  "Disagree",
}

var reactionAliases = map[string]string{
	// Palette English keys.
	"agreed":         "👍",
	"love-it":        "❤️",
	"well-done":      "🎉",
	"bravo":          "👏",
	"thanks":         "🙏",
	"approved":       "✅",
	"looking":        "👀",
	"to-think-about": "🤔",
	"go-ahead":       "🚀",
	"warning":        "⚠️",
	"not-convinced":  "😕",
	"disagree":       "👎",
	// Common French and short aliases.
	"d-accord":      "👍",
	"j-adore":       "❤️",
	"bien-joue":     "🎉",
	"merci":         "🙏",
	"valide":        "✅",
	"je-regarde":    "👀",
	"a-reflechir":   "🤔",
	"vas-y":         "🚀",
	"attention":     "⚠️",
	"pas-convaincu": "😕",
	"pas-d-accord":  "👎",
	"mort-de-rire":  "😂",
	"mdr":           "😂",
	"plie-de-rire":  "🤣",
	"bisou":         "😘",
	"bisous":        "😘",
	"canon":         "🔥",
	"feu":           "🔥",
	"bluffant":      "🤯",
	"bonne-idee":    "💡",
	"100":           "💯",
}

const emojiVariationSelector = "\ufe0f"

func isBaseEmojiRune(r rune) bool {
	if (r >= 0x1F000 && r <= 0x1FAFF) ||
		(r >= 0x2600 && r <= 0x27BF) ||
		(r >= 0x2300 && r <= 0x23FF) ||
		(r >= 0x2B00 && r <= 0x2BFF) {
		return true
	}
	switch r {
	case 0x00A9, 0x00AE, 0x203C, 0x2049, 0x2122, 0x2139,
		0x2194, 0x2195, 0x2196, 0x2197, 0x2198, 0x2199,
		0x21A9, 0x21AA, 0x25AA, 0x25AB, 0x25B6, 0x25C0,
		0x25FB, 0x25FC, 0x25FD, 0x25FE, 0x2934, 0x2935,
		0x3030, 0x303D, 0x3297, 0x3299:
		return true
	}
	return false
}

func isEmojiModifierRune(r rune) bool {
	return r == 0xFE0E || r == 0xFE0F || r == 0x20E3 ||
		(r >= 0x1F3FB && r <= 0x1F3FF) ||
		(r >= 0xE0020 && r <= 0xE007F)
}

// IsSingleEmoji reports whether s is a single valid Unicode emoji grapheme
// (1 to 16 code points): simple emoji, variation selector, skin tone modifier,
// two-letter regional flag, keycap sequence, or ZWJ sequence. Plain text,
// spaces, and multiple adjacent emojis are rejected.
func IsSingleEmoji(s string) bool {
	runes := []rune(s)
	if len(runes) < 1 || len(runes) > maxReactionEmojiLen {
		return false
	}
	if isRegionalFlag(runes) || isKeycapSequence(runes) {
		return true
	}
	return isJoinedEmojiSequence(runes)
}

// isRegionalFlag reports a pair of Regional Indicator Symbols (a country flag).
func isRegionalFlag(runes []rune) bool {
	return len(runes) == 2 &&
		runes[0] >= 0x1F1E6 && runes[0] <= 0x1F1FF &&
		runes[1] >= 0x1F1E6 && runes[1] <= 0x1F1FF
}

// isKeycapSequence reports a keycap emoji (#️⃣, *️⃣, 0️⃣..9️⃣).
func isKeycapSequence(runes []rune) bool {
	if (len(runes) != 2 && len(runes) != 3) || runes[len(runes)-1] != 0x20E3 {
		return false
	}
	first := runes[0]
	if first != '#' && first != '*' && (first < '0' || first > '9') {
		return false
	}
	for _, r := range runes[1:] {
		if r != 0xFE0F && r != 0x20E3 {
			return false
		}
	}
	return true
}

// isJoinedEmojiSequence validates a base emoji, its modifiers and Zero-Width
// Joiner compositions.
func isJoinedEmojiSequence(runes []rune) bool {
	waitBase := true
	seenBase := false
	for _, r := range runes {
		switch {
		case r == 0x200D: // Zero-Width Joiner connects two bases into one emoji.
			if waitBase || !seenBase {
				return false
			}
			waitBase = true
		case isEmojiModifierRune(r):
			if waitBase || !seenBase {
				return false
			}
		case isBaseEmojiRune(r):
			if !waitBase {
				return false
			}
			seenBase = true
			waitBase = false
		default:
			return false
		}
	}
	return seenBase && !waitBase
}

func normalizeReactionKey(raw string) string {
	var b strings.Builder
	b.Grow(len(raw))
	prevDash := true
	for _, r := range strings.ToLower(strings.TrimSpace(raw)) {
		if unicode.Is(unicode.Mn, r) {
			continue
		}
		var mapped string
		switch r {
		case 'à', 'á', 'â', 'ã', 'ä', 'å':
			mapped = "a"
		case 'ç':
			mapped = "c"
		case 'è', 'é', 'ê', 'ë':
			mapped = "e"
		case 'ì', 'í', 'î', 'ï':
			mapped = "i"
		case 'ñ':
			mapped = "n"
		case 'ò', 'ó', 'ô', 'õ', 'ö':
			mapped = "o"
		case 'ù', 'ú', 'û', 'ü':
			mapped = "u"
		case 'ý', 'ÿ':
			mapped = "y"
		case 'œ':
			mapped = "oe"
		case 'æ':
			mapped = "ae"
		default:
			if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
				b.WriteRune(r)
				prevDash = false
				continue
			}
			if !prevDash {
				b.WriteByte('-')
				prevDash = true
			}
			continue
		}
		b.WriteString(mapped)
		prevDash = false
	}
	return strings.Trim(b.String(), "-")
}

// ResolveReaction resolves a raw reaction input (direct emoji, bare heart or
// warning sign without variation selector, or label shortcut) into a canonical
// single Unicode emoji.
func ResolveReaction(raw string) (string, bool) {
	t := strings.TrimSpace(raw)
	if t == "" {
		return "", false
	}
	if _, ok := reactionPalette[t]; ok {
		return t, true
	}
	if _, ok := reactionPalette[t+emojiVariationSelector]; ok {
		return t + emojiVariationSelector, true
	}
	if t != "❤" && t != "⚠" && IsSingleEmoji(t) {
		return t, true
	}
	key := normalizeReactionKey(t)
	if emoji, ok := reactionAliases[key]; ok {
		return emoji, true
	}
	return "", false
}

// ValidateEmoji resolves label shortcuts and verifies that the reaction is a
// single valid Unicode emoji within schema bounds.
func ValidateEmoji(raw string) (string, *Refusal) {
	emoji, ok := ResolveReaction(raw)
	if !ok {
		return "", InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("Invalid reaction %q: expected a single Unicode emoji or known label shortcut.", strings.TrimSpace(raw)),
			"Provide a single Unicode emoji (for example 👍, 🙏, 🔥) or a label shortcut (for example agreed, bravo, merci).",
			apiv3.FieldProblem{Name: "emoji", Problem: "must be a single Unicode emoji or known label shortcut"},
		)
	}
	return emoji, nil
}

// GroupReactions aggregates raw Reaction rows by emoji while preserving first-seen order.
func GroupReactions(reactions []Reaction, actor Actor) []ReactionGroup {
	if len(reactions) == 0 {
		return []ReactionGroup{}
	}
	indexByEmoji := make(map[string]int, len(reactions))
	groups := make([]ReactionGroup, 0, len(reactions))
	for _, r := range reactions {
		idx, ok := indexByEmoji[r.Emoji]
		if !ok {
			idx = len(groups)
			indexByEmoji[r.Emoji] = idx
			groups = append(groups, ReactionGroup{
				Emoji:  r.Emoji,
				Actors: make([]string, 0, 2),
				Who:    make([]ReactionWho, 0, 2),
			})
		}
		groups[idx].Count++
		handle := r.ActorHandle()
		if handle != "" {
			groups[idx].Actors = append(groups[idx].Actors, handle)
		}
		isMe := (actor.Kind == ActorSession && r.SessionID != nil && *r.SessionID == actor.SessionID) ||
			(actor.Kind == ActorOperator && r.UserID != nil && *r.UserID == actor.UserID)
		if isMe {
			groups[idx].Mine = true
		}
		displayName := r.AgentName
		if displayName == "" {
			displayName = handle
		}
		if displayName != "" {
			groups[idx].Who = append(groups[idx].Who, ReactionWho{
				Name: displayName,
				Me:   isMe,
			})
		}
	}
	return groups
}
