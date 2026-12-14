package contract

import (
	"testing"

	"agora/connector/internal/pyjson"
	"agora/shared/toolcompat"
)

type stubTool struct {
	name string
}

func (s stubTool) Name() string                               { return s.name }
func (s stubTool) ShortName() string                          { return s.name }
func (s stubTool) Label() string                              { return s.name }
func (s stubTool) DetectInstallation() (*Installation, error) { return nil, nil }
func (s stubTool) LocalSession(SessionRef) (*LocalSession, *No) {
	return nil, nil
}
func (s stubTool) Version(*LocalSession) string { return "" }

type stubRangedTool struct {
	stubTool
	r toolcompat.VersionRange
}

func (s stubRangedTool) TestedRange() toolcompat.VersionRange { return s.r }

func TestNormalizeVersionForCompat(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{name: "standard semver", raw: "2.1.333", want: "2.1.333"},
		{name: "leading v semver", raw: "v1.5.21", want: "v1.5.21"},
		{name: "calver with zero-padded month and day", raw: "2026.05.09-2b5dd59", want: "2026.5.9-2b5dd59"},
		{name: "calver with zero-padded day", raw: "2026.12.01-2cce722", want: "2026.12.1-2cce722"},
		{name: "calver with zero component", raw: "2026.00.00", want: "2026.0.0"},
		{name: "trimmed whitespace", raw: " 0.18.0 \n", want: "0.18.0"},
		{name: "empty string", raw: "", want: ""},
		{name: "unparseable string", raw: "dev-snapshot", want: "dev-snapshot"},
		{name: "two-part version stays unchanged", raw: "2.1", want: "2.1"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := NormalizeVersionForCompat(tc.raw); got != tc.want {
				t.Errorf("NormalizeVersionForCompat(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}

func TestEvaluateCompatibilityAndView(t *testing.T) {
	ranged := stubRangedTool{
		stubTool: stubTool{name: "sample"},
		r:        toolcompat.VersionRange{Min: "1.0.0", Max: "1.9.9"},
	}

	tests := []struct {
		name       string
		tool       Tool
		version    string
		wantStatus toolcompat.Status
		wantNil    bool
	}{
		{name: "supported", tool: ranged, version: "1.2.3", wantStatus: toolcompat.StatusSupported},
		{name: "below min", tool: ranged, version: "0.9.0", wantStatus: toolcompat.StatusBelowMin},
		{name: "above max", tool: ranged, version: "2.0.0", wantStatus: toolcompat.StatusAboveMax},
		{name: "unknown empty version", tool: ranged, version: "", wantStatus: toolcompat.StatusUnknown},
		{name: "unknown invalid version", tool: ranged, version: "nightly", wantStatus: toolcompat.StatusUnknown},
		{name: "tool without tested range", tool: stubTool{name: "plain"}, version: "1.0.0", wantStatus: "", wantNil: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := EvaluateCompatibility(tc.tool, tc.version)
			if got.Status != tc.wantStatus {
				t.Fatalf("status = %q, want %q", got.Status, tc.wantStatus)
			}
			view := got.View()
			if tc.wantNil {
				if view != nil {
					t.Fatalf("View() = %s, want nil", pyjson.Dumps(view, -1))
				}
				return
			}
			if view == nil {
				t.Fatal("View() = nil, want object")
			}
			if pyjson.Str(view.Get("status")) != string(tc.wantStatus) {
				t.Errorf("view status = %q, want %q", pyjson.Str(view.Get("status")), tc.wantStatus)
			}
			tr := pyjson.Obj(view.Get("tested_range"))
			if pyjson.Str(tr.Get("min")) != "1.0.0" || pyjson.Str(tr.Get("max")) != "1.9.9" {
				t.Errorf("unexpected tested_range: %s", pyjson.Dumps(tr, -1))
			}
		})
	}
}
