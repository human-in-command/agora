package delivery

// The local files the hook shim and the service share: the state folder
// (`~/.agora/etat`); the unsubscription marks in `~/.agora/etat/off/`, where
// `agora off` sets them. The wake-up counter (`wake-count`) left with
// ZCode's conduct reminder, its only reader.

import (
	"agora/connector/internal/machine"
	"agora/connector/internal/state"
)

// StateDir: ~/.agora/etat.
func StateDir() string { return machine.Expand(state.StateDir()) }
