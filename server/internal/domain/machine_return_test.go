package domain

import (
	"strings"
	"testing"
	"time"

	"agora/shared/apiv3"
)

func TestMachineReturnCheck(t *testing.T) {
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	cases := []struct {
		name    string
		machine MachineReturn
		granted time.Time
		refused string // a piece of the refusal, empty when accepted
	}{
		{"active", MachineReturn{Name: "box"}, at, ""},
		{"granted after", MachineReturn{Name: "box", RetiredAt: &at}, at.Add(time.Second), ""},
		{"granted before", MachineReturn{Name: "box", RetiredAt: &at}, at.Add(-time.Second), "retired"},
		{"granted at that moment", MachineReturn{Name: "box", RetiredAt: &at}, at, "retired"},
		{"no grant date", MachineReturn{Name: "box", RetiredAt: &at}, time.Time{}, "retired"},
		{"merged", MachineReturn{Name: "box", RetiredAt: &at, MergedInto: "desk"}, at.Add(time.Second), `"desk"`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := c.machine.Check(c.granted)
			if c.refused == "" {
				if got != nil {
					t.Fatalf("refused: %v", got)
				}
				return
			}
			if got == nil || got.Code != apiv3.CodeMachineRetired || !strings.Contains(got.Why, c.refused) {
				t.Fatalf("got %+v, want machine_retired with %q", got, c.refused)
			}
		})
	}
}
