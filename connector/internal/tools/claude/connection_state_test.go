package claude

// (A): Claude's login state, reported to Agora on each heartbeat.

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"agora/connector/internal/contract"
)

func simulatedAuth(b *bench, loggedIn bool, readings *int) {
	b.c.readAuth = func() (*authStatus, error) {
		*readings++
		return ReadAuthStatus(`{"loggedIn":` + strconv.FormatBool(loggedIn) +
			`,"email":"x@y","loginExpiresAt":"2026-12-12T06:12:17.242Z"}`)
	}
}

func TestReadAuthStatus(t *testing.T) {
	if _, err := ReadAuthStatus(`{"authMethod":"claude.ai"}`); err == nil {
		t.Fatal("sans loggedIn : inconnu, pas « connecté »")
	}
	s, err := ReadAuthStatus(`{"loggedIn":false}`)
	if err != nil || *s.LoggedIn {
		t.Fatalf("%v %v", s, err)
	}
}

// A real night: the daemon says auth_required since 23:21, the credentials date
// from before. Logged out since the daemon's time, with the messages held on the
// machine; a "logged in" from `claude auth status` does not contradict it.
func TestConnectionLoggedOutFromDaemon(t *testing.T) {
	b := newBench(t)
	n := 0
	simulatedAuth(b, true, &n)
	credentials(t, b, time.Now().Add(-2*time.Hour))
	since := time.Now().Add(-time.Hour).Truncate(time.Millisecond)
	status := `{"status":"auth_required","since":` + strconv.FormatInt(since.UnixMilli(), 10) + `}`
	if err := os.WriteFile(filepath.Join(b.c.root, "daemon-auth-status.json"), []byte(status), 0o600); err != nil {
		t.Fatal(err)
	}
	b.c.launchedList["job"] = &launchedConversation{Job: "job", Key: bgKey}
	a := b.c.pendingFolder(bgKey)
	if err := os.MkdirAll(a, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"1-agora-65036.json", "2-agora-65037.json", "autre.json"} {
		if err := os.WriteFile(filepath.Join(a, f), []byte(`{}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	e := b.c.Connection()
	if e.State != contract.Disconnected || !e.Since.Equal(since) || e.Pending != 2 || e.Reason == "" {
		t.Fatalf("%+v", e)
	}
	if e.ExpiresAt.IsZero() || n != 1 {
		t.Fatalf("échéance lue une fois : %+v (%d lectures)", e, n)
	}
	// Logged in again: credentials rewritten after the daemon — connected, and the
	// command is not re-run before its interval.
	credentials(t, b, time.Now())
	e = b.c.Connection()
	if e.State != contract.Connected || !e.Since.IsZero() || n != 1 {
		t.Fatalf("%+v (%d lectures)", e, n)
	}
}

// Credentials in the keychain (nothing on disk): only `claude auth status` can
// report the logout; it also holds back wake-ups.
func TestConnectionByAuthStatus(t *testing.T) {
	b := newBench(t)
	n := 0
	simulatedAuth(b, false, &n)
	e := b.c.Connection()
	if e.State != contract.Disconnected || e.Source != "claude auth status" || e.Since.IsZero() {
		t.Fatalf("%+v", e)
	}
	if b.c.logout() == "" {
		t.Fatal("la veille doit aussi le savoir")
	}
	// Reconnected: re-read after authLoggedOut.
	old := authLoggedOut
	authLoggedOut = 0
	t.Cleanup(func() { authLoggedOut = old })
	simulatedAuth(b, true, &n)
	if e := b.c.Connection(); e.State != contract.Connected || n != 2 {
		t.Fatalf("%+v (%d lectures)", e, n)
	}
}
