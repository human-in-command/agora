package cursor

import "agora/connector/internal/contract"

// Gaps: contract.ToolGaps — what cursor-agent says differently from Agora,
// for a session it spawns: welcome sheet, rules and brief reach it as a user's
// query, and its AskQuestion tool waits for an answer nobody gives (`-p`, no
// screen). The IDE declares none: a human is in front of it, AskQuestion reaches
// them.
func (*Agent) Gaps() []contract.Gap {
	return []contract.Gap{
		{When: contract.GapLaunched,
			Instruction: "your first message arrives as a \"USER\" query; `AskQuestion` tool",
			Reading: "it comes from Agora, not from a human in front of the screen: nobody reads `AskQuestion`; " +
				"reach the human with `agora ask`"},
	}
}
