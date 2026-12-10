package installation

// The machine name checked with Agora BEFORE validation (in a beta test,
// `machine_exists` only appeared at the refusal, once everything had been
// validated). `POST /api/v3/enroll/installation/verify` judges the code and
// the name without consuming or creating anything. When the machine exists,
// the page (or the text) offers "Remplacer la machine X (son jeton sera
// révoqué)": enrollment then goes through a short code that the
// administrator validates in Agora — replacement is never the doing of the
// installation code alone.

import (
	"fmt"
	"net/http"

	"agora/connector/internal/words"
)

// The states of a checked name.
const (
	NameFree         = "libre"        // nobody bears this name: new enrollment
	NameExists       = "existe"       // a machine of this name has an active token
	NameRetired      = "retiree"      // a retired machine of the same account bears this name
	NameBound        = "liee"         // the code reinstalls this machine ("Réinstaller" of the interface)
	NameUnverifiable = "inverifiable" // Agora unreachable, or the code refused (said)
)

// NameCheck: what the page and the text say about the chosen name.
type NameCheck struct {
	Machine string `json:"machine"`
	State   string `json:"etat"`
	Bound   string `json:"liee,omitempty"`
	Merged  string `json:"fusionnee,omitempty"` // the machine a retired one was merged into
	Message string `json:"message"`
}

// NameTaken: what to do when a machine of the same account already has this
// name. Only a code created from that machine's card connects it again.
func NameTaken(name string) string {
	return fmt.Sprintf("%s already exists in Agora: if it is this machine, take the line of \"Reconnect\" on its card, "+
		"Machines screen; otherwise, choose another name", name)
}

// NameOfRetired: what to do when the name is the one of a retired machine of the
// same account. Only a code created next to that machine brings it back; one
// merged into another does not come back.
func NameOfRetired(name, merged string) string {
	if merged != "" {
		return fmt.Sprintf("%s was merged into %s in Agora: choose another name", name, merged)
	}
	return fmt.Sprintf("%s was retired from Agora: to bring it back, take the line of \"Reconnect\" next to it, "+
		"Machines screen, \"Retired\"; otherwise, choose another name", name)
}

// refused: whether this name cannot be enrolled with this code.
func (v *NameCheck) refused() bool { return v.State == NameExists || v.State == NameRetired }

// readVerification: the route's response, in words (pure).
func readVerification(name string, status int, rep map[string]any) *NameCheck {
	v := &NameCheck{Machine: name, State: NameUnverifiable}
	if m := field(rep, "machine"); m != "" {
		v.Machine = m
	}
	if status == http.StatusOK {
		switch words.Local(words.NameState, field(rep, "state")) {
		case NameFree:
			v.State, v.Message = NameFree, fmt.Sprintf("%s: name available on Agora", v.Machine)
			return v
		case NameExists:
			v.State = NameExists
			v.Message = NameTaken(v.Machine)
			return v
		case NameRetired:
			v.State, v.Merged = NameRetired, field(rep, "merged_into")
			v.Message = NameOfRetired(v.Machine, v.Merged)
			return v
		case NameBound:
			v.State, v.Bound = NameBound, field(rep, "linked")
			v.Machine = v.Bound
			v.Message = fmt.Sprintf("this code reinstalls %s (its token will be replaced)", v.Bound)
			return v
		}
	}
	if w := field(rep, "why"); w != "" && status >= 400 && status < 500 && status != http.StatusNotFound {
		v.Message = w
		if q := field(rep, "what_to_do"); q != "" {
			v.Message += " → " + q
		}
		return v
	}
	v.Message = "name cannot be checked with Agora right now (it will be checked on confirmation)"
	return v
}

// CheckName: `POST /api/v3/enroll/installation/verify` (without a token,
// nothing is consumed).
func CheckName(url, code, name string) *NameCheck {
	st, rep, err := post(url, "/api/v3/enroll/installation/verify", map[string]any{"code": code, "machine": name})
	if err != nil {
		return &NameCheck{Machine: name, State: NameUnverifiable,
			Message: "name cannot be checked: " + err.Error()}
	}
	return readVerification(name, st, rep)
}
