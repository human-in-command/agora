package connector

import (
	"strings"
	"testing"

	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
	"agora/shared/toolcompat"
)

type compatFakeTool struct {
	name string
	inst *contract.Installation
	r    toolcompat.VersionRange
}

func (f *compatFakeTool) Name() string      { return f.name }
func (f *compatFakeTool) ShortName() string { return f.name }
func (f *compatFakeTool) Label() string     { return f.name }
func (f *compatFakeTool) DetectInstallation() (*contract.Installation, error) {
	if f.inst == nil {
		return nil, nil
	}
	cp := *f.inst
	return &cp, nil
}
func (f *compatFakeTool) LocalSession(contract.SessionRef) (*contract.LocalSession, *contract.No) {
	return nil, nil
}
func (f *compatFakeTool) Version(*contract.LocalSession) string { return "" }
func (f *compatFakeTool) TestedRange() toolcompat.VersionRange  { return f.r }

func TestToolLinesCompatibilityFormatting(t *testing.T) {
	tests := []struct {
		name         string
		version      any
		compat       any
		wantContains []string
		wantAbsent   []string
	}{
		{
			name:    "supported version emits no warning",
			version: "2.1.333",
			compat: pyjson.O("status", string(toolcompat.StatusSupported),
				"tested_range", pyjson.O("min", "2.1.224", "max", "2.9.999")),
			wantContains: []string{"claude-code 2.1.333 (confirmed)", "spawn: yes · terminate: yes"},
			wantAbsent:   []string{"warning:"},
		},
		{
			name:    "below min emits non-blocking warning",
			version: "2.1.100",
			compat: pyjson.O("status", string(toolcompat.StatusBelowMin),
				"tested_range", pyjson.O("min", "2.1.224", "max", "2.9.999")),
			wantContains: []string{
				"warning: version 2.1.100 is below tested range (2.1.224..2.9.999) — execution is not blocked",
				"spawn: yes · terminate: yes",
			},
		},
		{
			name:    "above max emits non-blocking warning",
			version: "3.0.0",
			compat: pyjson.O("status", string(toolcompat.StatusAboveMax),
				"tested_range", pyjson.O("min", "2.1.224", "max", "2.9.999")),
			wantContains: []string{
				"warning: version 3.0.0 is above tested range (2.1.224..2.9.999) — execution is not blocked",
				"spawn: yes · terminate: yes",
			},
		},
		{
			name:    "unknown unparseable version emits warning",
			version: "custom-dev",
			compat: pyjson.O("status", string(toolcompat.StatusUnknown),
				"tested_range", pyjson.O("min", "2.1.224", "max", "2.9.999")),
			wantContains: []string{
				`warning: version "custom-dev" compatibility is unknown (tested 2.1.224..2.9.999)`,
			},
		},
		{
			name:    "unknown with empty version emits no warning",
			version: nil,
			compat: pyjson.O("status", string(toolcompat.StatusUnknown),
				"tested_range", pyjson.O("min", "2.1.224", "max", "2.9.999")),
			wantAbsent: []string{"warning:"},
		},
		{
			name:    "half-open min range",
			version: "0.9.0",
			compat: pyjson.O("status", string(toolcompat.StatusBelowMin),
				"tested_range", pyjson.O("min", "1.0.0")),
			wantContains: []string{"below tested range (>=1.0.0)"},
		},
		{
			name:    "half-open max range",
			version: "2.0.0",
			compat: pyjson.O("status", string(toolcompat.StatusAboveMax),
				"tested_range", pyjson.O("max", "1.9.9")),
			wantContains: []string{"above tested range (<=1.9.9)"},
		},
		{
			name:       "nil compatibility emits no warning",
			version:    "1.0.0",
			compat:     nil,
			wantAbsent: []string{"warning:"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			view := []any{pyjson.O(
				"tool", "claude-code",
				"executable", "claude",
				"state", "confirmed",
				"installed", true,
				"binary", "/usr/local/bin/claude",
				"configured_binary", nil,
				"version", tc.version,
				"compatibility", tc.compat,
				"launch", pyjson.O("yes", true),
				"terminate", pyjson.O("yes", true),
			)}
			rendered := strings.Join(ToolLines(view, func(string) string { return "" }), "\n")
			for _, want := range tc.wantContains {
				if !strings.Contains(rendered, want) {
					t.Errorf("missing %q in:\n%s", want, rendered)
				}
			}
			for _, absent := range tc.wantAbsent {
				if strings.Contains(rendered, absent) {
					t.Errorf("unexpected %q in:\n%s", absent, rendered)
				}
			}
		})
	}
}

func TestDetectEvaluatesCompatibilityAndToolsViewExposesIt(t *testing.T) {
	tool := &compatFakeTool{
		name: "claude-code",
		inst: &contract.Installation{Tool: "claude-code", Binary: "/usr/bin/claude", Version: "3.1.0"},
		r:    toolcompat.VersionRange{Min: "2.1.224", Max: "2.9.999"},
	}
	c := &Connector{
		Tools:         []contract.Tool{tool},
		states:        map[string]string{"claude-code": "confirme"},
		installations: map[string]*contract.Installation{},
		Journal:       func(string) {},
	}
	if !c.Detect() {
		t.Fatal("first Detect() should report a change")
	}
	if c.Detect() {
		t.Fatal("second Detect() with identical version should not report a change")
	}
	inst := c.Installations()["claude-code"]
	if inst == nil {
		t.Fatal("installation missing after Detect()")
	}
	if inst.Compatibility.Status != toolcompat.StatusAboveMax {
		t.Fatalf("status = %q, want %q", inst.Compatibility.Status, toolcompat.StatusAboveMax)
	}

	view := c.ToolsView()
	if len(view) != 1 {
		t.Fatalf("ToolsView() len = %d, want 1", len(view))
	}
	lines := strings.Join(ToolLines(view, nil), "\n")
	if !strings.Contains(lines, "warning: version 3.1.0 is above tested range (2.1.224..2.9.999)") {
		t.Fatalf("expected compatibility warning in ToolLines:\n%s", lines)
	}

	// Verify future /api/v3/ compatibility view helper produces the expected payload.
	payload := compatibilityView(tool, inst)
	if payload == nil || pyjson.Str(payload.Get("status")) != "above_max" {
		t.Fatalf("unexpected compatibilityView payload: %v", payload)
	}
}
