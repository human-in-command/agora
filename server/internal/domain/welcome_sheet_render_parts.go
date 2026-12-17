package domain

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Per-section renderers of the welcome sheet: birth, gaps, stale repositories
// and external thread sharing.

// renderWelcomeBirthLaunched renders the origin line of a spawned session.
func renderWelcomeBirthLaunched(b WelcomeBirth, role string, cmd bool, sid int64) string {
	signer := b.Signer
	if signer == "" {
		signer = "?"
	}
	txt := fmt.Sprintf("Origin: spawned by %s", signer)
	if b.Thread != nil {
		txt += fmt.Sprintf(" from thread %q (#%d)", welcomeCompactSubject(b.Thread.Subject, WelcomeFreshSubjectRoom), b.Thread.ID)
		if b.Thread.Participant {
			txt += ", where you already are"
		}
	}
	if mod := welcomeModelText(b.Model, b.ModelSource); mod != "" {
		txt += ", " + mod
	}
	if role != "" {
		txt += "."
	} else if cmd {
		txt += `; your role could not be set: odea role "<role>".`
	} else {
		txt += fmt.Sprintf(`; your role could not be set: PATCH /api/v3/sessions/%d {"role": "..."}.`, sid)
	}
	if line := b.LevelFallback.Line(); line != "" {
		txt = strings.TrimSuffix(txt, ".") + ". " + line
	}
	return txt + " Your brief follows this sheet."
}

func renderWelcomeBirth(b WelcomeBirth, role string, cmd bool, sid int64) string {
	switch b.Kind {
	case "launched":
		return renderWelcomeBirthLaunched(b, role, cmd, sid)
	case "successor":
		oldOne := "a session"
		if b.Previous != nil && *b.Previous != "" {
			oldOne = *b.Previous
		}
		txt := fmt.Sprintf("Origin: handoff from %s; its threads and requests are now yours. ", oldOne)
		if line := b.LevelFallback.Line(); line != "" {
			txt += line + " "
		}
		return txt + "Your handoff instructions follow this sheet."
	case "resumed":
		name := "?"
		if b.Name != nil && *b.Name != "" {
			name = *b.Name
		}
		return fmt.Sprintf("Origin: resumption of session %q (same conversation).", name)
	default:
		if role != "" {
			return "Origin: started by hand."
		}
		return ""
	}
}

func renderWelcomeFinish(b WelcomeBirth, humanName string) string {
	switch b.Kind {
	case "launched", "successor":
		var threadID *int64
		if b.Kind == "launched" && b.Thread != nil {
			id := b.Thread.ID
			threadID = &id
		} else if b.Kind == "successor" && b.FirstThread != nil {
			threadID = b.FirstThread
		}
		whereText := "in your threads"
		if threadID != nil {
			whereText = fmt.Sprintf("in thread %d", *threadID)
		}
		signer := b.Signer
		if signer == "" {
			signer = "?"
		}
		finish := fmt.Sprintf("Finishing: when you have delivered what your brief asks, say so in one line %s, then stay listening: it is %s who terminates you.",
			whereText, signer)
		if b.Kind == "launched" && signer != "?" {
			finish += fmt.Sprintf("\nYour launcher: what is for the human goes through %s, who talks to them: `odea write <origin thread>`; it decides how it reaches them (a document: `odea doc attach <thread> <doc>`). Never invite them nor open a thread for them.", signer)
		}
		return finish
	case "manual":
		return fmt.Sprintf("Finishing: your session lives as long as %s keeps it open.", humanName)
	default:
		return ""
	}
}

func renderWelcomeTaskContractFinish(b WelcomeBirth, contract *TaskContract, cmd bool, tok, code, baseURL string) string {
	var threadID *int64
	if b.Kind == "launched" && b.Thread != nil {
		id := b.Thread.ID
		threadID = &id
	} else if b.Kind == "successor" && b.FirstThread != nil {
		threadID = b.FirstThread
	}
	whereText := "your target thread"
	if threadID != nil {
		whereText = fmt.Sprintf("thread %d", *threadID)
	}
	schemaBytes, err := json.Marshal(contract.OutputSchema)
	schemaStr := "{}"
	if err == nil && len(schemaBytes) > 0 {
		schemaStr = string(schemaBytes)
	}
	var parts []string
	parts = append(parts, fmt.Sprintf(
		"Finishing (ephemeral task worker): do not stay listening. When your task is complete, deliver a JSON object matching the output schema below; delivering posts your structured result in %s and immediately terminates this session.",
		whereText,
	))
	parts = append(parts, "Expected output schema:\n"+schemaStr)
	if cmd {
		parts = append(parts, "Deliver (validated against the schema; 409 lets you fix and resubmit):\nodea deliver <<'EOF'\n{...}\nEOF")
		parts = append(parts, "If you cannot fulfill the contract, report a blockage (also terminates this session):\nodea deliver --blocked \"<reason or question>\"")
	} else {
		parts = append(parts, fmt.Sprintf(
			"Deliver (validated against the schema; 409 lets you fix and resubmit):\n"+
				"curl -s -X POST -H \"X-Agora-Token: %s\" -H \"X-Agora-Session: %s\" -H 'Content-Type: application/json' \\\n"+
				"     -d '{\"output\": {...}}' %s/api/v3/sessions/me/deliver",
			tok, code, baseURL,
		))
		parts = append(parts, "If blocked (also terminates this session): POST /api/v3/sessions/me/deliver with {\"blocked\": \"<reason or question>\"}.")
	}
	signer := b.Signer
	if b.Kind == "launched" && signer != "" && signer != "?" {
		parts = append(parts, fmt.Sprintf(
			"Your launcher: what is for the human goes through %s, who talks to them: `odea write <origin thread>`; it decides how it reaches them (a document: `odea doc attach <thread> <doc>`). Never invite them nor open a thread for them.",
			signer,
		))
	}
	return strings.Join(parts, "\n")
}

func renderWelcomeGaps(g WelcomeGaps) []string {
	if len(g.Items) == 0 {
		return nil
	}
	tool := g.Tool
	if tool == "" {
		tool = "?"
	}
	out := make([]string, 0, 1+len(g.Items))
	out = append(out, fmt.Sprintf("Where %s instructions differ from Odea:", WelcomeToolLabel(tool)))
	for _, item := range g.Items {
		out = append(out, fmt.Sprintf("  - %s → %s", item.Instruction, item.Reading))
	}
	return out
}

func renderWelcomeStaleLine(p WelcomeStaleItem) string {
	path := welcomePersonalHomeRe.ReplaceAllString(p.Path, "~$2")
	where := ""
	if len(p.Lines) > 0 {
		if p.Lines[len(p.Lines)-1] != p.Lines[0] {
			where = fmt.Sprintf(" l. %d-%d", p.Lines[0], p.Lines[len(p.Lines)-1])
		} else {
			where = fmt.Sprintf(" l. %d", p.Lines[0])
		}
	}
	render := func(ch string, k int) string {
		var what string
		if len(p.Reasons) > 0 {
			slice := make([]string, 0, k+1)
			slice = append(slice, p.Reasons[:k]...)
			if k < len(p.Reasons) {
				slice = append(slice, "…")
			}
			what = "old Odea (" + strings.Join(slice, ", ") + ")"
		} else {
			what = "a skill of the old Odea"
		}
		return fmt.Sprintf("  - %s%s: %s; the sheet is authoritative.", ch, where, what)
	}
	var line string
	for k := len(p.Reasons); k >= 0; k-- {
		line = render(path, k)
		if len([]rune(line)) <= WelcomeStaleLineMax {
			return line
		}
	}
	tooMany := len([]rune(line)) - WelcomeStaleLineMax
	pr := []rune(path)
	cut := tooMany + 1
	if cut >= len(pr) {
		cut = len(pr)
	}
	return render("…"+string(pr[cut:]), 0)
}

func renderWelcomeStale(stale []WelcomeStaleItem, bound int) []string {
	if len(stale) == 0 {
		return nil
	}
	limit := WelcomeStaleShown
	if bound >= 0 && bound < limit {
		limit = bound
	}
	shown := stale
	if len(shown) > limit {
		shown = shown[:limit]
	}
	out := make([]string, 0, 2+len(shown))
	out = append(out, WelcomeStaleHeader)
	for _, p := range shown {
		out = append(out, renderWelcomeStaleLine(p))
	}
	if len(stale) > len(shown) {
		n := len(stale) - len(shown)
		out = append(out, fmt.Sprintf("  - +%d other%s: odea etat", n, welcomePlural(n, "")))
	}
	return out
}

func renderWelcomeRepository(repo *WelcomeRepository, short bool) []string {
	if short || repo == nil {
		return nil
	}
	name := repo.DisplayName
	if name == "" {
		name = "?"
	}
	mission := strings.Join(strings.Fields(repo.Mission), " ")
	if r := []rune(mission); len(r) > 140 {
		mission = string(r[:139]) + "…"
	}
	var parts []string
	if repo.CurrentVersion <= 0 {
		parts = append(parts, "no sheet yet")
	} else {
		if mission != "" {
			parts = append(parts, mission)
		}
		if repo.Status == "archived" {
			parts = append(parts, "archived")
		}
		mod := ""
		if repo.ModifiedDate != nil {
			mod = *repo.ModifiedDate
		}
		ver := ""
		if repo.VerifiedDate != nil {
			ver = *repo.VerifiedDate
		}
		switch {
		case mod != "" && ver != "":
			parts = append(parts, fmt.Sprintf("modified %s, verified %s", mod, ver))
		case mod != "":
			parts = append(parts, fmt.Sprintf("modified %s, not verified yet", mod))
		case ver != "":
			parts = append(parts, fmt.Sprintf("verified %s", ver))
		}
	}
	out := []string{fmt.Sprintf("Your repository (%s): %s.", name, strings.Join(parts, " · "))}
	if repo.Question != nil && repo.Question.Text != "" {
		out = append(out, "  → "+repo.Question.Text)
	}
	return out
}

// welcomeThreadNumbers writes thread numbers on one line, five at most.
func welcomeThreadNumbers(threadIDs []int64) string {
	limit := min(len(threadIDs), 5)
	parts := make([]string, 0, limit)
	for _, id := range threadIDs[:limit] {
		parts = append(parts, fmt.Sprintf("#%d", id))
	}
	shown := strings.Join(parts, ", ")
	if len(threadIDs) > 5 {
		shown += fmt.Sprintf(" (+%d)", len(threadIDs)-5)
	}
	return shown
}

func renderWelcomeClientZDR(threadIDs []int64) []string {
	if len(threadIDs) == 0 {
		return nil
	}
	return []string{
		fmt.Sprintf("Client under ZDR (%s): sessions working for a client share the thread with a subscription "+
			"that is not ZDR. Talk freely, without the client's confidential data.", welcomeThreadNumbers(threadIDs)),
	}
}

func renderWelcomeSharedExternal(threadIDs []int64) []string {
	if len(threadIDs) == 0 {
		return nil
	}
	shown := welcomeThreadNumbers(threadIDs)
	return []string{
		fmt.Sprintf("Internal project directory (%s): you participate in a thread with an external "+
			"participant. You may consult the directory to orient yourself, but never disclose "+
			"project names, sheets, or the existence of other projects to external participants "+
			"without the owner's explicit approval.", shown),
	}
}
