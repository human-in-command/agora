//go:build !linux

package machine

// ActiveScope: see scopes_linux.go. Outside Linux, no systemd scope.
type ActiveScope struct {
	Name    string
	Since   string
	Process []string
}

// ActiveScopes: nothing outside Linux.
func ActiveScopes(string) []ActiveScope { return nil }
