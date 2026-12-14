//go:build !windows

package main

import "os/exec"

// hideWindow: nothing outside Windows (see trial_windows.go).
func hideWindow(*exec.Cmd) {}
