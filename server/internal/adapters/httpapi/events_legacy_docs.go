package httpapi

import (
	"strings"
	"unicode/utf8"
)

// Deterministic scanning helpers and legacy document/block prose parsers
// (no regexp): they reproduce the anchored EN/FR templates of old system lines
// without event_data.

// --- deterministic prose scanning (no regexp) ---
//
// The helpers below reproduce, case for case, the anchored EN/FR templates the
// old regex layer matched on legacy system lines without event_data, using
// plain string scanning only.

func isSpaceByte(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r'
}

func trimProse(s string) string {
	return strings.Trim(s, " \t\n\r")
}

// standaloneIndex returns the offset of the first occurrence of tok that stands alone (preceded by whitespace or start, followed by whitespace or end), or -1.
func standaloneIndex(s, tok string) int {
	off := 0
	for {
		i := strings.Index(s[off:], tok)
		if i < 0 {
			return -1
		}
		i += off
		after := s[i+len(tok):]
		if (i == 0 || isSpaceByte(s[i-1])) && (after == "" || isSpaceByte(after[0])) {
			return i
		}
		off = i + 1
	}
}

// cutToken splits s around the first standalone occurrence of tok.
func cutToken(s, tok string) (string, string, bool) {
	i := standaloneIndex(s, tok)
	if i < 0 {
		return "", "", false
	}
	return trimProse(s[:i]), trimProse(s[i+len(tok):]), true
}

// cutLit cuts a literal prefix, absorbing the flexible spacing after it.
func cutLit(s, lit string) (string, bool) {
	if !strings.HasPrefix(s, lit) {
		return "", false
	}
	return strings.TrimLeft(s[len(lit):], " \t\n\r"), true
}

// cutEndLit removes a trailing whitespace-separated literal segment.
func cutEndLit(s, lit string) string {
	if strings.HasSuffix(s, lit) && len(s) > len(lit) && isSpaceByte(s[len(s)-len(lit)-1]) {
		return trimProse(s[:len(s)-len(lit)])
	}
	return s
}

// parseQuotedSpan extracts the first quoted span ('"' or '«' opening, '"' or '»' closing), trimming inner padding; it returns the remainder after it.
func parseQuotedSpan(s string) (string, string, bool) {
	start := strings.IndexAny(s, "\"«")
	if start < 0 {
		return "", "", false
	}
	_, w1 := utf8.DecodeRuneInString(s[start:])
	rest := s[start+w1:]
	end := strings.IndexAny(rest, "\"»")
	if end < 0 {
		return "", "", false
	}
	inner := trimProse(rest[:end])
	if inner == "" {
		return "", "", false
	}
	_, w2 := utf8.DecodeRuneInString(rest[end:])
	return inner, rest[end+w2:], true
}

// parseDigits reads the leading digits of s (leading spacing absorbed).
func parseDigits(s string) (string, string, bool) {
	s = strings.TrimLeft(s, " \t\n\r")
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i == 0 {
		return "", "", false
	}
	return s[:i], strings.TrimLeft(s[i:], " \t\n\r"), true
}

// takeWord returns the first spacing-delimited word and the rest.
func takeWord(s string) (string, string) {
	s = strings.TrimLeft(s, " \t\n\r")
	i := 0
	for i < len(s) && !isSpaceByte(s[i]) {
		i++
	}
	return s[:i], strings.TrimLeft(s[i:], " \t\n\r")
}

// colonQuoteIndex returns the first ':' of s whose remainder starts a quote.
func colonQuoteIndex(s string) int {
	for i := 0; i < len(s); i++ {
		if s[i] == ':' {
			if t := strings.TrimLeft(s[i+1:], " \t"); strings.HasPrefix(t, "\"") || strings.HasPrefix(t, "«") {
				return i
			}
		}
	}
	return -1
}

// parseActorColonRest splits "actor: rest" at the first colon with content on both sides.
func parseActorColonRest(s string) (string, string, bool) {
	for i := 0; i < len(s); i++ {
		if s[i] != ':' {
			continue
		}
		actor := trimProse(s[:i])
		rest := trimProse(s[i+1:])
		if actor != "" && rest != "" {
			return actor, rest, true
		}
	}
	return "", "", false
}

// parseDocActorFiles parses "X added N files to \"T\"" and its FR twin.
func parseDocActorFiles(s string) (qui, n, titre string, ok bool) {
	left, rest, k := cutTokenAny(s, "added", "a ajouté")
	if !k {
		return "", "", "", false
	}
	n, rest, k = parseDigits(rest)
	if !k {
		return "", "", "", false
	}
	unit, rest := takeWord(rest)
	if unit != "file" && unit != "files" && unit != "fichier" && unit != "fichiers" {
		return "", "", "", false
	}
	l, r, k := cutToken(rest, "to")
	if !k || l != "" {
		l, r, k = cutToken(rest, "à")
	}
	if !k || l != "" {
		return "", "", "", false
	}
	titre, tail, k := parseQuotedSpan(r)
	if !k || trimProse(tail) != "" {
		return "", "", "", false
	}
	return left, n, titre, true
}

// parseDocActorUpdated parses "X updated \"T\" (vN)" and its FR twin.
func parseDocActorUpdated(s string) (qui, titre, v string, ok bool) {
	left, rest, k := cutTokenAny(s, "updated", "a mis à jour")
	if !k {
		return "", "", "", false
	}
	titre, tail, k := parseQuotedSpan(rest)
	if !k {
		return "", "", "", false
	}
	t := trimProse(tail)
	if !strings.HasPrefix(t, "(v") || !strings.HasSuffix(t, ")") || len(t) < 4 {
		return "", "", "", false
	}
	if _, rem, ok := parseDigits(t[2 : len(t)-1]); !ok || rem != "" {
		return "", "", "", false
	}
	return left, titre, t[2 : len(t)-1], true
}

// parseDocActorTitled parses "X <verb> \"T\"" (EN) and "X <verb> «T»" (FR) for the single-title document verbs, trying the verbs in order.
func parseDocActorTitled(s string, verbs ...string) (string, string, bool) {
	for _, verb := range verbs {
		if left, rest, k := cutToken(s, verb); k {
			if titre, tail, k2 := parseQuotedSpan(rest); k2 && trimProse(tail) == "" {
				return left, titre, true
			}
		}
	}
	return "", "", false
}

// parseDocFeedback parses the deck-feedback line (EN and FR), keeping the optional "(summary)" segment.
func parseDocFeedback(s string) (qui, titre, resume string, ok bool) {
	left, rest, k := cutTokenAny(s, "sent feedback on", "a envoyé ses retours sur")
	if !k {
		return "", "", "", false
	}
	titre, tail, k := parseQuotedSpan(rest)
	if !k {
		return "", "", "", false
	}
	t := trimProse(tail)
	if strings.HasPrefix(t, "(") {
		j := strings.IndexByte(t, ')')
		if j < 0 {
			return "", "", "", false
		}
		resume = trimProse(t[1:j])
		t = trimProse(t[j+1:])
	}
	if t != "" && !strings.HasPrefix(t, "—") {
		return "", "", "", false
	}
	return left, titre, resume, true
}

// parseDocHeadTitledBy parses `Head "T" <verb> by X` shapes; it returns the matched verb so callers can apply per-verb side fields.
func parseDocHeadTitledBy(s string, heads, verbs []string) (titre, qui, verb string, ok bool) {
	rest := ""
	for _, h := range heads {
		if r, k := cutLit(s, h); k {
			rest = r
			break
		}
	}
	if rest == "" {
		return "", "", "", false
	}
	titre, tail, k := parseQuotedSpan(rest)
	if !k {
		return "", "", "", false
	}
	for _, v := range verbs {
		if l, r, k2 := cutToken(tail, v); k2 && l == "" && trimProse(r) != "" {
			return titre, trimProse(r), v, true
		}
	}
	return "", "", "", false
}

// parseBlockOfSegment parses the trailing "(block N of \"T\")" segment (EN/FR).
func parseBlockOfSegment(t string) (bloc, titre string, ok bool) {
	open := "(block"
	i := strings.Index(t, open)
	if i < 0 {
		open = "(bloc"
		if i = strings.Index(t, open); i < 0 {
			return "", "", false
		}
	}
	bloc, rest, k := parseDigits(strings.TrimLeft(t[i+len(open):], " \t"))
	if !k {
		return "", "", false
	}
	l, r, k := cutToken(rest, "of")
	if !k || l != "" {
		l, r, k = cutToken(rest, "de")
	}
	if !k || l != "" {
		return "", "", false
	}
	titre, tail, k := parseQuotedSpan(r)
	if !k || trimProse(tail) != ")" {
		return "", "", false
	}
	return bloc, titre, true
}

// parseBlockStatusLine parses the block-status prose (EN and FR).
func parseBlockStatusLine(s string) (qui, extrait, libelle, bloc, titre string, ok bool) {
	qui, rest, k := cutToken(s, "marked")
	if !k {
		if qui, rest, k = cutToken(s, "a marqué"); !k {
			return "", "", "", "", "", false
		}
	}
	extrait, tail, k := parseQuotedSpan(rest)
	if !k || !strings.HasPrefix(strings.TrimLeft(tail, " \t"), ":") {
		return "", "", "", "", "", false
	}
	t := strings.TrimLeft(tail, " \t")[1:]
	mark := "(block"
	i := strings.Index(t, mark)
	if i < 0 {
		mark = "(bloc"
		if i = strings.Index(t, mark); i < 0 {
			return "", "", "", "", "", false
		}
	}
	libelle = trimProse(t[:i])
	bloc, titre, k = parseBlockOfSegment(t[i:])
	if !k || qui == "" || extrait == "" || libelle == "" {
		return "", "", "", "", "", false
	}
	return qui, extrait, libelle, bloc, titre, true
}

// parseBlockRemarkLine parses the block-remark prose (EN and FR).
func parseBlockRemarkLine(s string) (qui, extrait, bloc, titre string, ok bool) {
	qui, rest, k := cutToken(s, "wrote a remark on")
	if !k {
		if qui, rest, k = cutToken(s, "a écrit une remarque sur"); !k {
			return "", "", "", "", false
		}
	}
	extrait, tail, k := parseQuotedSpan(rest)
	if !k {
		return "", "", "", "", false
	}
	bloc, titre, k = parseBlockOfSegment(strings.TrimLeft(tail, " \t"))
	if !k || qui == "" || extrait == "" {
		return "", "", "", "", false
	}
	return qui, extrait, bloc, titre, true
}

// parseDocRemarkLine parses the document-remark prose (EN and FR).
func parseDocRemarkLine(s string) (qui, titre string, ok bool) {
	for _, tok := range []string{"wrote a remark on", "a écrit une remarque sur"} {
		if qui, rest, k := cutToken(s, tok); k {
			if titre, tail, k2 := parseQuotedSpan(rest); k2 && trimProse(tail) == "" && qui != "" {
				return qui, titre, true
			}
		}
	}
	return "", "", false
}

// parseReqWithdrawnGoLine parses "X withdrew request #N" with its reason.
func parseReqWithdrawnGoLine(s string) (qui, id, raison string, ok bool) {
	qui, rest, k := cutToken(s, "withdrew request")
	if !k || !strings.HasPrefix(rest, "#") {
		return "", "", "", false
	}
	id, rest, k = parseDigits(rest[1:])
	if !k {
		return "", "", "", false
	}
	r := trimProse(rest)
	if r == "" {
		return qui, id, "", true
	}
	if !strings.HasPrefix(r, "—") {
		return "", "", "", false
	}
	t := strings.TrimLeft(r[len("—"):], " \t")
	if !strings.HasPrefix(t, "reason:") || trimProse(t[len("reason:"):]) == "" {
		return "", "", "", false
	}
	return qui, id, trimProse(t[len("reason:"):]), true
}

// parseReqWithdrawnForeignLine parses the request-withdrawn prose (EN and FR).
func parseReqWithdrawnForeignLine(s string) (id, qui, raison string, ok bool) {
	rest := ""
	if r, k := cutLit(s, "Request #"); k {
		rest = r
	} else if r, k := cutLit(s, "Demande #"); k {
		rest = r
	} else {
		return "", "", "", false
	}
	if idRaw, rest2, k := parseDigits(rest); !k {
		return "", "", "", false
	} else {
		id, rest = idRaw, rest2
	}
	tok := "withdrawn by"
	if l, r2, k2 := cutToken(rest, tok); k2 && l == "" {
		rest = r2
	} else if l, r2, k2 := cutToken(rest, "retirée par"); k2 && l == "" {
		rest, tok = r2, "retirée par"
	} else {
		return "", "", "", false
	}
	q, r3, k3 := parseActorColonRest(rest)
	if !k3 {
		return "", "", "", false
	}
	return id, q, r3, true
}

// parseQuestionClosedLine parses the question-closed prose (EN and FR).
func parseQuestionClosedLine(s string) (id, qui string, ok bool) {
	rest := ""
	if r, k := cutLit(s, "Question #"); k {
		rest = r
	} else {
		return "", "", false
	}
	if idRaw, rest2, k := parseDigits(rest); !k {
		return "", "", false
	} else {
		id, rest = idRaw, rest2
	}
	tok := "closed by"
	if l, r2, k2 := cutToken(rest, tok); k2 && l == "" {
		rest = r2
	} else if l, r2, k2 := cutToken(rest, "close par"); k2 && l == "" {
		rest = r2
	} else {
		return "", "", false
	}
	i := strings.IndexByte(rest, ':')
	if i < 0 {
		return "", "", false
	}
	qui = trimProse(rest[:i])
	if qui == "" {
		return "", "", false
	}
	return id, qui, true
}

// parseMandateLine parses the mandate-transfer prose (EN and FR).
func parseMandateLine(s string) (string, bool) {
	rest := ""
	if r, k := cutLit(s, "Mandate:"); k {
		rest = r
	} else if r, k := cutLit(s, "Mandat"); k {
		r = strings.TrimLeft(r, " \t")
		if !strings.HasPrefix(r, ":") {
			return "", false
		}
		rest = strings.TrimLeft(r[1:], " \t")
	} else {
		return "", false
	}
	for _, tok := range []string{"now speaks for", "parle désormais"} {
		if i := standaloneIndex(rest, tok); i > 0 {
			if qui := trimProse(rest[:i]); qui != "" {
				return qui, true
			}
		}
	}
	return "", false
}

// cutWakeHead strips the wake prefix and returns the wake number.
func cutWakeHead(s string) (string, string, bool) {
	r := trimProse(s)
	r = strings.TrimPrefix(r, "⏰")
	r = strings.TrimLeft(r, " \t")
	if strings.HasPrefix(r, "Wake-up") {
		r = r[len("Wake-up"):]
	} else if strings.HasPrefix(r, "Wakeup") {
		r = r[len("Wakeup"):]
	} else {
		return "", "", false
	}
	r = strings.TrimLeft(r, " \t")
	r = strings.TrimPrefix(r, "#")
	n, rest, k := parseDigits(r)
	if !k {
		return "", "", false
	}
	return n, rest, true
}

// parseWakeSetLine parses the wake-set prose.
func parseWakeSetLine(s string) (n, qui, texte, cadence string, ok bool) {
	n, rest, k := cutWakeHead(s)
	if !k {
		return "", "", "", "", false
	}
	rest, k = cutLit(rest, "set by")
	if !k {
		return "", "", "", "", false
	}
	i := strings.IndexByte(rest, ':')
	if i < 0 {
		return "", "", "", "", false
	}
	qui = trimProse(rest[:i])
	_, afterColon, k := parseActorColonRest(rest)
	if !k || qui == "" {
		return "", "", "", "", false
	}
	texte, cadence, k = cutToken(afterColon, "—")
	if !k || texte == "" || cadence == "" {
		return "", "", "", "", false
	}
	return n, qui, texte, cadence, true
}

// parseWakeStopLine parses the wake-stopped prose.
func parseWakeStopLine(s string) (n, raison string, ok bool) {
	n, rest, k := cutWakeHead(s)
	if !k {
		return "", "", false
	}
	rest, k = cutLit(rest, "stopped")
	if !k {
		return "", "", false
	}
	r := strings.TrimLeft(rest, " \t")
	if strings.HasPrefix(r, ":") {
		raison = strings.TrimSuffix(trimProse(r[1:]), ".")
	} else if strings.HasPrefix(r, "(") {
		t := r[1:]
		j := strings.IndexByte(t, ')')
		if j < 0 || trimProse(t[j+1:]) != "" && trimProse(t[j+1:]) != "." {
			return "", "", false
		}
		raison = trimProse(t[:j])
	} else {
		return "", "", false
	}
	if raison == "" {
		return "", "", false
	}
	return n, raison, true
}

// parseWakeWithdrawnLine parses the wake-withdrawn prose.
func parseWakeWithdrawnLine(s string) (string, bool) {
	rest, k := cutLit(s, "Wakeup #")
	if !k {
		return "", false
	}
	n, rest, k := parseDigits(rest)
	if !k {
		return "", false
	}
	r := trimProse(rest)
	if r != "withdrawn" && r != "withdrawn." {
		return "", false
	}
	return n, true
}

// parseWakeOccLine parses the wake-occurrence prose.
func parseWakeOccLine(s string) (n, texte string, ok bool) {
	n, rest, k := cutWakeHead(s)
	if !k || !strings.HasPrefix(rest, ":") {
		return "", "", false
	}
	texte, _, k = cutToken(rest[1:], "—")
	if !k || texte == "" {
		return "", "", false
	}
	return n, texte, true
}

// cutTokenAny cuts s at the first standalone token among toks (in order).
func cutTokenAny(s string, toks ...string) (string, string, bool) {
	for _, tok := range toks {
		if l, r, ok := cutToken(s, tok); ok {
			return l, r, true
		}
	}
	return "", "", false
}

// cutLitAny cuts the first matching literal prefix among lits (in order).
func cutLitAny(s string, lits ...string) (string, bool) {
	for _, lit := range lits {
		if r, ok := cutLit(s, lit); ok {
			return r, true
		}
	}
	return "", false
}
