package cursor

import (
	"testing"

	"agora/connector/internal/contract"
)

// Invented outputs, shaped like those of cursor-agent.
const (
	noUserStatus = `{"status":"authenticated","isAuthenticated":true,"hasAccessToken":true,"hasRefreshToken":true}`
	emptyUser    = `{"status":"authenticated","isAuthenticated":true,"userInfo":{}}`
)

func TestStatusStateWithAndWithoutAccount(t *testing.T) {
	if StatusState([]byte(teamStatus)) != contract.Connected || statusNeedsAbout([]byte(teamStatus)) {
		t.Fatal("authenticated with its account: connected, nothing more to ask")
	}
	for _, out := range []string{noUserStatus, emptyUser} {
		if StatusState([]byte(out)) != contract.Connected || !statusNeedsAbout([]byte(out)) {
			t.Fatalf("authenticated without an account must ask `about`: %s", out)
		}
	}
	for _, out := range []string{notLoggedInStatus, notLoggedInStatusJSON, "", "not json"} {
		if statusNeedsAbout([]byte(out)) {
			t.Fatalf("nothing to verify for %q", out)
		}
	}
}

func TestAboutState(t *testing.T) {
	cases := map[string]string{
		"Not logged in":                    contract.Disconnected,
		`{"userEmail":"Not logged in"}`:    contract.Disconnected,
		"error: NOT LOGGED IN":             contract.Disconnected,
		aboutPro:                           contract.Unknown,
		"":                                 contract.Unknown,
		"dial tcp: network is unreachable": contract.Unknown,
	}
	for out, want := range cases {
		if got := AboutState([]byte(out)); got != want {
			t.Errorf("AboutState(%q) = %s, want %s", out, got, want)
		}
	}
}

func fakeAgent(status, about string) *Agent {
	return &Agent{
		status: func() ([]byte, error) { return []byte(status), nil },
		about:  func() ([]byte, error) { return []byte(about), nil },
	}
}

func TestReadStateChecksAboutOnlyWhenStatusCannotSay(t *testing.T) {
	if got := fakeAgent(teamStatus, "Not logged in").readState(); got != contract.Connected {
		t.Fatalf("status with its account is enough: %s", got)
	}
	if got := fakeAgent(noUserStatus, "Not logged in").readState(); got != contract.Disconnected {
		t.Fatalf("expired tokens: %s, want disconnected", got)
	}
	if got := fakeAgent(noUserStatus, "dial tcp: timeout").readState(); got != contract.Unknown {
		t.Fatalf("`about` unreadable: %s, want unknown, never disconnected", got)
	}
}

func TestConcludeLoginFollowsTheSameCheck(t *testing.T) {
	a := fakeAgent(noUserStatus, "Not logged in")
	if out := a.concludeLogin(); out.Connected {
		t.Fatalf("a login that left expired tokens is not a success: %+v", out)
	}
	a = fakeAgent(teamStatus, "")
	if out := a.concludeLogin(); !out.Connected {
		t.Fatalf("status with its account: %+v", out)
	}
}
