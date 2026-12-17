package grok

import (
	"errors"
	"fmt"

	"agora/connector/internal/contract"
)

func (a *Agent) renderFirstTurn(c *conversation, output string, errTurn error, errs string) {
	code := exitCode(errTurn)
	if errors.Is(errTurn, errProcessExited) {
		code = "readopted"
	}
	r := ParseOutput(output)
	a.noteResult(c, r)
	if err := r.Err(); err != nil {
		a.reportRateLimit(r, errs)
		err = withErrors(fmt.Errorf("%w (%s)", err, code), errs)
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
		return
	}
	if errTurn != nil && !errors.Is(errTurn, errProcessExited) {
		a.reportRateLimit(r, errs)
	}
	a.journal("launch %s: first turn completed (%s, conversation %s, %s)",
		c.Job, code, a.conversationOf(c), a.saidReply(c, r.Text))
}
