package installation

import "testing"

// `<name>@agora` is a human's address; no machine can be called `agora`
// (same rule as `RE_MACHINE` on the server side).
func TestValidMachineName(t *testing.T) {
	for _, name := range []string{"alien", "sentinel", "agora-2", "mon-agora", "a"} {
		if !ValidMachineName(name) {
			t.Errorf("%q refusé, attendu accepté", name)
		}
	}
	for _, name := range []string{"agora", "", "-x", "Alien", "a_b"} {
		if ValidMachineName(name) {
			t.Errorf("%q accepté, attendu refusé", name)
		}
	}
}
