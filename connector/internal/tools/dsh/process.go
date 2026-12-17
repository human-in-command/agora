package dsh

// The turn process lives in the shared spine (tools/turnspine); this file
// keeps the dsh name the adapter's construction and tests use.

import (
	"agora/connector/internal/tools/turnspine"
)

type currentTurn = turnspine.Turn
