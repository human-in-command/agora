// Package operations translates the operations of the `agora` command into HTTP
// calls (type Call, injected) and text output. Split by family of
// operations: this file carries the common infrastructure (the Operations type,
// the dispatch table, the small argument-reading utilities). The families:
// read.go, write.go, requests.go, threads.go, documents.go, attachments.go,
// deck.go, session.go ("my session"), misc.go, machines.go.
package operations

import (
	"strings"

	"agora/connector/internal/grammar"
	"agora/connector/internal/local"
	"agora/connector/internal/pyjson"
)

// Constants taken from the Python.
const (
	Huge             = int64(1) << 62 // `before`: the end of the thread
	BreadcrumbPages  = 5
	BreadcrumbsShown = 15
)

// Call: Agora's API on behalf of the session; returns the JSON response
// (pyjson values) or an *api.Refusal / *api.Unreachable error.
type Call func(method, path string, body any) (any, error)

// Operations: the operations of an identified session.
type Operations struct {
	call  Call
	ident *local.Identification
	sid   int64
	g     *grammar.Grammar
	// download: a binary GET on behalf of the session (`agora piece`);
	// nil if the service does not provide it.
	download Download
	// depositFile: a binary POST on behalf of the session (`agora
	// joindre`); nil if the service does not provide it.
	depositFile Deposit
	// wakeupLines: the connector's "Réveil" lines for this session (`agora
	// fiche`); nil if the service does not provide them.
	wakeupLines func() []string
	// localMetric: direct local reading of the session's context on the
	// machine when Agora has not yet received its first periodic reading;
	// `canMeasure` says whether the tool can measure this session.
	localMetric func() (canMeasure bool, metric *pyjson.Object)
	// blockCache: remembers block versions read by `agora doc` so `agora doc edit`
	// sends `version` automatically.
	blockCache *BlockVersionCache
}

// NewOnes: the operations on behalf of `ident`.
func NewOnes(call Call, ident *local.Identification, g *grammar.Grammar) *Operations {
	return &Operations{call: call, ident: ident, sid: ident.SessionID, g: g}
}

// A: the arguments validated by the grammar.
type A map[string]any

func (a A) b(k string) bool { return pyjson.Truthy(a[k]) }
func (a A) s(k string) string {
	if a[k] == nil {
		return ""
	}
	return pyjson.Str(a[k])
}
func (a A) v(k string) any { return a[k] }

// action: one method per command.
type action func(g *Operations, a A, text *string) (Output, error)

// Table: the operations, by canonical command name. `help` is served by the connector without a
// session.
var Table = map[string]action{
	"threads": (*Operations).threads, "thread": (*Operations).thread, "read": (*Operations).read,
	"write": (*Operations).write, "delete": (*Operations).hide,
	"hide": (*Operations).hide, "unhide": (*Operations).unhide,
	"react": (*Operations).react, "secret": (*Operations).secret, "feedback": (*Operations).feedback,
	"request": (*Operations).ask, "ask": (*Operations).question,
	"requests": (*Operations).requests, "show-request": (*Operations).requested, "status": (*Operations).status,
	"withdraw-request": (*Operations).withdrawRequest,
	"take":             (*Operations).take, "release": (*Operations).release,
	"open": (*Operations).open, "invite": (*Operations).invite, "remove": (*Operations).remove,
	"leave": (*Operations).leave,
	"join":  (*Operations).join, "request-join": (*Operations).askEntry,
	"reject-join": (*Operations).rejectEntry,
	"close":       (*Operations).shut, "reopen": (*Operations).reopen, "rename": (*Operations).rename,
	"access": (*Operations).access, "gateway": (*Operations).gateway,
	"mute": (*Operations).mute, "goal": (*Operations).goal,
	"decisions": (*Operations).decisions, "decide": (*Operations).decide, "mandate": (*Operations).mandate,
	"wake": (*Operations).wakeup, "wakes": (*Operations).wakes, "remove-wake": (*Operations).removeWake,
	"doc": (*Operations).doc, "file": (*Operations).fileCmd,
	"documents": (*Operations).documents, "document": (*Operations).document, "deposit": (*Operations).deposit,
	"attachment": (*Operations).attachment, "attach": (*Operations).joinPath, "display": (*Operations).display,
	"delete-file":  (*Operations).archiveFile,
	"archive-file": (*Operations).archiveFile, "restore-file": (*Operations).restoreFile,
	"archive-document": (*Operations).archiveDoc, "restore-document": (*Operations).restoreDoc,
	"pin-document": (*Operations).pinDoc, "unpin-document": (*Operations).unpinDoc,
	"deck": (*Operations).work, "travail": (*Operations).work,
	"block": (*Operations).block, "proposal": (*Operations).proposal,
	"whoami": (*Operations).self, "role": (*Operations).role, "presence": (*Operations).presence,
	"pause": (*Operations).pause, "resume": (*Operations).resume,
	"welcome": (*Operations).sheet, "context": (*Operations).context, "capabilities": (*Operations).capabilities,
	"effort": (*Operations).effort,
	"pulse":  (*Operations).pulse, "signal": (*Operations).sign, "breadcrumbs": (*Operations).breadcrumbs,
	"machines": (*Operations).machines, "spawn": (*Operations).launch, "terminate": (*Operations).finish,
	"handoff": (*Operations).handoff, "handoff-note": (*Operations).handoffNote,
	"projects": (*Operations).projects, "who-handles": (*Operations).whoHandles,
}

// orElse: `r or {}` (an empty response becomes an empty object).
func orElse(r any) any {
	if pyjson.Truthy(r) {
		return r
	}
	return pyjson.New()
}

// obj: the response as an object (empty otherwise); `.get` on something else
// than an object would raise AttributeError in Python: ErrPasObjet.
func obj(r any) (*pyjson.Object, error) {
	if o, ok := r.(*pyjson.Object); ok {
		return o, nil
	}
	if !pyjson.Truthy(r) {
		return pyjson.New(), nil
	}
	return nil, &OperationError{"AttributeError"}
}

// OperationError: an internal error of an operation (its Python type).
type OperationError struct{ Type string }

func (e *OperationError) Error() string { return e.Type }

func (g *Operations) get(path string) (*pyjson.Object, any, error) {
	r, err := g.call("GET", path, nil)
	if err != nil {
		return nil, nil, err
	}
	o, err := obj(r)
	return o, orElse(r), err
}

func (g *Operations) sending(method, path string, body any) (*pyjson.Object, any, error) {
	r, err := g.call(method, path, body)
	if err != nil {
		return nil, nil, err
	}
	o, err := obj(r)
	return o, orElse(r), err
}

func usage(why, what string) error {
	return &local.LocalRefusal{Code: "usage", Why: why, WhatToDo: what}
}

func attached(l []string) string { return strings.Join(l, "\n") }

func s(v any) string { return pyjson.Str(v) }

func textOf(t *string) any {
	if t == nil {
		return nil
	}
	return *t
}
