// The states of a capability: State, Yes, No, and their declaration to
// Agora.
package contract

import (
	"strings"

	"agora/shared/apiv3"
)

// State is Yes or No.
type State interface{ isState() }

// Yes: the capability holds, by which means, with which reliability.
type Yes struct {
	Via         string
	Reliability string
	Detail      string
	// Modes: the sub-capabilities held (`agora/session.terminate` → `cle`,
	// `pid`), declared in the entry itself (`presentes.<id>.modes`); empty:
	// none, field omitted.
	Modes []string
}

// No: "no, because…", one line.
type No struct {
	Reason string
	Code   apiv3.QuotaReadCode
}

func (Yes) isState() {}

func (No) isState() {}

// Truncate: the first n runes of s, s otherwise (a shared utility: there were
// 3 identical copies in fournisseurs, connecteur, here).
func Truncate(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n])
	}
	return s
}

// Prefix: like Truncate, named for a displayed start of key (2 identical
// copies were in tools/claude and livraison).
func Prefix(s string, n int) string { return Truncate(s, n) }

// Contains: is s in l (it was copied in machine and connecteur).
func Contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

// View: the declared form of a Yes (`Yes.vue`): `via`, `reliability` (texts),
// `precision` (text, if given), `modes` ([]string, if given).
func (o Yes) View() map[string]any {
	v := map[string]any{"via": Truncate(o.Via, MaxText), "reliability": o.Reliability}
	if o.Detail != "" {
		v["precision"] = Truncate(o.Detail, MaxText)
	}
	if len(o.Modes) > 0 {
		v["modes"] = append([]string(nil), o.Modes...)
	}
	return v
}

// HasMode: is sub-capability m held?
func (o Yes) HasMode(m string) bool { return Contains(o.Modes, m) }

// Declaration: the form sent to Agora, `{present: {id: {via, reliability,
// precision?, modes?}}, missing: {id: reason}}`.
type Declaration struct {
	Present map[string]map[string]any `json:"present"`
	Missing map[string]string         `json:"missing"`
}

// ToDeclaration follows `agora_contrat.en_declaration`.
func ToDeclaration(states map[string]State) Declaration {
	d := Declaration{Present: map[string]map[string]any{}, Missing: map[string]string{}}
	for id, e := range states {
		switch x := e.(type) {
		case Yes:
			d.Present[id] = x.View()
		case No:
			r := Truncate(strings.Join(strings.Fields(x.Reason), " "), MaxReason)
			if r == "" {
				r = "non"
			}
			d.Missing[id] = r
		}
	}
	return d
}
