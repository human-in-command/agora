// Ephemeral task worker CLI support: --output-schema loading/validation and
// `agora deliver` (POST /api/v3/sessions/me/deliver).
package operations

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"

	"agora/connector/internal/api"
	"agora/connector/internal/grammar"
	"agora/connector/internal/pyjson"
)

// OutputSchemaMaxBytes matches the server's TaskContractMaxBytes limit (32 KiB).
const OutputSchemaMaxBytes = 32 * 1024

var utf8BOM = []byte{0xEF, 0xBB, 0xBF}

// ResolveOutputSchema loads an inline JSON Schema string or @path/to/schema.json
// file, validates its JSON syntax and object shape locally before any HTTP call,
// and returns the parsed object alongside a normalized argument value (with
// @file resolved to an absolute path when cwd is provided).
func ResolveOutputSchema(raw, cwd string) (*pyjson.Object, string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, "", usage(
			"--output-schema cannot be empty",
			"provide an inline JSON Schema object or @path/to/schema.json",
		)
	}

	var data []byte
	normalized := trimmed
	if strings.HasPrefix(trimmed, "@") {
		filePath := strings.TrimSpace(trimmed[1:])
		if filePath == "" {
			return nil, "", usage(
				"--output-schema @file requires a file path",
				"agora spawn ... --output-schema @path/to/schema.json",
			)
		}
		resolved := filePath
		if cwd != "" {
			resolved = AbsolutePath(filePath, cwd)
		}
		b, err := os.ReadFile(resolved)
		if err != nil {
			return nil, "", usage(
				fmt.Sprintf("--output-schema: cannot read %s: %v", filePath, err),
				"check the schema file path and permissions",
			)
		}
		data = bytes.TrimSpace(bytes.TrimPrefix(b, utf8BOM))
		normalized = "@" + resolved
	} else {
		data = bytes.TrimSpace(bytes.TrimPrefix([]byte(trimmed), utf8BOM))
	}

	if len(data) == 0 {
		return nil, "", usage(
			"--output-schema is empty",
			"provide a valid JSON Schema object (e.g. '{\"type\":\"object\"}')",
		)
	}
	if len(data) > OutputSchemaMaxBytes {
		return nil, "", usage(
			fmt.Sprintf("--output-schema exceeds %d bytes (got %d)", OutputSchemaMaxBytes, len(data)),
			"provide a compact JSON Schema object",
		)
	}
	if !json.Valid(data) {
		return nil, "", usage(
			"--output-schema is not valid JSON",
			"fix the JSON syntax and retry (e.g. '{\"type\":\"object\",\"required\":[\"summary\"]}')",
		)
	}
	if data[0] != '{' {
		return nil, "", usage(
			"--output-schema must be a JSON object",
			"provide a JSON Schema object starting with '{' (e.g. '{\"type\":\"object\"}')",
		)
	}
	val, err := pyjson.Load(data)
	if err != nil {
		return nil, "", usage(
			fmt.Sprintf("--output-schema is not valid JSON: %v", err),
			"fix the JSON syntax and retry",
		)
	}
	objVal := pyjson.Obj(val)
	if objVal == nil {
		return nil, "", usage(
			"--output-schema must be a JSON object",
			"provide a JSON Schema object starting with '{'",
		)
	}
	return objVal, normalized, nil
}

// FormatDeliverConflict formats a 409 Conflict refusal returned by
// POST /api/v3/sessions/me/deliver so the worker clearly sees why the payload
// was rejected and what to do before retrying.
func FormatDeliverConflict(e *api.Refusal) string {
	why := strings.TrimSpace(e.Why())
	if why == "" && e.PyBody != nil && pyjson.Truthy(e.PyBody.Get("why")) {
		why = strings.TrimSpace(pyjson.Str(e.PyBody.Get("why")))
	}
	if why == "" {
		why = fmt.Sprintf("HTTP %d", e.Code)
	}
	what := strings.TrimSpace(e.WhatToDo())
	if what == "" && e.PyBody != nil && pyjson.Truthy(e.PyBody.Get("what_to_do")) {
		what = strings.TrimSpace(pyjson.Str(e.PyBody.Get("what_to_do")))
	}
	name := e.ErrorName
	if name == "" {
		name = "conflict"
	}
	msg := fmt.Sprintf("409 Conflict (%s): %s", name, why)
	if what != "" {
		msg += "\nwhat_to_do: " + what
	}
	return msg
}

func (g *Operations) deliver(a A, text *string) (Output, error) {
	inlineRaw := strings.TrimSpace(a.s("payload"))
	stdinRaw := ""
	if text != nil {
		stdinRaw = strings.TrimSpace(*text)
	}
	blockedRaw := strings.TrimSpace(a.s("blocked"))

	hasInline := inlineRaw != ""
	hasStdin := stdinRaw != ""
	hasBlocked := blockedRaw != ""

	if hasBlocked && (hasInline || hasStdin) {
		return Output{}, usage(
			"provide either a JSON payload (--json or standard input) or --blocked, not both",
			"agora deliver --json '{...}' | agora deliver <<'EOF' ... EOF | agora deliver --blocked \"<reason>\"",
		)
	}
	if hasInline && hasStdin {
		return Output{}, usage(
			"provide either --json or standard input, not both",
			"agora deliver --json '{...}' or agora deliver <<'EOF' ... EOF",
		)
	}
	if !hasBlocked && !hasInline && !hasStdin {
		return Output{}, usage(
			"provide a JSON payload (--json or standard input) or --blocked \"<reason>\"",
			"agora deliver --json '{...}' | agora deliver <<'EOF' ... EOF | agora deliver --blocked \"<reason>\"",
		)
	}

	body := pyjson.O()
	if hasBlocked {
		body.Set("blocked", blockedRaw)
	} else {
		raw := inlineRaw
		if !hasInline {
			raw = stdinRaw
		}
		data := bytes.TrimSpace(bytes.TrimPrefix([]byte(raw), utf8BOM))
		if !json.Valid(data) {
			return Output{}, usage(
				"delivery payload is not valid JSON",
				"fix the JSON syntax and retry (agora deliver --json '{...}' or via standard input)",
			)
		}
		val, err := pyjson.Load(data)
		if err != nil {
			return Output{}, usage(
				fmt.Sprintf("delivery payload is not valid JSON: %v", err),
				"fix the JSON syntax and retry",
			)
		}
		body.Set("output", val)
	}

	if a.b("thread") {
		body.Set("thread_id", a.v("thread"))
	}
	if summary := strings.TrimSpace(a.s("summary")); summary != "" {
		body.Set("summary", summary)
	}

	r, raw, err := g.sending("POST", "/api/v3/sessions/me/deliver", body)
	if err != nil {
		var ra *api.Refusal
		if errors.As(err, &ra) && ra.Code == http.StatusConflict {
			return Output{Code: grammar.REFUSAL, Text: FormatDeliverConflict(ra), Raw: ra.PyBody}, nil
		}
		return Output{}, err
	}

	status := s(pyjson.Or(r.Get("status"), "delivered"))
	out := "ok " + status
	if pyjson.Truthy(r.Get("message_id")) {
		out += " #" + s(r.Get("message_id"))
	}
	if pyjson.Truthy(r.Get("thread_id")) {
		out += " · thread " + s(r.Get("thread_id"))
	}
	if pyjson.Truthy(r.Get("termination_action_id")) {
		out += " · termination requested (action " + s(r.Get("termination_action_id")) + ")"
	}
	return Output{Text: out, Raw: raw}, nil
}
