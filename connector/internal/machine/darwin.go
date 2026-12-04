//go:build darwin

package machine

import (
	"os/exec"

	"agora/connector/internal/contract"
)

// darwin: skeleton. To be ported when a Mac arrives: LOCAL_PEERPID and
// LOCAL_PEERCRED for the peer, sysctl kern.proc.pid (x/sys/unix
// SysctlKinfoProc) for the parent and the start. The service (launchd,
// service_darwin.go) is written but not proven, for lack of a Mac so far.
type darwin struct{ skeleton }

func localePath() contract.Machine { return darwin{} }

func (darwin) Name() string { return "darwin" }

func (darwin) PointerPath() contract.Pointer { return unixLink{} }

// BrowserCommand: `open <address>`.
func BrowserCommand(address string) *exec.Cmd { return exec.Command("open", address) }

// WhyNot: the unported capability of the machine (`pourquoi_pas`).
func (darwin) WhyNot() map[string]string {
	return map[string]string{"agora/host.fs.browse": "macOS adapter not ported"}
}
