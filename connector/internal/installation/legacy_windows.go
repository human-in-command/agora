package installation

import "errors"

// The v1 relay never ran on Windows: no process to look for.
func linuxProcesses() []Process { return nil }

func linuxCommand(int) string { return "" }

func killProcess(int) error { return errors.New("not supported on Windows") }
