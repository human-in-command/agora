package tools

import (
	"testing"

	"agora/connector/internal/contract"
	"agora/shared/toolcompat"
)

// TestAdaptersTestedRanges verifies that every supported CLI/IDE adapter
// declares a valid inclusive SemVer compatibility range and evaluates
// representative supported, below-min, above-max, and unknown versions.
func TestAdaptersTestedRanges(t *testing.T) {
	byName := map[string]contract.Tool{}
	for _, o := range all(t) {
		byName[o.Name()] = o
	}

	tests := []struct {
		tool      string
		supported []string
		belowMin  string
		aboveMax  string
		unknown   []string
	}{
		{
			tool:      "claude-code",
			supported: []string{"2.1.224", "2.1.295", "2.1.333", "2.9.999"},
			belowMin:  "2.1.223",
			aboveMax:  "3.0.0",
			unknown:   []string{"", "not-a-version"},
		},
		{
			tool:      "zcode",
			supported: []string{"0.16.0", "0.16.9", "0.17.0", "0.18.0"},
			belowMin:  "0.15.9",
			aboveMax:  "0.30.0",
			unknown:   []string{"", "dev"},
		},
		{
			tool:      "cursor-agent",
			supported: []string{"2026.05.20-2b5dd59", "2026.10.01-e373342", "2026.12.01-2cce722"},
			belowMin:  "2026.04.30-abc1234",
			aboveMax:  "2027.01.01-abc1234",
			unknown:   []string{"", "canary"},
		},
		{
			tool:      "cursor-ide",
			supported: []string{"3.0.0", "3.19.7", "3.24.9"},
			belowMin:  "2.9.9",
			aboveMax:  "4.0.0",
			unknown:   []string{"", "unknown"},
		},
		{
			tool:      "codex",
			supported: []string{"0.160.0", "0.167.2", "0.172.0"},
			belowMin:  "0.159.9",
			aboveMax:  "0.200.0",
			unknown:   []string{"", "nightly"},
		},
		{
			tool:      "gemini",
			supported: []string{"1.5.0", "1.5.14", "1.5.21"},
			belowMin:  "1.4.9",
			aboveMax:  "2.0.0",
			unknown:   []string{"", "bad"},
		},
		{
			tool:      "opencode",
			supported: []string{"1.0.0", "1.19.6"},
			belowMin:  "0.9.9",
			aboveMax:  "2.0.0",
			unknown:   []string{"", "git-main"},
		},
		{
			tool:      "vibe",
			supported: []string{"2.22.0", "3.1.5"},
			belowMin:  "2.21.9",
			aboveMax:  "4.0.0",
			unknown:   []string{"", "dev"},
		},
		{
			tool:      "grok",
			supported: []string{"1.0.0", "1.0.92"},
			belowMin:  "0.2.93",
			aboveMax:  "2.0.0",
			unknown:   []string{"", "preview"},
		},
		{
			tool:      "pi",
			supported: []string{"1.10.0", "1.10.5", "1.99.0"},
			belowMin:  "1.9.9",
			aboveMax:  "2.0.0",
			unknown:   []string{"", "dev"},
		},
		{
			tool:      "dsh",
			supported: []string{"0.3.0-rc.3", "0.3.0", "0.99.0"},
			belowMin:  "0.2.9",
			aboveMax:  "1.0.0",
			unknown:   []string{"", "dev"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.tool, func(t *testing.T) {
			adapter, ok := byName[tc.tool]
			if !ok {
				t.Fatalf("tool %q not registered in All()", tc.tool)
			}
			tr, ok := adapter.(contract.TestedRange)
			if !ok {
				t.Fatalf("tool %q does not implement contract.TestedRange", tc.tool)
			}
			r := tr.TestedRange()
			minV, err := toolcompat.ParseVersion(r.Min)
			if err != nil {
				t.Fatalf("invalid Min %q: %v", r.Min, err)
			}
			maxV, err := toolcompat.ParseVersion(r.Max)
			if err != nil {
				t.Fatalf("invalid Max %q: %v", r.Max, err)
			}
			if toolcompat.Compare(minV, maxV) > 0 {
				t.Fatalf("Min %q > Max %q", r.Min, r.Max)
			}

			for _, v := range tc.supported {
				got := contract.EvaluateCompatibility(adapter, v)
				if got.Status != toolcompat.StatusSupported {
					t.Errorf("version %q: got status %q, want %q", v, got.Status, toolcompat.StatusSupported)
				}
			}
			if got := contract.EvaluateCompatibility(adapter, tc.belowMin); got.Status != toolcompat.StatusBelowMin {
				t.Errorf("belowMin %q: got status %q, want %q", tc.belowMin, got.Status, toolcompat.StatusBelowMin)
			}
			if got := contract.EvaluateCompatibility(adapter, tc.aboveMax); got.Status != toolcompat.StatusAboveMax {
				t.Errorf("aboveMax %q: got status %q, want %q", tc.aboveMax, got.Status, toolcompat.StatusAboveMax)
			}
			for _, v := range tc.unknown {
				got := contract.EvaluateCompatibility(adapter, v)
				if got.Status != toolcompat.StatusUnknown {
					t.Errorf("unknown %q: got status %q, want %q", v, got.Status, toolcompat.StatusUnknown)
				}
			}
		})
	}
}
