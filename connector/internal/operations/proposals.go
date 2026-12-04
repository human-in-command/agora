// Proposals on another's block are retired: `block propose` and `proposal *`
// return a soft retired refusal guiding callers to `agora doc reply`.
package operations

import (
	"agora/connector/internal/local"
)

func retiredProposalRefusal(thread string) error {
	target := "<thread>"
	if thread != "" {
		target = thread
	}
	return &local.LocalRefusal{
		Code:     "retired",
		Why:      "proposals are retired",
		WhatToDo: "leave a remark instead: agora doc reply " + target + " <n>.<block>",
	}
}

func (g *Operations) blockPropose(a A, _ *string) (Output, error) {
	return Output{}, retiredProposalRefusal(a.s("thread"))
}

func (g *Operations) proposal(a A, _ *string) (Output, error) {
	return Output{}, retiredProposalRefusal(a.s("thread"))
}
