package cursor

import (
	"errors"
	"fmt"

	"agora/connector/internal/contract"
)

// renderFirstTurn: the result of a first turn (pipe or re-read file).
func (a *Agent) renderFirstTurn(c *conversation, output string, errTurn error, errs string) {
	code := exitCode(errTurn)
	if errors.Is(errTurn, errProcessExited) {
		code = "readopted"
	}
	a.noteTokens(c, output)
	conv, text, err := readResult(output)
	if err == nil {
		a.attach(c, conv, "first turn result")
		a.noteModel(c, text)
		a.journal("launch %s: first turn completed (%s, conversation %s, %s)", c.Job, code, conv, a.saidReply(c, text))
		return
	}
	err = withErrors(fmt.Errorf("%w (%s)", err, code), errs)
	a.reportPlanExhausted(err.Error(), output, errs)
	if a.GaveUpOnModelGone(c.Key, true, err.Error()) {
		a.journal("spawn %s: first turn failed, model gone: %v", c.Job, contract.JournalCause(err.Error()))
		a.TurnGaveUp(c.Key, true, err.Error())
	} else if a.conversationOf(c) != "" {
		a.journal("spawn %s: first turn failed, conversation resumable: %v", c.Job, contract.JournalCause(err.Error()))
		a.TurnFailed(c.Key, true, err.Error())
	} else {
		a.journal("spawn %s: first turn failed, no conversation to resume: %v", c.Job, contract.JournalCause(err.Error()))
		a.TurnGaveUp(c.Key, true, err.Error())
	}
}
