package domain

import "testing"

func TestAutoHandoffEffectiveThreshold(t *testing.T) {
	intPtr := func(v int) *int { return &v }

	tests := map[string]struct {
		globalThreshold int
		contextMax      *int
		want            int
	}{
		"200k window caps 300k global threshold at 80%": {
			globalThreshold: 300000,
			contextMax:      intPtr(200000),
			want:            160000,
		},
		"200k window keeps lower 150k global threshold": {
			globalThreshold: 150000,
			contextMax:      intPtr(200000),
			want:            150000,
		},
		"1M window keeps 300k global threshold": {
			globalThreshold: 300000,
			contextMax:      intPtr(1000000),
			want:            300000,
		},
		"1M window caps 900k global threshold at 80%": {
			globalThreshold: 900000,
			contextMax:      intPtr(1000000),
			want:            800000,
		},
		"unknown nil window falls back to global threshold": {
			globalThreshold: 300000,
			contextMax:      nil,
			want:            300000,
		},
		"zero window falls back to global threshold": {
			globalThreshold: 300000,
			contextMax:      intPtr(0),
			want:            300000,
		},
		"negative window falls back to global threshold": {
			globalThreshold: 300000,
			contextMax:      intPtr(-100),
			want:            300000,
		},
		"zero global threshold stays disabled": {
			globalThreshold: 0,
			contextMax:      intPtr(200000),
			want:            0,
		},
		"negative global threshold stays disabled": {
			globalThreshold: -1,
			contextMax:      intPtr(200000),
			want:            0,
		},
		"tiny positive window clamps relative cap to at least 1": {
			globalThreshold: 300000,
			contextMax:      intPtr(1),
			want:            1,
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			if got := AutoHandoffEffectiveThreshold(tc.globalThreshold, tc.contextMax); got != tc.want {
				t.Errorf("AutoHandoffEffectiveThreshold(%d, %v) = %d, want %d",
					tc.globalThreshold, tc.contextMax, got, tc.want)
			}
		})
	}
}

func TestAutoHandoffInTurnCap(t *testing.T) {
	intPtr := func(v int) *int { return &v }

	tests := map[string]struct {
		effectiveThreshold int
		contextMax         *int
		want               float64
	}{
		"200k window caps 1.3x (208k) at 95% (190k)": {
			effectiveThreshold: 160000,
			contextMax:         intPtr(200000),
			want:               190000,
		},
		"1M window keeps 1.3x (390k) below 95% (950k)": {
			effectiveThreshold: 300000,
			contextMax:         intPtr(1000000),
			want:               390000,
		},
		"unknown nil window uses 1.3x unchanged": {
			effectiveThreshold: 300000,
			contextMax:         nil,
			want:               390000,
		},
		"zero window uses 1.3x unchanged": {
			effectiveThreshold: 300000,
			contextMax:         intPtr(0),
			want:               390000,
		},
		"non-positive threshold returns 0": {
			effectiveThreshold: 0,
			contextMax:         intPtr(200000),
			want:               0,
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			if got := AutoHandoffInTurnCap(tc.effectiveThreshold, tc.contextMax); got != tc.want {
				t.Errorf("AutoHandoffInTurnCap(%d, %v) = %v, want %v",
					tc.effectiveThreshold, tc.contextMax, got, tc.want)
			}
		})
	}
}
