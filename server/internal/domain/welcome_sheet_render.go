package domain

import (
	"fmt"
	"strings"
	"time"
)

// Welcome sheet text rendering.

// RenderWelcomeSheet renders WelcomeData as plain text in full without
// truncating sections or lists to a character budget.
func RenderWelcomeSheet(d WelcomeData, now time.Time) string {
	return renderWelcomeSheetBounded(d, now, -1)
}

// renderWelcomeInvitations renders the accepted pending invitations (§12).
func renderWelcomeInvitations(d WelcomeData, cmd bool, bound int) []string {
	var lines []string
	shownInvs := welcomeSliceBound(d.Invitations, bound)
	for _, inv := range shownInvs {
		readCmd := fmt.Sprintf("GET /api/v3/threads/%d/messages", inv.ThreadID)
		if cmd {
			readCmd = fmt.Sprintf("odea read %d", inv.ThreadID)
		}
		lines = append(lines, fmt.Sprintf(
			"Thread %q (#%d) has been waiting for you since %s (invited by %s): your session joined it — %s.",
			welcomeCompactSubject(inv.Subject, WelcomeSubjectRoom), inv.ThreadID,
			inv.Since.In(LocationOrUTC(d.Location)).Format("02/01 15:04"),
			inv.InvitedBy, readCmd))
	}
	if len(d.Invitations) > len(shownInvs) {
		n := len(d.Invitations) - len(shownInvs)
		cmdHint := "GET /api/v3/threads"
		if cmd {
			cmdHint = "odea threads"
		}
		lines = append(lines, fmt.Sprintf("+%d other thread%s waiting for you the same way: %s",
			n, welcomePlural(n, ""), cmdHint))
	}
	return lines
}

// renderWelcomeThreads renders fresh and other open threads with the hidden
// count (§13).
func renderWelcomeThreads(th WelcomeThreads, cmd bool, bound int) []string {
	var lines []string
	fresh := welcomeSliceBound(th.Items, bound)
	var others []WelcomeCompactThread
	if bound < 0 {
		others = th.Others
	} else {
		rem := bound - len(fresh)
		if rem < 0 {
			rem = 0
		}
		others = welcomeSliceBound(th.Others, rem)
	}
	hidden := th.Hidden + (len(th.Items) - len(fresh)) + (len(th.Others) - len(others))
	if len(fresh) > 0 {
		parts := make([]string, 0, len(fresh))
		for _, t := range fresh {
			parts = append(parts, welcomeFreshThreadPart(t))
		}
		lines = append(lines, fmt.Sprintf("Fresh threads (%d): %s", th.Total, strings.Join(parts, " · ")))
	}
	if len(others) > 0 {
		parts := make([]string, 0, len(others))
		for _, t := range others {
			parts = append(parts, fmt.Sprintf("%q (#%d)", welcomeCompactSubject(t.Subject, WelcomeSubjectRoom), t.ID))
		}
		lines = append(lines, fmt.Sprintf("Other open threads (%d): %s", th.OthersTotal, strings.Join(parts, " · ")))
	}
	if hidden > 0 {
		moreCmd := "GET /api/v3/threads"
		if cmd {
			moreCmd = "odea threads"
		}
		moreItems := fmt.Sprintf("+%d more: %s", hidden, moreCmd)
		if len(fresh) > 0 || len(others) > 0 {
			lines[len(lines)-1] += " · " + moreItems
		} else {
			lines = append(lines, "Open threads: "+moreItems)
		}
	}
	return lines
}

// welcomeFreshThreadPart renders one fresh thread entry with its mandate and goal.
func welcomeFreshThreadPart(t WelcomeFreshThread) string {
	p := fmt.Sprintf("%q (#%d)", welcomeCompactSubject(t.Subject, WelcomeFreshSubjectRoom), t.ID)
	if t.Mandate != nil && t.Mandate.Holder != "" {
		p += fmt.Sprintf(" — mandate: %s (%s)", t.Mandate.Holder, t.Mandate.Mode)
	}
	if t.Goal != nil && *t.Goal != "" {
		g := welcomeCompactSubject(*t.Goal, WelcomeGoalRoom)
		if t.GoalStale {
			when := ""
			if t.GoalDate != nil && *t.GoalDate != "" {
				when = ", of " + *t.GoalDate
			}
			p += fmt.Sprintf(" [stale goal%s: %s]", when, g)
		} else {
			p += fmt.Sprintf(" [goal: %s]", g)
		}
	}
	return p
}

// renderWelcomeUnread renders the "To read" line (§14).
func renderWelcomeUnread(ur []WelcomeCompactThread, cmd bool, bound int) []string {
	if len(ur) == 0 {
		return nil
	}
	nUR := WelcomeUnreadShown
	if bound >= 0 && bound < nUR {
		nUR = bound
	}
	shownUR := ur
	if len(shownUR) > nUR {
		shownUR = shownUR[:nUR]
	}
	parts := make([]string, 0, len(shownUR)+1)
	for i, t := range shownUR {
		what := fmt.Sprintf("%d in ", t.Unreceived)
		if i == 0 {
			what = fmt.Sprintf("%d %s in ", t.Unreceived, welcomePlural(t.Unreceived, "message"))
		}
		readCmd := fmt.Sprintf("GET /api/v3/threads/%d/messages", t.ID)
		if cmd {
			readCmd = fmt.Sprintf("odea read %d --new", t.ID)
		}
		parts = append(parts, fmt.Sprintf("%s%q (#%d) (%s)",
			what, welcomeCompactSubject(t.Subject, WelcomeSubjectRoom), t.ID, readCmd))
	}
	if len(ur) > len(shownUR) {
		n := len(ur) - len(shownUR)
		moreCmd := "GET /api/v3/threads"
		if cmd {
			moreCmd = "odea threads"
		}
		parts = append(parts, fmt.Sprintf("+%d other thread%s: %s", n, welcomePlural(n, ""), moreCmd))
	}
	return []string{"To read: " + strings.Join(parts, " · ") + "; what precedes your arrival does not reach you on its own."}
}

// renderWelcomeRequests renders the waiting requests block (§15).
func renderWelcomeRequests(rq WelcomeRequests, cmd bool) []string {
	if len(rq.Items) == 0 {
		return nil
	}
	var lines []string
	parts := make([]string, 0, len(rq.Items))
	for _, r := range rq.Items {
		st := welcomeRequestStateLabel(r.State)
		if (r.State == "in_progress" || r.State == "en_cours") && r.ETAMinutes != nil && *r.ETAMinutes > 0 {
			st += fmt.Sprintf(" (≈%d min)", *r.ETAMinutes)
		}
		from := r.From
		if r.External {
			from += " (external)"
		}
		parts = append(parts, fmt.Sprintf("request #%d from %s in #%d, %s — %s",
			r.ID, from, r.Thread.ID, r.Ago, st))
	}
	more := ""
	if rq.More {
		moreCmd := "GET /api/v3/me/requests"
		if cmd {
			moreCmd = "odea requests"
		}
		more = fmt.Sprintf(" · +%d more: %s", rq.Total-len(rq.Items), moreCmd)
	}
	lines = append(lines, fmt.Sprintf("Waiting on you (%d): %s%s", rq.Total, strings.Join(parts, " · "), more))
	if cmd {
		lines = append(lines, `  → odea status <id> in_progress [--eta <min>] then odea status <id> done --result "..."`)
	} else {
		lines = append(lines, `  → POST /api/v3/requests/<id>/status {"state": "in_progress", "eta_minutes"?} then {"state": "done", "result": "..."}`)
	}
	return lines
}

// renderWelcomeBreadcrumbs renders the Ariane thread line (§16).
func renderWelcomeBreadcrumbs(bc WelcomeBreadcrumbs, cmd bool) []string {
	if len(bc.Items) == 0 {
		return nil
	}
	parts := make([]string, 0, len(bc.Items))
	for _, b := range bc.Items {
		parts = append(parts, b.Line)
	}
	more := ""
	if bc.More {
		moreCmd := "GET /api/v3/breadcrumbs"
		if cmd {
			moreCmd = "odea breadcrumbs"
		}
		more = fmt.Sprintf(" · +%d more: %s", bc.Total-len(bc.Items), moreCmd)
	}
	return []string{fmt.Sprintf("Ariane thread (%d): %s%s", bc.Total, strings.Join(parts, " · "), more)}
}

// renderWelcomeNaming renders the origin line, or the provisional-name notice
// with its rename command (§2).
func renderWelcomeNaming(d WelcomeData, role string, cmd bool, sid int64, tok, code string) []string {
	if birthLine := renderWelcomeBirth(d.Birth, role, cmd, sid); birthLine != "" {
		return []string{birthLine}
	}
	if role != "" {
		return nil
	}
	lines := []string{fmt.Sprintf(
		"Your session is named %q (#%d): a provisional name, drawn at random. "+
			"Give it its real name — your role (if the human told you \"you will be X\", it is X): "+
			"you are addressed as %s#<name>. Set it now:",
		d.Session.Code, sid, d.Identity.Handle)}
	if cmd {
		lines = append(lines, `odea role "<role>"`)
	} else {
		lines = append(lines, fmt.Sprintf(
			"curl -s -X PATCH -H \"X-Agora-Token: %s\" -H \"X-Agora-Session: %s\" "+
				"-H 'Content-Type: application/json' \\\n"+
				"     -d '{\"role\": \"...\"}' %s/api/v3/sessions/%d",
			tok, code, d.BaseURL, sid))
	}
	lines = append(lines, "  (for the next startups: ODEA_ROLE=<role> in the environment.)")
	return lines
}

// renderWelcomeAskHuman renders the "Ask <human>" block, command or API form
// (§11).
func renderWelcomeAskHuman(d WelcomeData, cmd, ps bool, humanName, humanHandle, tok, code, psPath string) []string {
	if cmd {
		lines := []string{fmt.Sprintf(
			"Ask %s, only in a thread they are in (else via your parent session) — "+
				"your card lands alone in \"For you\": write it for someone "+
				"who has read nothing. Without a real choice, without --option: open question. Ready to copy:",
			humanName)}
		questionCmd := fmt.Sprintf(
			"odea ask <id> --to %s --option \"option A — its impact on one line\" "+
				"--option \"option B — the same\" --recommend 1",
			humanHandle)
		if ps {
			lines = append(lines, welcomeTextToPSFile(psPath, "The problem: ...; what it changes: ...")+
				fmt.Sprintf("\n%s --file %s", questionCmd, psPath))
		} else {
			lines = append(lines, fmt.Sprintf("%s <<'EOF'\nThe problem: ...; what it changes: ...\nEOF", questionCmd))
		}
		return lines
	}
	lines := []string{fmt.Sprintf(
		"Ask %s — the gesture: a request that stands on its own. The context "+
			"in the content (the problem, what it changes), `request.recipients` naming the "+
			"human, `options` with the impact of each choice on one line, `recommandee` "+
			"(without a real choice to offer: `question: true` without `options`, an open "+
			"question) — poorer, it leaves with the `question_trop_pauvre` reminder. "+
			"Their card lands alone in \"For you\" without your thread: "+
			"write it for someone who has read nothing, only in a thread they are already in "+
			"(otherwise go through your parent session, never invite them). Ready to copy:",
		humanName)}
	lines = append(lines, fmt.Sprintf(
		"curl -s -H \"X-Agora-Token: %s\" -H \"X-Agora-Session: %s\" "+
			"-H 'Content-Type: application/json' \\\n"+
			"     -d '{\"content\": \"The problem: ...; what it changes: ...\", "+
			"\"request\": {\"question\": true, \"recipients\": [\"%s\"], "+
			"\"options\": [\"option A — its impact on one line\", "+
			"\"option B — its impact on one line\"], \"recommended\": 0}}' "+
			"%s/api/v3/threads/<id>/messages",
		tok, code, humanHandle, d.BaseURL))
	return lines
}

// renderWelcomeCommandsPtrBlock renders the commands block or API pointer (§18).
func renderWelcomeCommandsPtrBlock(d WelcomeData, cmd bool, sid int64) []string {
	if cmd {
		if d.Short {
			lines := []string{WelcomeCommandsPtr}
			if len(d.Invitations) == 0 {
				lines = append(lines, WelcomeDirectoryWhen)
			}
			return lines
		}
		lines := []string{WelcomeCommandsHeader, strings.TrimRight(d.Commands, "\n")}
		if len(d.Invitations) == 0 {
			lines = append(lines, WelcomeProjectsLine)
		}
		lines = append(lines, WelcomeDirectoryLine, WelcomeDoubtLine)
		return lines
	}
	if d.Short {
		return []string{fmt.Sprintf("API: full sheet GET /api/v3/sessions/%d/welcome, API alone GET /api/v3/capabilities.md.", sid)}
	}
	return []string{WelcomeAPIPointer}
}

// renderWelcomeWritesAndFinish closes the sheet with the write examples and the
// finishing line, command or API form (§19).
func renderWelcomeWritesAndFinish(lines []string, d WelcomeData, cmd, ps bool, sid int64, code, tok, psPath, finish string) string {
	if cmd {
		if ps {
			lines = append(lines, "Write (PowerShell: the text in a UTF-8 file, never through a pipe):")
			lines = append(lines, welcomeTextToPSFile(psPath, "your text, accents and line breaks included")+
				fmt.Sprintf("\nodea write <id> --text-file %s", psPath))
		} else {
			lines = append(lines, "Write (text as is):")
			lines = append(lines, "odea write <id> <<'EOF'\nyour text, accents and line breaks included\nEOF")
		}
		lines = append(lines, fmt.Sprintf("Options: --reply-to <m>, --summary \"...\" (200 characters at most; over 1,500 characters, add a one-line --summary: the human reads the summary first, and the full message in one click); your session not recognized: -s %s.", code))
		if finish != "" {
			lines = append(lines, finish)
		}
		return strings.Join(lines, "\n") + "\n"
	}

	lines = append(lines, fmt.Sprintf(
		"Access: headers X-Agora-Token (the machine's token, %s) and X-Agora-Session: %d (the number or the code %q); read GET /api/v3/threads/<id>/messages.",
		tok, sid, code))
	lines = append(lines, "Write (raw text — accents, quotes, line breaks as is):")
	lines = append(lines, fmt.Sprintf(
		"curl -s -H \"X-Agora-Token: %s\" -H \"X-Agora-Session: %s\" "+
			"-H 'Content-Type: text/plain' \\\n"+
			"     --data-binary @- %s/api/v3/threads/<id>/messages <<'EOF'\n"+
			"your text, accents and line breaks included\n"+
			"EOF",
		tok, code, d.BaseURL))
	lines = append(lines, `Optional fields (summary: 200 characters at most — over 1,500 characters, add a one-line summary: the human reads the summary first, and the full message in one click; reply_to, request...): the same POST in JSON, -H 'Content-Type: application/json' -d '{"content": "...", "summary": "..."}'.`)
	if finish != "" {
		lines = append(lines, finish)
	}
	return strings.Join(lines, "\n") + "\n"
}

// welcomeSessionStr reads an optional string field.
func welcomeSessionStr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// renderWelcomeSessionLines renders the session rename/whoami line (§5) and the
// declared presence (§6).
func renderWelcomeSessionLines(d WelcomeData, cmd bool, role string, sid int64, now time.Time) []string {
	var lines []string
	if cmd {
		if role != "" {
			lines = append(lines, `Your session: odea role "..." renames it, odea whoami shows it.`)
		}
	} else {
		sessName := d.Session.Code
		suffix := ", provisional name"
		if role != "" {
			sessName = role
			suffix = fmt.Sprintf(", code %s", d.Session.Code)
		}
		lines = append(lines, fmt.Sprintf(
			"Your session: %q (#%d%s) — its name is its role: PATCH /api/v3/sessions/%d {\"role\": \"...\"} "+
				"sets or changes it (null clears it). Sessions of your agent on this machine: "+
				"GET /api/v3/sessions/candidates?agent_type=%s&repo=%s.",
			sessName, sid, suffix, sid, d.Identity.AgentType, d.Identity.Repo))
	}
	if d.Session.Presence != nil && *d.Session.Presence != "" {
		presLabel := welcomePresenceLabel(*d.Session.Presence)
		note := ""
		if d.Session.PresenceNote != nil && *d.Session.PresenceNote != "" {
			note = fmt.Sprintf(" (%s)", *d.Session.PresenceNote)
		}
		pres := fmt.Sprintf("%s%s, stated at %s", presLabel, note, welcomeHM(d.Session.PresenceAt, now, d.Location))
		if cmd {
			lines = append(lines, fmt.Sprintf("Your presence: %s — odea presence available|busy|away [--note \"...\"].", pres))
		} else {
			lines = append(lines, fmt.Sprintf("Your presence: %s — PATCH /api/v3/sessions/%d {\"presence\": \"available\"|\"busy\"|\"away\", \"presence_note\": \"...\"} states it (null clears it); the others see it in the pulse and the threads.", pres, sid))
		}
	}
	return lines
}

func renderWelcomeSheetBounded(d WelcomeData, now time.Time, bound int) string {
	cmd := d.Access == "command"
	sid := d.Session.ID
	code := d.Session.Code
	if code == "" {
		code = fmt.Sprintf("%d", sid)
	}
	role := ""
	if d.Session.Role != nil {
		role = *d.Session.Role
	}
	ps := cmd && UnderPowerShell(welcomeSessionStr(d.Session.OS), welcomeSessionStr(d.Session.Shell))
	psPath := fmt.Sprintf(`$env:TEMP\odea-%s.txt`, code)
	tok := fmt.Sprintf("$(cat %s)", WelcomeTokenFileHint)

	var lines []string

	// 1. Identity header line
	lines = append(lines, fmt.Sprintf("Odea — you are %s (%s, repository %s), %s (#%d).",
		d.Identity.Handle, WelcomeToolLabel(d.Identity.AgentType), d.Identity.Repo,
		welcomeWho(d.Session.Code, role), sid))

	lines = append(lines, renderWelcomeNaming(d, role, cmd, sid, tok, code)...)

	// 3. [socle] authority hierarchy
	if len(d.BaseRules) > 0 {
		lines = append(lines, WelcomeBaseLine(d.BaseRules))
	}

	// Announcements this session has not received yet (#44)
	lines = append(lines, renderWelcomeNews(d.News)...)

	// 4. Tool capability gaps (_gaps)
	lines = append(lines, renderWelcomeGaps(d.Gaps)...)

	lines = append(lines, renderWelcomeSessionLines(d, cmd, role, sid, now)...)

	// 7. Repository summary + prioritized question (full sheet only)
	lines = append(lines, renderWelcomeRepository(d.Repository, d.Short)...)

	// 8. External-thread confidentiality notice
	lines = append(lines, renderWelcomeSharedExternal(d.SharedExternalThreads)...)
	lines = append(lines, renderWelcomeClientZDR(d.ClientZDRThreads)...)

	// 10. Outdated guides/skills (_stale)
	lines = append(lines, renderWelcomeStale(d.Stale, bound)...)

	// 11. Ask <human> block
	humanHandle := "<human>"
	if d.QuestionHuman.Handle != nil && *d.QuestionHuman.Handle != "" {
		humanHandle = *d.QuestionHuman.Handle
	}
	humanName := strings.SplitN(humanHandle, "@", 2)[0]
	if d.QuestionHuman.Name != nil && *d.QuestionHuman.Name != "" {
		humanName = *d.QuestionHuman.Name
	}
	lines = append(lines, renderWelcomeAskHuman(d, cmd, ps, humanName, humanHandle, tok, code, psPath)...)

	lines = append(lines, renderWelcomeInvitations(d, cmd, bound)...)

	lines = append(lines, renderWelcomeThreads(d.Threads, cmd, bound)...)

	lines = append(lines, renderWelcomeUnread(d.Threads.Unread, cmd, bound)...)

	lines = append(lines, renderWelcomeRequests(d.Requests, cmd)...)

	lines = append(lines, renderWelcomeBreadcrumbs(d.Breadcrumbs, cmd)...)

	// 17. Conduct rules ([fiche]) + PowerShell reminder
	lines = append(lines, "Odea rules:")
	for _, r := range d.Rules {
		lines = append(lines, "  - "+r)
	}
	if ps {
		lines = append(lines, "  - "+WelcomePSReminder)
	}

	lines = append(lines, renderWelcomeCommandsPtrBlock(d, cmd, sid)...)

	// 19. Write examples & Finishing line
	finish := ""
	if d.TaskContract != nil {
		finish = renderWelcomeTaskContractFinish(d.Birth, d.TaskContract, cmd, tok, code, d.BaseURL)
	} else if !d.Short {
		finish = renderWelcomeFinish(d.Birth, humanName)
	}
	return renderWelcomeWritesAndFinish(lines, d, cmd, ps, sid, code, tok, psPath, finish)
}

func welcomeWho(code, role string) string {
	if role != "" {
		return fmt.Sprintf("session %q · %s", code, role)
	}
	return fmt.Sprintf("session %q", code)
}

func welcomeCompactSubject(subject string, room int) string {
	s := strings.Join(strings.Fields(subject), " ")
	r := []rune(s)
	if len(r) > room {
		return string(r[:room-1]) + "…"
	}
	return s
}

func welcomePlural(n int, word string) string {
	if n > 1 {
		return word + "s"
	}
	return word
}

func welcomeSliceBound[T any](items []T, bound int) []T {
	if bound < 0 || len(items) <= bound {
		return items
	}
	return items[:bound]
}

func welcomePresenceLabel(p string) string {
	switch p {
	case "disponible", "available":
		return "available"
	case "occupee", "busy":
		return "busy"
	case "absente", "away":
		return "away"
	default:
		return p
	}
}

func welcomeRequestStateLabel(st string) string {
	switch st {
	case "en_attente", "pending":
		return "not received yet"
	case "recu", "received":
		return "received, not started"
	case "en_cours", "in_progress":
		return "in progress"
	default:
		return st
	}
}

func welcomeHM(t *time.Time, now time.Time, loc *time.Location) string {
	if t == nil {
		return "?"
	}
	loc = LocationOrUTC(loc)
	pt := t.In(loc)
	pn := now.In(loc)
	if pt.Year() == pn.Year() && pt.Month() == pn.Month() && pt.Day() == pn.Day() {
		return pt.Format("15:04")
	}
	return pt.Format("02/01 15:04")
}

func welcomeTextToPSFile(path, text string) string {
	return fmt.Sprintf("Set-Content -Encoding UTF8 -Path %s -Value @'\n%s\n'@", path, text)
}

func welcomeModelText(model, source *string) string {
	src := ""
	if source != nil {
		src = *source
	}
	mod := ""
	if model != nil {
		mod = *model
	}
	srcLabels := map[string]string{
		"agora":       "Odea default",
		"demande":     "requested",
		"requested":   "requested",
		"arbitrage":   "arbitration",
		"arbitration": "arbitration",
	}
	if label, ok := srcLabels[src]; ok && mod != "" {
		return fmt.Sprintf("model %s (%s)", mod, label)
	}
	if src != "" {
		return "model: tool default"
	}
	if mod != "" {
		return fmt.Sprintf("model %s", mod)
	}
	return ""
}
