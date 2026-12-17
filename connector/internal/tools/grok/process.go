package grok

import (
	"agora/connector/internal/tools/turnspine"
)

// currentTurn: a started turn (replaceable by tests). It is the spine's own
// turn process — never a wrapper, so its Fingerprint (pid, output files) is
// what the persisted state saves and a restarted connector finds the turn.
type currentTurn = turnspine.Turn
