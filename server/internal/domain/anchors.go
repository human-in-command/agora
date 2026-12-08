package domain

import (
	"encoding/json"
	"html"
	"regexp"
	"strings"

	"golang.org/x/text/unicode/norm"
)

const (
	// AnchorStateIntact means the block has not been edited since the remark was anchored.
	AnchorStateIntact = "intact"
	// AnchorStateFound means the block was edited, but the quoted passage still appears
	// in its canonicalized content.
	AnchorStateFound = "found"
	// AnchorStateModified means the block was edited and the quoted passage can no longer
	// be found in its content.
	AnchorStateModified = "modified"

	// AnchorCut is the ellipsis separator used by the UI when shortening a long selection
	// to "start […] end".
	AnchorCut = " […] "
)

var (
	anchorLinkRe    = regexp.MustCompile(`!?\[([^\]]*)\]\([^)]*\)`)
	anchorLinkRefRe = regexp.MustCompile(`!?\[([^\]]*)\]\[[^\]]*\]`)
	anchorTagRe     = regexp.MustCompile(`</?[A-Za-z][^>:\n]*>`)
	anchorBulletRe  = regexp.MustCompile(`(?m)^[ \t]*(?:[-+*]|\d+[.)])[ \t]+`)
	anchorRuleRe    = regexp.MustCompile(`(?m)^[ \t|]*[-=:|]{3,}[ \t|:=-]*$`)
	anchorMarksRe   = regexp.MustCompile("[" + `\s*_` + "`" + `~#<>|\\` + "]+")
)

// CanonicalizeAnchorText normalizes text for anchor matching: NFC form, links and
// images reduced to their visible text, HTML tags, list bullets, horizontal rules,
// entities, whitespace, and Markdown formatting marks removed.
func CanonicalizeAnchorText(text string) string {
	t := norm.NFC.String(text)
	t = anchorLinkRe.ReplaceAllString(t, "$1")
	t = anchorLinkRefRe.ReplaceAllString(t, "$1")
	t = anchorTagRe.ReplaceAllString(t, "")
	t = anchorBulletRe.ReplaceAllString(t, "")
	t = anchorRuleRe.ReplaceAllString(t, "")
	t = html.UnescapeString(t)
	return anchorMarksRe.ReplaceAllString(t, "")
}

// AnchorState computes the 3-state status of a remark anchor ("intact", "found",
// or "modified"). Returns "" when no anchor version or quote is present.
func AnchorState(anchorVersion *int, blockVersion int, quote string, blockContent string) string {
	if anchorVersion == nil || strings.TrimSpace(quote) == "" {
		return ""
	}
	if blockVersion <= 0 || blockVersion == *anchorVersion {
		return AnchorStateIntact
	}
	text := CanonicalizeAnchorText(blockContent)
	if strings.Contains(quote, AnchorCut) {
		start, end, _ := strings.Cut(quote, AnchorCut)
		a, b := CanonicalizeAnchorText(start), CanonicalizeAnchorText(end)
		if a != "" && b != "" {
			if idx := strings.Index(text, a); idx >= 0 && strings.Index(text[idx+len(a):], b) >= 0 {
				return AnchorStateFound
			}
		}
		return AnchorStateModified
	}
	needle := CanonicalizeAnchorText(quote)
	if needle != "" && strings.Contains(text, needle) {
		return AnchorStateFound
	}
	return AnchorStateModified
}

// ExtractAnchorQuote extracts the quoted passage from a JSON-encoded remark anchor,
// supporting both "quote" and legacy "citation" keys.
func ExtractAnchorQuote(raw []byte) string {
	if len(raw) == 0 {
		return ""
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		return ""
	}
	if s, ok := obj["quote"].(string); ok && strings.TrimSpace(s) != "" {
		return s
	}
	if s, ok := obj["citation"].(string); ok && strings.TrimSpace(s) != "" {
		return s
	}
	return ""
}
