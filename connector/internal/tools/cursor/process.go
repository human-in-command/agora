package cursor

// The turn process lives in the shared spine (tools/turnspine); this file
// keeps the cursor names the adapter's construction and tests use.

import (
	"agora/connector/internal/tools/turnspine"
)

// currentTurn: a started turn (replaceable by tests).
type currentTurn = turnspine.Turn
