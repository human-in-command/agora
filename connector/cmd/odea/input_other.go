//go:build !windows

package main

// entryPages: on Linux and macOS the input is UTF-8, nothing to guess.
func entryPages() []int { return nil }
