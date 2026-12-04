package claude

import "testing"

// On Windows, no PATH line: the HKCU Path is enough, and `C:\…:$PATH` would be
// wrong under Git Bash. Moved from `cmd/agora`.
func TestPathLine(t *testing.T) {
	if l := pathLine("linux", "/home/x/.local/bin", true, false); l != `export PATH="/home/x/.local/bin:$PATH"` {
		t.Fatalf("linux : %q", l)
	}
	for _, c := range []struct {
		goos            string
		exists, present bool
	}{{"windows", true, false}, {"linux", false, false}, {"linux", true, true}} {
		if l := pathLine(c.goos, `C:\Users\x\.agora\bin`, c.exists, c.present); l != "" {
			t.Fatalf("%+v : %q", c, l)
		}
	}
}
