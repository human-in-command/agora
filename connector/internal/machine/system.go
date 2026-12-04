package machine

// Formatting contract.System for Agora — moved out of `contract` (the
// contract and the domain use Go types, pyjson stays at the edge).
// `connector` and `delivery`, the two callers, already import `machine`.

import (
	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
)

// SystemView: the declared form of contract.System, in the order of the
// Python (os, noyau, arch, wsl, version), empty fields omitted.
func SystemView(s contract.System) *pyjson.Object {
	o := pyjson.New()
	for _, kv := range [][2]string{{"os", s.OS}, {"kernel", s.Kernel}, {"arch", s.Arch}} {
		if kv[1] != "" {
			o.Set(kv[0], kv[1])
		}
	}
	if s.WSL != nil {
		o.Set("wsl", *s.WSL)
	}
	if s.Version != "" {
		o.Set("version", s.Version)
	}
	return o
}
