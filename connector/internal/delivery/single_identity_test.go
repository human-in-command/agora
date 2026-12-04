package delivery

// A single identity line per welcome, that of the server's welcome sheet (it
// carries the session number and the tool). The connector no longer prefixes
// its own to a received sheet; it keeps it in the outputs without a sheet
// (refusal, unreachable).

import (
	"agora/connector/internal/v3fake"
	"strings"
	"testing"
	"time"

	"agora/connector/internal/api"
	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
)

const serverSheet = "Agora — tu es sentinel-control-claude (Claude Code, dépôt sentinel-control), " +
	"session « dalor » · pilote (n° 61), réveil : poussée.\nNaissance : ouverte à la main.\nRègles d'Agora :\n"

// welcomeSheetOf: a welcome for which Agora returns `fiche` (or the error
// `err`).
func welcomeSheetOf(t *testing.T, sheet string, err error) *Welcome {
	t.Helper()
	a := NewWelcome(v3fake.TimedCall(t, func(m, ch string, _ any, _ time.Duration, _ int64) (any, error) {
		switch {
		case m == "POST" && ch == "/v2/sessions":
			return pyjson.O("session_id", 61, "code", "dalor", "role", "pilote", "identity",
				pyjson.O("machine", "sentinel", "repo", "sentinel-control", "agent_type", "claude-code",
					"handle", "sentinel-control-claude", "name", "sentinel-control-claude"),
				"wake_mode", "poussee"), nil
		case m == "GET":
			if err != nil {
				return nil, err
			}
			return pyjson.O("text", sheet), nil
		}
		t.Fatalf("appel inattendu %s %s", m, ch)
		return nil, nil
	}), fakeMachine{parents: map[int]int{999: 4242}}, nil)
	a.Tools = []contract.Tool{&fakeTool{name: "claude-code", label: "Claude Code"}}
	a.Root = func(string) string { return "/home/alice/sentinel-control" }
	return a
}

// agoraLines: the identity lines of an output — the server's one ("Agora —
// tu es"), the connector's one ("Agora — <machine> › ").
func agoraLines(output string) (server, connector int) {
	for _, l := range strings.Split(output, "\n") {
		switch {
		case strings.HasPrefix(l, "Agora — tu es"):
			server++
		case strings.HasPrefix(l, "Agora — sentinel ›"):
			connector++
		}
	}
	return
}

func TestHookSingleIdentityLine(t *testing.T) {
	output := pyjson.Str(welcomeSheetOf(t, serverSheet, nil).Start(pauseSignal(), 999, true).Get("output"))
	if s, c := agoraLines(output); s != 1 || c != 0 {
		t.Fatalf("serveur %d, connecteur %d :\n%s", s, c, output)
	}
	if !strings.HasPrefix(output, "Agora — tu es") || !strings.Contains(output, "\nWake-up: ") {
		t.Errorf("la fiche ouvre l'accueil, le réveil le ferme :\n%s", output)
	}
	// The session spawned by the connector (cursor-agent): likewise.
	d, err := welcomeSheetOf(t, serverSheet, nil).DeclareLaunched(contract.Signal{Tool: "claude-code",
		Key: "3c5d7e9f-aaaa-4bbb-8ccc-0123456789ab", Cwd: "/home/alice/sentinel-control", Source: "startup"})
	if err != nil {
		t.Fatal(err)
	}
	if s, c := agoraLines(d.Welcome); s != 1 || c != 0 {
		t.Fatalf("lancée : serveur %d, connecteur %d :\n%s", s, c, d.Welcome)
	}
}

// Without a welcome sheet, the connector's line remains: the session knows
// who it is.
func TestHookWithoutSheetKeepsConnectorIdentity(t *testing.T) {
	for name, err := range map[string]error{
		"refusée":     &api.Refusal{Code: 403, ErrorName: "autre_session"},
		"injoignable": &api.Unreachable{},
	} {
		output := pyjson.Str(welcomeSheetOf(t, "", err).Start(pauseSignal(), 999, true).Get("output"))
		if s, c := agoraLines(output); s != 0 || c != 1 {
			t.Errorf("%s : serveur %d, connecteur %d :\n%s", name, s, c, output)
		}
		if !strings.HasPrefix(output, "Agora — sentinel › sentinel-control › Claude Code · session \"dalor\" · pilote (#61") {
			t.Errorf("%s :\n%s", name, output)
		}
	}
	d, err := welcomeSheetOf(t, "", &api.Unreachable{}).DeclareLaunched(contract.Signal{Tool: "claude-code",
		Key: "3c5d7e9f-aaaa-4bbb-8ccc-0123456789ab", Cwd: "/home/alice/sentinel-control", Source: "startup"})
	if err != nil {
		t.Fatal(err)
	}
	if s, c := agoraLines(d.Welcome); s != 0 || c != 1 {
		t.Errorf("lancée sans fiche : serveur %d, connecteur %d :\n%s", s, c, d.Welcome)
	}
}
