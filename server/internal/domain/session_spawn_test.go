package domain

import "testing"

func TestParseActionLaunchLevel(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{name: "empty", raw: "", want: ""},
		{name: "empty object", raw: `{}`, want: ""},
		{name: "imposed model has no requested level", raw: `{"model":"basic-up-to-standard"}`, want: ""},
		{name: "invalid json", raw: `{not-json`, want: ""},
		{name: "canonical slug", raw: `{"level":"advanced","rank":30}`, want: "advanced"},
		{name: "uppercase trimmed slug", raw: `{"level":"  EXPERT "}`, want: "expert"},
		{name: "numeric string level", raw: `{"level":"10"}`, want: "basic"},
		{name: "level takes precedence over rank", raw: `{"level":"standard","rank":40}`, want: "standard"},
		{name: "up-to model launch preserves explicitly requested level", raw: `{"model":"basic-up-to-standard","level":"standard"}`, want: "standard"},
		{name: "fallback to rank when level empty", raw: `{"level":"","rank":50}`, want: "max"},
		{name: "sub-level notch rank resolves to tier", raw: `{"rank":29}`, want: "advanced"},
		{name: "unknown level and zero rank", raw: `{"level":"unknown","rank":0}`, want: ""},
		{name: "unknown level falls through to rank", raw: `{"level":"unknown","rank":20}`, want: "standard"},
		{name: "rank between tiers names no level", raw: `{"rank":25}`, want: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ParseActionLaunchLevel([]byte(tc.raw)); got != tc.want {
				t.Fatalf("ParseActionLaunchLevel(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}
