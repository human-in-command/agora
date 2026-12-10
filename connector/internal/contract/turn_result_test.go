package contract

import (
	"strings"
	"testing"
)

func TestPublicCauseHidesWhatIsPrivate(t *testing.T) {
	for _, secret := range []string{
		"/home/someone/project", `C:\Users\someone\x`, "https://example.test/cb?code=1",
		"sk-abcdef123456", "someone@example.test", "192.0.2.7:443",
		"eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.eyJzdWIiOiIxIn0.abcdefghijklmnopqrstuvwxyz",
		"0f8fad5b-d9cb-469f-a165-70867728950e",
	} {
		if got := PublicCause("failed near " + secret + " today"); strings.Contains(got, secret) || !strings.HasPrefix(got, "failed near [") {
			t.Errorf("%q shown in %q", secret, got)
		}
	}
	for _, s := range []string{"api_key=hunter2", "Authorization: Bearer hunter2", `"token": "hunter2"`} {
		if got := PublicCause("refused " + s); strings.Contains(got, "hunter2") {
			t.Errorf("%q shown in %q", s, got)
		}
	}
}

func TestPublicCauseIsOneBoundedReadableLine(t *testing.T) {
	if got := PublicCause("\x1b[31mAuthentication required.\x1b[0m\n  Run login first"); got != "Authentication required. Run login first" {
		t.Fatalf("got %q", got)
	}
	if n := len([]rune(PublicCause(strings.Repeat("word ", 500)))); n > 160 {
		t.Fatalf("%d characters", n)
	}
}

func TestSignInNeeded(t *testing.T) {
	for _, s := range []string{"Authentication required", "Not logged in · Please run /login",
		"OAuth token has expired", "opencode: Unauthorized (HTTP 401)"} {
		if !SignInNeeded(s) {
			t.Errorf("sign-in not seen in %q", s)
		}
	}
	for _, s := range []string{"model not found", "exit status 1", "connection refused", "timed out after 401 ms"} {
		if SignInNeeded(s) {
			t.Errorf("sign-in seen in %q", s)
		}
	}
}
