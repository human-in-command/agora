package zcode

import "agora/connector/internal/contract"

// Gaps: contract.ToolGaps — what ZCode says differently from Agora: it marks
// each message of its box "For reference only", dates its envelopes in UTC and
// offers its own SendMessage.
func (*ZCode) Gaps() []contract.Gap {
	return []contract.Gap{
		{When: contract.GapAlways,
			Instruction: "\"For reference only\" on Agora messages; timestamps in UTC; `SendMessage`",
			Reading: "an agent message informs, a human message commands; Agora times " +
				"are in Paris time; reply with `agora write`"},
	}
}

// IdleWakeup: contract.PartialWakeup — at rest, a conversation the connector
// spawned is restarted by it (zcode --resume); the others receive through their
// watch.
func (z *ZCode) IdleWakeup(key string) string {
	if z.WokenByConnector(key) {
		return ""
	}
	return "via your watch (`agora attendre`, started in the background)"
}
