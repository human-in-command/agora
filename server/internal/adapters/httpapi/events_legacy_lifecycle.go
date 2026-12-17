package httpapi

import (
	"strings"
)

// Deterministic parsers for legacy lifecycle/participant prose (no regexp):
// EN/FR fallback lines without structured event_data.

// spawn opens and "with/for participant list" opens.
func parseOpenedLine(s string) (qui string, lancement, hors bool, avec string, ok bool) {
	rest := ""
	if r, k := cutLitAny(s, "Thread opened by", "Fil ouvert par"); !k {
		return "", false, false, "", false
	} else {
		rest = r
	}
	r := trimProse(rest)
	for _, suf := range []string{"(via UI)", "(par l'interface)"} {
		if t := cutEndLit(r, suf); t != r && t != "" {
			return t, false, false, "", true
		}
	}
	for _, suf := range []string{"to spawn a session", "pour lancer une session"} {
		if t := cutEndLit(r, suf); t != r && t != "" {
			return t, true, false, "", true
		}
	}
	best, kw := -1, ""
	for _, tok := range []string{"with", "for", "avec", "pour"} {
		if i := standaloneIndex(r, tok); i >= 0 && (best < 0 || i < best) {
			best, kw = i, tok
		}
	}
	if best < 0 {
		return "", false, false, "", false
	}
	qui = trimProse(r[:best])
	avec = trimProse(r[best+len(kw):])
	if qui == "" || avec == "" {
		return "", false, false, "", false
	}
	return qui, false, kw == "for" || kw == "pour", avec, true
}

// parseGoalLine parses the full thread-goal prose (EN and FR).
func parseGoalLine(s string) (qui, but, ancien string, ok bool) {
	rest := ""
	if r, k := cutLitAny(s, "Thread goal", "But du fil"); !k {
		return "", "", "", false
	} else {
		rest = r
	}
	w, rest := takeWord(rest)
	if w != "set" && w != "replaced" && w != "reconfirmed" &&
		w != "posé" && w != "remplacé" && w != "reconfirmé" {
		return "", "", "", false
	}
	by := "by"
	if r2, k := cutLit(rest, by); k {
		rest = r2
	} else if r2, k := cutLit(rest, "par"); k {
		rest, by = r2, "par"
	} else {
		return "", "", "", false
	}
	i := colonQuoteIndex(rest)
	if i < 0 {
		return "", "", "", false
	}
	qui = trimProse(rest[:i])
	but, tail, k := parseQuotedSpan(strings.TrimLeft(rest[i+1:], " \t"))
	if !k || qui == "" {
		return "", "", "", false
	}
	t := trimProse(tail)
	if strings.HasPrefix(t, "(previous:") || strings.HasPrefix(t, "(précédent") {
		lit := "(previous:"
		if strings.HasPrefix(t, "(précédent") {
			lit = "(précédent"
		}
		inner := strings.TrimLeft(t[len(lit):], " \t:")
		pv, tail2, k2 := parseQuotedSpan(inner)
		if !k2 || trimProse(tail2) != ")" {
			return "", "", "", false
		}
		ancien = pv
	} else if t != "" {
		return "", "", "", false
	}
	return qui, but, ancien, true
}

// parseClosedLine parses "closed by" prose (EN and FR), keeping the optional not-its-creator marker and conclusion.
func parseClosedLine(s string) (qui, conclusion string, ok bool) {
	rest := ""
	for _, p := range []string{"Thread closed by", "Closed by", "Fil fermé par", "Fermé par"} {
		if r, k := cutLit(s, p); k {
			rest = r
			break
		}
	}
	if rest == "" {
		return "", "", false
	}
	r := trimProse(rest)
	if i := strings.Index(r, "Conclusion"); i >= 2 && isSpaceByte(r[i-1]) && r[i-2] == '.' {
		after := strings.TrimLeft(r[i+len("Conclusion"):], " \t")
		if !strings.HasPrefix(after, ":") {
			return "", "", false
		}
		conclusion = trimProse(after[1:])
		if conclusion == "" {
			return "", "", false
		}
		r = trimProse(r[:i-2])
	}
	for _, lit := range []string{", not its creator", ", pas son créateur"} {
		if i := strings.Index(r, lit); i >= 0 {
			tail := trimProse(r[i+len(lit):])
			if tail != "" && (!strings.HasPrefix(tail, "(") || !strings.HasSuffix(tail, ")") || len(tail) < 3) {
				return "", "", false
			}
			r = trimProse(r[:i])
		}
	}
	if r == "" {
		return "", "", false
	}
	return r, conclusion, true
}

// parseClosedShortLine parses "X closed the thread" (EN) and its FR twin.
func parseClosedShortLine(s string) (string, bool) {
	s = strings.TrimSuffix(trimProse(s), ".")
	for _, tok := range []string{"closed the thread", "a fermé le fil"} {
		if left, right, k := cutToken(s, tok); k && left != "" {
			if r := trimProse(right); r == "" || r == "." {
				return left, true
			}
		}
	}
	return "", false
}

// parseClosedColdDays extracts the inactivity day count from a cold-close line.
func parseClosedColdDays(s string) (string, bool) {
	pairs := [][2]string{{"no message for", "d"}, {"aucun message depuis", "j"}}
	for _, p := range pairs {
		if _, rest, k := cutToken(s, p[0]); k {
			if digits, rest2, k2 := parseDigits(rest); k2 {
				if w, _ := takeWord(rest2); w != "" && w[0] == p[1][0] {
					return digits, true
				}
			}
		}
	}
	return "", false
}

// parseReopenedLine parses the reopen prose (EN and FR).
func parseReopenedLine(s string) (qui, motif string, ok bool) {
	if r, k := cutLit(s, "Thread reopened by"); k {
		return parseActorColonRest(r)
	}
	if r, k := cutLit(s, "Fil rouvert par"); k {
		return parseActorColonRest(r)
	}
	if r, k := cutLit(s, "Thread reopened:"); k && trimProse(r) != "" {
		return "", trimProse(r), true
	}
	return "", "", false
}

// parseRenamedThreadLine parses the thread-rename prose (EN and FR).
func parseRenamedThreadLine(s string) (qui, ancien, nouveau string, ok bool) {
	rest := ""
	if r, k := cutLitAny(s, "Thread renamed by", "Fil renommé par"); !k {
		return "", "", "", false
	} else {
		rest = r
	}
	i := colonQuoteIndex(rest)
	if i < 0 {
		return "", "", "", false
	}
	qui = trimProse(rest[:i])
	ancien, tail, k := parseQuotedSpan(strings.TrimLeft(rest[i+1:], " \t"))
	if !k || qui == "" {
		return "", "", "", false
	}
	t := strings.TrimLeft(tail, " \t")
	if strings.HasPrefix(t, "->") {
		t = t[2:]
	} else if strings.HasPrefix(t, "→") {
		t = t[len("→"):]
	} else {
		return "", "", "", false
	}
	nouveau, tail2, k := parseQuotedSpan(t)
	if !k || trimProse(tail2) != "" {
		return "", "", "", false
	}
	return qui, ancien, nouveau, true
}

// parseRenamedSessionLine parses the session-role rename prose (EN and FR).
func parseRenamedSessionLine(s string) (session, role, qui string, ok bool) {
	left, rest, k := cutTokenAny(s, "renamed", "renommée", "renommé")
	if !k || !strings.HasPrefix(rest, "\"") && !strings.HasPrefix(rest, "«") {
		return "", "", "", false
	}
	if _, tail0, k0 := parseQuotedSpan(rest); k0 {
		t := strings.TrimLeft(tail0, " \t")
		if strings.HasPrefix(t, "->") {
			rest = strings.TrimLeft(t[2:], " \t")
		} else if strings.HasPrefix(t, "→") {
			rest = strings.TrimLeft(t[len("→"):], " \t")
		}
	}
	if !strings.HasPrefix(rest, "\"") && !strings.HasPrefix(rest, "«") {
		return "", "", "", false
	}
	role, tail, k := parseQuotedSpan(rest)
	if !k || left == "" {
		return "", "", "", false
	}
	l, r, k := cutToken(tail, "by")
	if !k || l != "" {
		l, r, k = cutToken(tail, "par")
	}
	if !k || l != "" || trimProse(r) == "" {
		return "", "", "", false
	}
	return left, role, trimProse(r), true
}

// parseJoinedLine parses "X joined the thread" (EN) and its FR twin.
func parseJoinedLine(s string) (string, bool) {
	s = strings.TrimSuffix(trimProse(s), ".")
	for _, tok := range []string{"joined the thread", "a rejoint le fil"} {
		if left, right, k := cutToken(s, tok); k && left != "" {
			if r := trimProse(right); r == "" || r == "." {
				return left, true
			}
		}
	}
	return "", false
}

// parseInvitedByLine parses the invite prose (EN and FR), dropping the optional via-UI, without-history and pending suffixes.
func parseInvitedByLine(s string) (invite, qui string, ok bool) {
	invite, rest, k := cutTokenAny(s, "invited by", "invitée par", "invité par")
	if !k {
		return "", "", false
	}
	q := trimProse(rest)
	for _, pend := range []string{" — pending:", " — en attente"} {
		if i := strings.Index(q, pend); i >= 0 {
			q = trimProse(q[:i])
		}
	}
	q = cutEndLit(q, "(without history)")
	q = cutEndLit(q, "(sans historique)")
	q = cutEndLit(q, "(via UI)")
	q = cutEndLit(q, "(par l'interface)")
	qui = trimProse(q)
	if qui == "" {
		return "", "", false
	}
	return invite, qui, true
}

// parseInvitedSpawnLine parses the spawned-session join prose.
func parseInvitedSpawnLine(s string) (invite, qui string, ok bool) {
	invite, rest, k := cutToken(s, "joined:")
	if !k {
		return "", "", false
	}
	rest, k = cutLit(rest, "session spawned by")
	if !k {
		return "", "", false
	}
	q := cutEndLit(trimProse(rest), "(without history)")
	qui = trimProse(q)
	if qui == "" {
		return "", "", false
	}
	return invite, qui, true
}

// parseInvitedAccLine parses the pending-invitation join prose.
func parseInvitedAccLine(s string) (invite, qui string, ok bool) {
	invite, rest, k := cutToken(s, "joined:")
	if !k {
		return "", "", false
	}
	rest, k = cutLit(rest, "invitation from")
	if !k || standaloneIndex(rest, "pending since") < 0 {
		return "", "", false
	}
	qui = cutEndLit(trimProse(rest[:standaloneIndex(rest, "pending since")]), "(via UI)")
	if trimProse(qui) == "" {
		return "", "", false
	}
	return invite, trimProse(qui), true
}

// parseInvitedExpLine parses the expired-invitation prose.
func parseInvitedExpLine(s string) (invite, qui string, ok bool) {
	rest, k := cutLit(s, "Invitation of")
	if !k {
		return "", "", false
	}
	invite, rest, k = cutToken(rest, "by")
	if !k {
		return "", "", false
	}
	i := standaloneIndex(rest, "expired")
	if i < 0 {
		return "", "", false
	}
	qui = cutEndLit(trimProse(rest[:i]), "(via UI)")
	if invite == "" || trimProse(qui) == "" {
		return "", "", false
	}
	return invite, trimProse(qui), true
}

// parseLeftLine parses the thread-departure prose (EN and FR).
func parseLeftLine(s string) (qui, raison string, ok bool) {
	s = strings.TrimSuffix(trimProse(s), ".")
	qui, right, k := cutTokenAny(s, "left the thread", "a quitté le fil")
	if !k {
		return "", "", false
	}
	r := trimProse(right)
	if r == "" {
		return qui, "", true
	}
	if !strings.HasPrefix(r, "—") {
		return "", "", false
	}
	r = strings.TrimLeft(r[len("—"):], " \t")
	if strings.HasPrefix(r, "reason:") {
		raison = trimProse(r[len("reason:"):])
	} else if strings.HasPrefix(r, "motif") {
		t := strings.TrimLeft(r[len("motif"):], " \t")
		if !strings.HasPrefix(t, ":") {
			return "", "", false
		}
		raison = trimProse(t[1:])
	} else {
		return "", "", false
	}
	if raison == "" {
		return "", "", false
	}
	return qui, strings.TrimSuffix(raison, "."), true
}

// parseRemovedGoLine parses "X removed Y from the thread".
func parseRemovedGoLine(s string) (qui, retire string, ok bool) {
	s = strings.TrimSuffix(trimProse(s), ".")
	qui, rest, k := cutToken(s, "removed")
	if !k {
		return "", "", false
	}
	retire, right, k := cutToken(rest, "from the thread")
	if !k {
		return "", "", false
	}
	if r := trimProse(right); (r == "" || r == ".") && qui != "" && retire != "" {
		return qui, retire, true
	}
	return "", "", false
}

// parseRemovedForeignLine parses the removed-from-thread prose (EN and FR).
func parseRemovedForeignLine(s string) (retire, qui string, ok bool) {
	retire, rest, k := cutTokenAny(s, "removed from thread by", "retirée du fil par", "retiré du fil par")
	if !k {
		return "", "", false
	}
	rest = strings.TrimLeft(rest, " \t")
	for _, lead := range []string{"creator ", "le créateur "} {
		if strings.HasPrefix(rest, lead) {
			rest = rest[len(lead):]
			break
		}
	}
	q := trimProse(rest)
	if i := strings.IndexByte(q, ';'); i >= 0 {
		q = trimProse(q[:i])
	}
	q = cutEndLit(q, "(via UI)")
	q = cutEndLit(q, "(par l'interface)")
	qui = trimProse(q)
	if retire == "" || qui == "" {
		return "", "", false
	}
	return retire, qui, true
}

// parseRemovedSysLine parses the session-ended departure prose.
func parseRemovedSysLine(s string) (string, bool) {
	retire, rest, k := cutToken(s, "left the thread:")
	if !k {
		return "", false
	}
	if _, k := cutLit(rest, "session ended"); k && retire != "" {
		return retire, true
	}
	return "", false
}

// parseGatewaySoonSpan extracts the delay of an expiring guest gateway.
func parseGatewaySoonSpan(s string) (string, bool) {
	i := strings.Index(s, "expires in")
	if i < 0 {
		return "", false
	}
	rest := strings.TrimLeft(s[i+len("expires in"):], " \t")
	if rest == "" {
		return "", false
	}
	end := len(rest)
	if j := strings.IndexByte(rest, '.'); j >= 0 {
		end = j
	}
	if j := strings.IndexByte(rest, '('); j >= 0 && j < end {
		end = j
	}
	if rest[:end] == "" {
		return "", false
	}
	return rest[:end], true
}

// parseLaunchReqLine parses the spawn-request prose (EN and FR).
func parseLaunchReqLine(s string) (qui, role string, ok bool) {
	rest := ""
	if r, k := cutLitAny(s, "Spawn requested by", "Lancement demandé par"); !k {
		return "", "", false
	} else {
		rest = r
	}
	i := strings.IndexByte(rest, ':')
	if i < 0 {
		return "", "", false
	}
	qui = trimProse(rest[:i])
	r := rest[i+1:]
	if j := strings.Index(r, "role \""); j >= 0 {
		after := r[j+len("role \""):]
		if e := strings.IndexByte(after, '"'); e > 0 {
			return qui, after[:e], true
		}
	}
	if j := strings.Index(r, "rôle"); j >= 0 {
		if in, _, k := parseQuotedSpan(strings.TrimLeft(r[j+len("rôle"):], " \t")); k {
			return qui, in, true
		}
	}
	return "", "", false
}

// parseLaunchDoneMachine parses the spawn-done prose (EN and FR).
func parseLaunchDoneMachine(s string) (string, bool) {
	rest := ""
	if r, k := cutLitAny(s, "Session spawned on", "Session lancée sur"); !k {
		return "", false
	} else {
		rest = r
	}
	w, _ := takeWord(rest)
	if i := strings.IndexByte(w, '('); i >= 0 {
		w = w[:i]
	}
	return w, w != ""
}

// parseLaunchFailLine parses the spawn-failure prose (EN and FR).
func parseLaunchFailLine(s string) (machine, raison string, ok bool) {
	rest := ""
	if r, k := cutLitAny(s, "Spawn #", "Lancement #"); !k {
		return "", "", false
	} else {
		rest = r
	}
	if _, digitsRest, k2 := parseDigits(rest); !k2 {
		return "", "", false
	} else {
		rest = digitsRest
	}
	if r2, k3 := cutLit(rest, "failed"); k3 {
		rest = r2
	} else if r3, k4 := cutLit(rest, "échoué"); k4 {
		rest = r3
	} else {
		return "", "", false
	}
	before, after, found := strings.Cut(rest, ":")
	if !found {
		return "", "", false
	}
	for _, lead := range []string{"on", "sur"} {
		if r3, k3 := cutLit(before, lead); k3 {
			if w, _ := takeWord(r3); w != "" {
				machine = w
				break
			}
		}
	}
	raison = strings.TrimSuffix(trimProse(after), ".")
	if raison == "" {
		return "", "", false
	}
	return machine, raison, true
}

// parseEndReqLine parses the termination-request prose.
func parseEndReqLine(s string) (qui, session string, ok bool) {
	rest, k := cutLit(s, "Termination requested by")
	if !k {
		return "", "", false
	}
	qui, r, k := cutToken(rest, "for session")
	if !k {
		return "", "", false
	}
	i := strings.Index(r, "(action #")
	if i < 0 {
		return "", "", false
	}
	session = trimProse(r[:i])
	if qui == "" || session == "" {
		return "", "", false
	}
	return qui, session, true
}

// parseEndDoneSession parses the termination-done prose.
func parseEndDoneSession(s string) (string, bool) {
	rest, k := cutLit(s, "Session")
	if !k {
		return "", false
	}
	session, _, k := cutToken(rest, "terminated from Odea")
	return session, k && session != ""
}

// parseEndFailLine parses the termination-failure prose.
func parseEndFailLine(s string) (session, raison string, ok bool) {
	rest, k := cutLit(s, "Termination of session")
	if !k {
		return "", "", false
	}
	session, r, k := cutToken(rest, "failed:")
	if !k {
		return "", "", false
	}
	i := strings.Index(r, "(action #")
	if i < 0 {
		return "", "", false
	}
	raison = trimProse(r[:i])
	if session == "" || raison == "" {
		return "", "", false
	}
	return session, raison, true
}
