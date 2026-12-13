package main

import (
	"path/filepath"
	"strings"
	"testing"

	"agora/connector/internal/grammar"
)

// Invalid --output-schema (malformed JSON or missing @file) is rejected locally
// by the CLI before any socket connection — passing nil machine proves nothing
// was sent to the connector or server.
func TestSpawnOutputSchemaRejectedBeforeSend(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "does-not-exist.json")
	cases := []struct {
		name string
		arg  string
	}{
		{"invalid inline json", `{"type":`},
		{"non-object json", `[1,2,3]`},
		{"missing @file", `@` + missing},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var output, errs strings.Builder
			code := command(nil, []string{
				"spawn", "42",
				"--machine", "host-a",
				"--project", "agora",
				"--role", "Worker",
				"--output-schema", tc.arg,
			}, nil, &output, &errs)
			if code != grammar.USAGE {
				t.Fatalf("expected exit %d, got %d (stdout=%q stderr=%q)", grammar.USAGE, code, output.String(), errs.String())
			}
			if !strings.Contains(output.String(), "--output-schema") {
				t.Errorf("expected --output-schema error message, got %q", output.String())
			}
		})
	}
}

// Non-zero `agora deliver` responses (such as 409 Conflict) are written to
// stderr rather than stdout so contract feedback is cleanly separated.
func TestDeliverErrorsWrittenToStderr(t *testing.T) {
	var out, errs strings.Builder
	conflict := "409 Conflict (delivery_contract_violation): missing required field\nwhat_to_do: Add summary and retry."
	writeCommandOutput("deliver", grammar.REFUSAL, conflict, &out, &errs)
	if out.Len() != 0 {
		t.Errorf("deliver refusal must not write to stdout, got %q", out.String())
	}
	if !strings.Contains(errs.String(), "409 Conflict") || !strings.Contains(errs.String(), "what_to_do:") {
		t.Errorf("deliver refusal missing expected stderr text: %q", errs.String())
	}

	out.Reset()
	errs.Reset()
	writeCommandOutput("deliver", grammar.OK, "ok delivered #901 · thread 42", &out, &errs)
	if errs.Len() != 0 {
		t.Errorf("deliver success must not write to stderr, got %q", errs.String())
	}
	if !strings.Contains(out.String(), "ok delivered #901") {
		t.Errorf("deliver success missing stdout text: %q", out.String())
	}
}
