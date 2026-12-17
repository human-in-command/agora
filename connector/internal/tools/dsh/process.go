package dsh

// The turn process and the small error helpers live in the shared spine
// (tools/turnspine); this file keeps the dsh names as thin wrappers.

import (
	"agora/connector/internal/tools/turnspine"
)

type currentTurn = turnspine.Turn

var outputsWait = turnspine.OutputsWait

func startTurn(argv []string, folder string, env []string) (currentTurn, error) {
	return turnspine.Start(argv, folder, env)
}

func startTurnOnFiles(argv []string, folder string, env []string, output, errs string) (currentTurn, error) {
	return turnspine.StartOnFiles(argv, folder, env, output, errs)
}

func readQueue(path string, max int) string   { return turnspine.ReadQueue(path, max) }
func summary(s, fallback string) string       { return turnspine.Summary(s, fallback) }
func endErrors(s string) string               { return turnspine.EndErrors(s) }
func exitCode(err error) string               { return turnspine.ExitCode(err) }
func withErrors(err error, errs string) error { return turnspine.WithErrors(err, errs) }
