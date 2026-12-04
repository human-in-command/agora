// Moved from internal/local/erreurs_win_test.go.
package machine

import "testing"

func TestWindowsErrorName(t *testing.T) {
	for code, name := range map[uintptr]string{
		10061: "ConnectionRefusedError", 2: "FileNotFoundError", 3: "FileNotFoundError",
		5: "PermissionError", 10054: "ConnectionResetError", 109: "BrokenPipeError",
		232: "BrokenPipeError", 10060: "TimeoutError", 87: "",
	} {
		if n := WindowsErrorName(code); n != name {
			t.Errorf("%d : %q, attendu %q", code, n, name)
		}
	}
}
