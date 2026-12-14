package delivery

// The local files the hook shim and the service share: the state folder
// (`~/.odea/etat`); the unsubscription marks in `~/.odea/etat/off/`, where
// `odea off` sets them. The wake-up counter (`wake-count`) left with
// ZCode's conduct reminder, its only reader.

import (
	"agora/connector/internal/machine"
	"agora/connector/internal/state"
)

// StateDir: ~/.odea/etat.
func StateDir() string { return machine.Expand(state.StateDir()) }
