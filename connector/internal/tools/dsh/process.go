package dsh

// The turn process lives in the shared spine (tools/turnspine); this file
// keeps the dsh names the adapter's construction uses.

import (
	"agora/connector/internal/tools/turnspine"
)

type currentTurn = turnspine.Turn

func startTurn(argv []string, folder string, env []string) (currentTurn, error) {
	return turnspine.Start(argv, folder, env)
}

func startTurnOnFiles(argv []string, folder string, env []string, output, errs string) (currentTurn, error) {
	return turnspine.StartOnFiles(argv, folder, env, output, errs)
}
