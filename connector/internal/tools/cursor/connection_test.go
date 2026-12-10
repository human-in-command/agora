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
	if StatusState([]byte(teamStatus)) != contract.Connected || statusNeedsProof([]byte(teamStatus)) {
		t.Fatal("authenticated with its account: connected, nothing more to ask")
	}
	for _, out := range []string{noUserStatus, emptyUser} {
		if StatusState([]byte(out)) != contract.Connected || !statusNeedsProof([]byte(out)) {
			t.Fatalf("authenticated without an account must ask `models`: %s", out)
		}
	}
	for _, out := range []string{notLoggedInStatus, notLoggedInStatusJSON, "", "not json"} {
		if statusNeedsProof([]byte(out)) {
			t.Fatalf("nothing to verify for %q", out)
		}
	}
}

func TestModelsState(t *testing.T) {
	cases := map[string]string{
		"Error: Authentication required. Run 'agent login' first.": contract.Disconnected,
		"auto - Auto\nsome-model - Some model (default)":           contract.Unknown,
		"":                                 contract.Unknown,
		"dial tcp: network is unreachable": contract.Unknown,
		`{"userEmail":null,"subscriptionTier":null}`: contract.Unknown,
	}
	for out, want := range cases {
		if got := ModelsState([]byte(out)); got != want {
			t.Errorf("ModelsState(%q) = %s, want %s", out, got, want)
		}
	}
}

func fakeAgent(status, proof string) *Agent {
	return &Agent{
		status: func() ([]byte, error) { return []byte(status), nil },
		proof:  func() ([]byte, error) { return []byte(proof), nil },
	}
}

func TestReadStateChecksModelsOnlyWhenStatusCannotSay(t *testing.T) {
	if got := fakeAgent(teamStatus, "Error: Authentication required. Run 'agent login'").readState(); got != contract.Connected {
		t.Fatalf("status with its account is enough: %s", got)
	}
	if got := fakeAgent(noUserStatus, "Error: Authentication required. Run 'agent login'").readState(); got != contract.Disconnected {
		t.Fatalf("expired tokens: %s, want disconnected", got)
	}
	if got := fakeAgent(noUserStatus, "dial tcp: timeout").readState(); got != contract.Unknown {
		t.Fatalf("`models` unreadable: %s, want unknown, never disconnected", got)
	}
}

func TestConcludeLoginFollowsTheSameCheck(t *testing.T) {
	a := fakeAgent(noUserStatus, "Error: Authentication required. Run 'agent login'")
	if out := a.concludeLogin(); out.Connected {
		t.Fatalf("a login that left expired tokens is not a success: %+v", out)
	}
	a = fakeAgent(teamStatus, "")
	if out := a.concludeLogin(); !out.Connected {
		t.Fatalf("status with its account: %+v", out)
	}
}
