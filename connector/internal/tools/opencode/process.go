package opencode

// The turn process lives in the shared spine (tools/turnspine); this file
// keeps the opencode name the adapter's construction and tests use.

import (
	"agora/connector/internal/tools/turnspine"
)

// currentTurn: a started turn (replaceable by tests).
type currentTurn = turnspine.Turn

// startTurnOnFiles: the spine's file-capturing start, under the opencode name.
var startTurnOnFiles = turnspine.StartOnFiles
