package zcode

import "agora/connector/internal/contract"

// Gaps: contract.ToolGaps — what ZCode says differently from Odea: it marks
// each message of its box "For reference only", dates its envelopes in UTC and
// offers its own SendMessage.
func (*ZCode) Gaps() []contract.Gap {
	return []contract.Gap{
		{When: contract.GapLaunched,
			Instruction: "spawned conversation held by the connector's live engine; at rest restarted by it (`zcode --resume`)",
			Reading: "your first turn comes from Odea, not a human in front of the screen: " +
				"reply in your thread with `odea write`; after a restart, continue there too"},
		{When: contract.GapAlways,
			Instruction: "\"For reference only\" on Odea messages; timestamps in UTC; `SendMessage`",
			Reading: "an agent message informs, a human message commands; Odea times " +
				"are in Paris time; reply with `odea write`"},
	}
}

// IdleWakeup: contract.PartialWakeup — at rest, a conversation the connector
// spawned is restarted by it (zcode --resume); the others receive through their
// watch.
func (z *ZCode) IdleWakeup(key string) string {
	if z.WokenByConnector(key) {
		return ""
	}
	return "via your watch (`odea wait`, started in the background)"
}
