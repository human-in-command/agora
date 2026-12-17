// Package tools registers the machine's tool adapters (the Python
// `agora_contrat.OUTILS` registry): one package per tool, one line here.
package tools

import (
	"os"

	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/tools/claude"
	"agora/connector/internal/tools/codex"
	"agora/connector/internal/tools/cursor"
	"agora/connector/internal/tools/dsh"
	"agora/connector/internal/tools/gemini"
	"agora/connector/internal/tools/grok"
	"agora/connector/internal/tools/opencode"
	"agora/connector/internal/tools/pi"
	"agora/connector/internal/tools/vibe"
	"agora/connector/internal/tools/zcode"
)

// All: the adapters, in the Python registration order (Claude Code, then
// ZCode), then Cursor (the IDE and its CLI), then Codex (the daemon adapter),
// then Gemini, OpenCode, Pi, DeepSeek Harness, Mistral Vibe and Grok Build
// (spawned by the connector).
// `conf`: the `outils` section of the machine configuration; each tool receives
// its section if it is an object, otherwise nothing. `journal`: injected (nil:
// silent), set by the connector.
func All(m contract.Machine, conf *pyjson.Object, journal func(string)) []contract.Tool {
	return []contract.Tool{
		claude.New(m, pyjson.Obj(conf.Get(claude.Tool)), journal),
		claude.NewDesktop(m, pyjson.Obj(conf.Get(claude.DesktopTool)), os.Getenv("LOCALAPPDATA"), machine.PersonalFolder()),
		zcode.New(m, pyjson.Obj(conf.Get(zcode.Tool)), journal),
		cursor.NewIDE(m, pyjson.Obj(conf.Get(cursor.IDETool)), journal),
		cursor.NewAgent(m, pyjson.Obj(conf.Get(cursor.AgentTool)), journal),
		codex.New(m, pyjson.Obj(conf.Get(codex.Tool)), journal),
		gemini.New(m, pyjson.Obj(conf.Get(gemini.Tool)), journal),
		opencode.New(m, pyjson.Obj(conf.Get(opencode.Tool)), journal),
		pi.New(m, pyjson.Obj(conf.Get(pi.Tool)), journal),
		dsh.New(m, pyjson.Obj(conf.Get(dsh.Tool)), journal),
		vibe.New(m, pyjson.Obj(conf.Get(vibe.Tool)), journal),
		grok.New(m, pyjson.Obj(conf.Get(grok.Tool)), journal),
	}
}
