package main

// `odea wait`: generic dispatch to "the tool that knows how to watch"
// (contract.Watch; the whole idle watch of ZCode used to be hardcoded in
// this file, it now lives in `tools/zcode`).

import (
	"fmt"
	"io"

	"agora/connector/internal/contract"
	"agora/connector/internal/grammar"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/tools"
)

func runWait(m contract.Machine, argv []string, output io.Writer) int {
	for _, o := range tools.All(m, pyjson.New(), nil) {
		if v, ok := o.(contract.Watch); ok {
			return v.Wait(argv, output)
		}
	}
	_, _ = fmt.Fprintln(output, "odea wait: no tool of this machine knows how to watch at rest.")
	return grammar.USAGE
}
