//go:build !windows

package installation

import "errors"

// eraseLater: irrelevant outside Windows (a running executable can be
// erased there).
func eraseLater(string) (string, error) {
	return "", errors.New("deferred deletion is only supported on Windows")
}
