package domain

import (
	"fmt"
	"time"

	"agora/shared/apiv3"
)

// MachineReturn is what decides whether a retired machine may come back.
type MachineReturn struct {
	Name       string
	RetiredAt  *time.Time
	MergedInto string // the machine it was merged into, empty without one
}

// Check says whether an access granted at grantedAt (an installation code made,
// an enrollment approved) brings the machine back: nil for a machine that is not
// retired, or for an access granted after its retirement.
func (m MachineReturn) Check(grantedAt time.Time) *Refusal {
	if m.RetiredAt == nil {
		return nil
	}
	if m.MergedInto != "" {
		return Conflict(
			apiv3.CodeMachineRetired,
			fmt.Sprintf("Machine %q was merged into %q and does not come back.", m.Name, m.MergedInto),
			fmt.Sprintf("Reconnect %q, or choose another name.", m.MergedInto),
		)
	}
	if !grantedAt.After(*m.RetiredAt) {
		return MachineRetiredRefusal(m.Name)
	}
	return nil
}

// MachineRetiredRefusal names the gesture that brings a retired machine back.
func MachineRetiredRefusal(name string) *Refusal {
	return Conflict(
		apiv3.CodeMachineRetired,
		fmt.Sprintf("Machine %q is retired.", name),
		`In Agora, Machines screen, "Retired": take the line of "Reconnect" next to it, or choose another name.`,
	)
}
