package main

import (
	"strings"
	"testing"

	"agora/connector/internal/grammar"
)

// Invalid --for values on `agora doc attach` must fail locally with exit code 2
// and actionable usage text before any socket connection (nil machine proves
// nothing was sent to the connector or server).
func TestDocAttachInvalidForRejectedLocally(t *testing.T) {
	var output, errs strings.Builder
	code := command(nil, []string{"doc", "attach", "42", "12", "--for", "invalid"}, nil, &output, &errs)
	if code != grammar.USAGE {
		t.Fatalf("expected exit %d, got %d (stdout=%q stderr=%q)", grammar.USAGE, code, output.String(), errs.String())
	}
	for _, want := range []string{"--for", "'invalid'", "human | agents", "agora help doc"} {
		if !strings.Contains(output.String(), want) {
			t.Errorf("usage output missing %q: %q", want, output.String())
		}
	}
}

// `agora help doc` documents both --confirm and --for human on `doc attach`.
func TestHelpDocDocumentsAttachFlags(t *testing.T) {
	var output, errs strings.Builder
	code := command(nil, []string{"help", "doc"}, nil, &output, &errs)
	if code != grammar.OK {
		t.Fatalf("expected exit %d, got %d (stdout=%q stderr=%q)", grammar.OK, code, output.String(), errs.String())
	}
	text := output.String()
	for _, want := range []string{"[--confirm]", "--confirm: with attach:", "--for human", "agora doc attach 42 12 [--readonly] [--confirm|--for human]"} {
		if !strings.Contains(text, want) {
			t.Errorf("agora help doc missing %q:\n%s", want, text)
		}
	}
}
