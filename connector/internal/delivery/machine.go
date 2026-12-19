package delivery

// The local files the hook shim and the service share: the state folder
// (`~/.odea/etat`); the unsubscription marks in `~/.odea/etat/off/`, where
// `odea off` sets them. The wake-up counter (`wake-count`) left with
// ZCode's conduct reminder, its only reader.

import (
	"odea/connector/internal/machine"
	"odea/connector/internal/state"
)

// StateDir: ~/.odea/etat.
func StateDir() string { return machine.Expand(state.StateDir()) }
