// Package version carries the version of the binary, set at build time:
//
//	go build -ldflags "-X agora/connector/internal/version.Version=<v>"
//
// Without it, "dev". `agora version --verifier` (the trial run of an update)
// prints the version alone and returns 0.
package version

import (
	"fmt"
	"runtime"

	"agora/connector/internal/machine"
)

// Version: set by -ldflags -X; "dev" otherwise.
var Version = "dev"

// Target: `linux-amd64`, `darwin-arm64`, `windows-amd64`… (key of the
// manifest).
func Target() string { return machine.BuildTarget() }

// Text: `agora <version> (<target>, <go>)`.
func Text() string {
	return fmt.Sprintf("agora %s (%s, %s)", Version, Target(), runtime.Version())
}
