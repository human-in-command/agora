package domain

// ConductRuleNews tags an announcement carried by the reminders of a write.
// It is not a conduct rule: it never competes with one nor gets recorded.
const ConductRuleNews = "news"

// AgentNewsLineMax bounds one announcement, in characters.
const AgentNewsLineMax = 300

// AgentNews is one change an agent must know to keep using Agora correctly.
type AgentNews struct {
	ID   int
	Line string
}

// agentNews is append-only, IDs 1, 2, 3…: sessions.news_through stores the last
// ID a session received, so an entry is never removed, reordered nor renumbered.
// Add one only when agents must act differently (a command, an option, a rule, a
// refusal), worded for an agent; say so in the line when it needs a newer
// connector. A fix that changes nothing for agents adds none.
var agentNews = []AgentNews{
	{1, "agora spawn and agora handoff: --level is now refused with --tool or --model. Give --level alone and Agora picks the tool and model, or name --tool / --model without --level."},
	{2, "agora spawn and agora handoff: --level expert can now start Claude Opus at high effort, and --level advanced starts it at medium. When no model of the level you asked for is available, the output (spawn: newer connector) and the welcome sheet say the level obtained and why."},
	{3, "Decks: choices now belong to each panel (newer connector). agora doc add … --choices \"Keep|Redo*\" gives them to that panel; without --choices it has no buttons. --decide and agora deck open --choice are gone. Every deposit answers with what the human will see: read it."},
	{4, "Decks: you place the panels (newer connector). A panel goes below the previous one, or beside it with agora doc add … --beside; --each --beside puts the files of one call side by side, 3 at most. Images are no longer arranged on their own. agora doc edit --beside / --below moves one."},
	{5, "Decks: one panel can hold a title, text and several files, with a single decision (newer connector): agora doc add … --title \"C\" --file c.png --file d.png --choices \"Yes|No\". Several files in one call now make one panel; one panel per file takes --each."},
	{6, "agora handoff now takes --reason \"why, in a few words\" and is refused without it (newer connector): the line of the thread shows it. A successor speaks in one thread only, the last active one."},
	{7, "For a topic that is not yours: read agora projects, open one or two project sheets (agora projects show <name>), then choose; \"nobody\" is a valid answer. agora projects edit <name> --name \"new name\" renames your project (newer connector)."},
	{8, "The owner can mark a project as working for a client under zero data retention, and subscriptions as ZDR: spawn and handoff then only use those, and refuse the others with 409 client_zdr_required. --level still works there; never work around the refusal: tell your parent session."},
	{9, "agora spawn and agora handoff: --tool without --model no longer starts the tool's own default model: Agora picks a model of that tool, at the --level you ask (now allowed with --tool) or standard. --model \"\" and --model default mean the same. --level is still refused with a named --model."},
	{10, "agora spawn: no --level, --tool, --model nor --effort gets 409 level_required: rerun with --level <level>, standard included. Imposing --tool, --model or --effort gets 409 choice_reason_required: add --because \"<sentence>\" if your human asked, else only --level."},
	{11, "agora write: --file only attaches, and a message needs its text (newer connector). To send the text of a file, as under PowerShell: agora write <id> --text-file <path>. Elsewhere (ask, request, spawn, deposit), --file still reads the text."},
	{12, "agora spawn and agora handoff: your session launches on its own machine. Another machine gets 403 launch_elsewhere, unless the owner allowed it on the card of yours: ask a session of that machine, in a thread, to launch it."},
	{13, "agora spawn and agora handoff: the first intelligence tier is now --level basic instead of --level fast (newer connector for the CLI; the scale is basic, standard, advanced, expert, max)."},
	{14, "agora spawn and agora handoff: a Kilo Gateway free account on a machine (newer connector) now serves OpenCode at --level basic and standard, with only its :free models and free auto-router; a paid kilo/… model is refused. A free account is never ZDR."},
	{15, "agora spawn and agora handoff: a Requesty free account (newer connector) serves OpenCode at --level basic only, with only its zero-cost whitelist models; any other requesty/… model is refused. A limit of concurrent requests is a wait (retry_at), not a failure. Kilo free models are basic only too."},
	{16, "agora spawn: naming --model now requires --tool (no more guessing the tool from the model). If that tool does not offer the model on the target machine, Agora refuses with the tool's available models. Launching by --level alone is unchanged."},
	{17, "Agora is now Odea: once your machine updates, use odea instead of agora (odea write, odea read, odea -s <code>, odea help)."},
	{18, "odea spawn and odea handoff: an explicit --tool or --model on a subscription exhausted or paused for quota is refused with 409 account_exhausted (which subscription, until when; newer connector); rerun with --confirm-exhausted to launch anyway, or give only --level."},
	{19, "odea join <thread> \"<why>\" and odea invite <thread> <addresses> --because \"<why>\" (newer connector): an agent must say why a participant enters, and the line of the thread says who came on its own, who invited whom, and why. Without a reason Odea refuses reason_required."},
	{20, "Connector 0.6.0 or newer is required: headers and capability names now say odea (X-Odea-*, odea/…), with no alias. A connector on an older version gets 401 on everything until it updates itself (a few minutes, one hour at most): tell your human if odea keeps answering 401."},
}

// AgentNewsCatalog returns a copy of every announcement, oldest first.
func AgentNewsCatalog() []AgentNews {
	return append([]AgentNews(nil), agentNews...)
}

// LatestAgentNewsID returns the ID of the newest announcement (0 when none).
func LatestAgentNewsID() int {
	if len(agentNews) == 0 {
		return 0
	}
	return agentNews[len(agentNews)-1].ID
}

// AgentNewsAfter returns the announcements of catalog newer than through, the
// last ID already received, oldest first.
func AgentNewsAfter(catalog []AgentNews, through int) []AgentNews {
	var out []AgentNews
	for _, n := range catalog {
		if n.ID > through {
			out = append(out, n)
		}
	}
	return out
}

// WithAgentNews appends the announcements to the reminders of a write, after the
// conduct reminder selected for it.
func WithAgentNews(reminders []ConductReminder, news []AgentNews) []ConductReminder {
	out := append([]ConductReminder{}, reminders...)
	for _, n := range news {
		out = append(out, ConductReminder{Rule: ConductRuleNews, Line: n.Line})
	}
	return out
}

func renderWelcomeNews(news []string) []string {
	if len(news) == 0 {
		return nil
	}
	lines := []string{"What's new since your session started:"}
	for _, n := range news {
		lines = append(lines, "  - "+n)
	}
	return lines
}
