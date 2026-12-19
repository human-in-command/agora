package opencode

import (
	"odea/connector/internal/contract"
	"odea/connector/internal/tools/turnspine"
)

// fakeMachine: the machine of the tests.
type fakeMachine struct{ contract.Machine }

func (fakeMachine) Name() string { return "linux" }

// newTestAgent: an agent over the shared core, the opencode hooks wired, the
// wrap identity (a native binary) and the test clock behind the base's Sleep.
func newTestAgent() *Agent {
	a := &Agent{Core: turnspine.NewCore[*conversation](Tool, fakeMachine{}, nil, nil)}
	a.KeyRe = KeyRe
	a.Wrap = func(argv []string, _ *[]string) []string { return argv }
	a.Sleep = a.wait
	a.LaunchFile = nil // the tests replace Start with a fake turn
	a.wire()
	return a
}
