//go:build !windows

package claude

import (
	"net"
	"time"

	"agora/connector/internal/contract"
)

// Claude Code's messaging on Linux and macOS: a Unix socket.
const (
	viaMessaging         = "session messaging socket (CLAUDE_CODE_MESSAGING_SOCKET)"
	messagingReliability = contract.Observed
)

// isChannel: is the path (still) a socket?
func isChannel(p string) (bool, error) { return isSocket(p) }

func openChannel(path string) (channel, error) {
	return net.DialTimeout("unix", path, 5*time.Second)
}

// endWrite: half-close, then the response is read to the end.
func endWrite(c channel) bool {
	if u, ok := c.(*net.UnixConn); ok {
		_ = u.CloseWrite()
	}
	return true
}
