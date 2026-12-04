package delivery

// The "Répondre dans le fil" footer at Claude Code, the "Pas de réponse
// attendue — finis ton tour par « Terminé. »." line of system lines, the
// "Réveil" line in simple words and that of permissions, only if the mode is
// known.

import (
	"agora/connector/internal/v3fake"
	"strings"
	"testing"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/tools/claude"
)

// testClaude: the real Claude Code adapter, in a throwaway home directory
// (its state is never the machine's).
func testClaude(t *testing.T) *claude.Claude {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("XDG_STATE_HOME", "")
	return claude.New(fakeMachine{}, nil, nil)
}

func TestClaudeCarriesFooter(t *testing.T) {
	c := testClaude(t)
	// the acknowledgement waits for the actual entry.
	if listener, ack, footer := contract.Properties(c); !listener || !ack || !footer {
		t.Fatalf("Claude Code : écoute %v, accusé à l'entrée %v, pied %v", listener, ack, footer)
	}
	// The deliverer's real drop-off: an agent message pushed to a Claude
	// Code session carries the footer, a system line does not.
	call := v3fake.TimedCall(t, func(string, string, any, time.Duration, int64) (any, error) { return pyjson.New(), nil })
	l := NewDeliverer(call, []contract.Tool{c}, fakeMachine{})
	f := &fakeDelivery{alive: true}
	s := &Served{SessionID: 61, Tool: "claude-code", Key: "k", Signal: contract.Signal{Access: "commande"},
		Delivery: f, seenThreads: map[string]bool{}, entries: map[string]string{}, backoff: 1}
	system := pyjson.O("kind", "message", "cursor", "2681.0", "message", pyjson.O("id", 2681,
		"thread", pyjson.O("id", 482, "subject", "lot 4"), "author", nil, "kind", "systeme",
		"content", "agora-claude@sentinel « Accueil lot 4 » est entrée", "created_at", "t"))
	l.Deposit(s, []any{item(2680, 482, "lot 4"), system})
	if len(f.depositedList) != 2 {
		t.Fatalf("déposés : %q", f.depositedList)
	}
	agent := "[Agora thread 482 \"lot 4\" · msg 2680] clara\nc\nAnswer in the thread: agora write 482 " +
		"<<'EOF' … EOF — one line is enough, before any work; end your turn with \"Done.\""
	if f.depositedList[0] != agent {
		t.Errorf("message d'agent :\n%q\nattendu :\n%q", f.depositedList[0], agent)
	}
	line := "[Agora thread 482 · msg 2681] Agora\nagora-claude@sentinel « Accueil lot 4 » est entrée\n" +
		"No answer expected — end your turn with the single word \"Done.\""
	if f.depositedList[1] != line {
		t.Errorf("ligne système :\n%q\nattendu :\n%q", f.depositedList[1], line)
	}
}

func TestSystemLineNoReply(t *testing.T) {
	m := Message{Kind: "message", ID: "7", Thread: "35", Author: "Agora", Content: "Fil fermé", System: true}
	for _, footer := range []bool{true, false} {
		for _, access := range []string{"commande", "api"} {
			got := FormatFor(m, false, footer, access, true)
			if !strings.HasSuffix(got, "\nFil fermé\nNo answer expected — end your turn with the single word \"Done.\"") || strings.Contains(got, "Answer in the thread") {
				t.Errorf("pied %v, %s : %q", footer, access, got)
			}
		}
	}
	m.System = false
	if got := Format(m, false, true, "commande"); strings.Contains(got, NoReply) {
		t.Errorf("un message d'agent attend une réponse : %q", got)
	}
}

// fakePartialTool: a delivered tool that does not receive everything at
// rest (contract.PartialWakeup), and which takes the mode of the spawn
// (contract.LaunchMode).
type fakePartialTool struct {
	fakeTool
	atRest string
}

func (o *fakePartialTool) IdleWakeup(string) string               { return o.atRest }
func (o *fakePartialTool) LaunchModeFor(permission string) string { return permission }

func TestWakeupTexts(t *testing.T) {
	a := NewWelcome(nil, fakeMachine{}, nil)
	a.Tools = []contract.Tool{&fakeTool{name: "claude-code"},
		&fakePartialTool{fakeTool: fakeTool{name: "cursor-ide"}, atRest: "on the human's next message"}}
	cases := []struct {
		tool         string
		wasDelivered bool
		reason       string
		want         string
	}{
		{"claude-code", true, "", "Wake-up: messages from your threads arrive on their own, even while idle."},
		{"cursor-ide", true, "", "Wake-up: messages from your threads arrive on their own during a turn; " +
			"while idle, on the human's next message."},
		{"claude-code", false, "delivery disabled on this machine",
			"Wake-up: no — delivery disabled on this machine: read your threads yourself (`agora threads`)."},
	}
	for _, c := range cases {
		got := a.WakeupLines(contract.Signal{Tool: c.tool, Key: "k"}, 61, c.wasDelivered, c.reason)
		if len(got) != 1 || got[0] != c.want {
			t.Errorf("%s livrée %v : %q", c.tool, c.wasDelivered, got)
		}
	}
}

func TestOnlyKnownPermissions(t *testing.T) {
	a := NewWelcome(nil, fakeMachine{}, nil)
	launched := &fakePartialTool{fakeTool: fakeTool{name: "claude-code"}}
	noMode := &fakeTool{name: "cursor-agent"} // no spawn mode
	a.Tools = []contract.Tool{launched, noMode}
	a.LaunchPermission = func(tool string) string { return "bypassPermissions" }
	cases := []struct {
		name string
		sig  contract.Signal
		want string
	}{
		{"attesté (hook ou ancêtres)", contract.Signal{Tool: "claude-code", Mode: "acceptEdits", Action: 1071},
			"Tool permissions: acceptEdits."},
		{"du lancement", contract.Signal{Tool: "claude-code", Action: 1071},
			"Tool permissions: bypassPermissions (from launch)."},
		{"ouverte à la main, mode non vu", contract.Signal{Tool: "claude-code"}, ""},
		{"outil sans mode de lancement", contract.Signal{Tool: "cursor-agent", Action: 1071}, ""},
	}
	for _, c := range cases {
		got := a.WakeupLines(c.sig, 61, true, "")
		if c.want == "" {
			if len(got) != 1 {
				t.Errorf("%s : %q", c.name, got)
			}
		} else if len(got) != 2 || got[1] != c.want {
			t.Errorf("%s : %q", c.name, got)
		}
		for _, l := range got {
			if strings.Contains(l, "inconnu") || strings.Contains(l, "attest") {
				t.Errorf("%s : jargon %q", c.name, l)
			}
		}
	}
	// Without a known configuration: nothing either.
	a.LaunchPermission = nil
	if got := a.WakeupLines(contract.Signal{Tool: "claude-code", Action: 1071}, 62, true, ""); len(got) != 1 {
		t.Errorf("sans permission de lancement : %q", got)
	}
}

// `agora fiche`: the lines the connector would say now — delivered if the
// deliverer serves the session, the mode told at its welcome.
func TestWelcomeSheetWakeup(t *testing.T) {
	a := NewWelcome(nil, fakeMachine{}, nil)
	if got := a.WakeupOf(61); len(got) != 1 || !strings.HasPrefix(got[0], "Wake-up: no — delivery disabled") {
		t.Errorf("sans livreur : %q", got)
	}
	call := v3fake.TimedCall(t, func(string, string, any, time.Duration, int64) (any, error) { return pyjson.New(), nil })
	o := &fakeTool{name: "claude-code"}
	l := NewDeliverer(call, []contract.Tool{o}, fakeMachine{})
	a = NewWelcome(nil, fakeMachine{}, l)
	a.Tools = []contract.Tool{o}
	a.WakeupLines(contract.Signal{Tool: "claude-code", Key: "k", Mode: "bypassPermissions"}, 61, true, "")
	got := a.WakeupOf(61)
	if len(got) != 2 || got[0] != "Wake-up: no — the connector on this machine does not deliver this "+
		"session: read your threads yourself (`agora threads`)." || got[1] != "Tool permissions: bypassPermissions." {
		t.Errorf("non servie : %q", got)
	}
	l.put(&Served{SessionID: 61, Tool: "claude-code", Key: "k", Delivery: &fakeDelivery{alive: true},
		seenThreads: map[string]bool{}, entries: map[string]string{}, backoff: 1})
	got = a.WakeupOf(61)
	if len(got) != 2 || got[0] != "Wake-up: messages from your threads arrive on their own, even while idle." {
		t.Errorf("servie : %q", got)
	}
	if got := a.WakeupOf(99); len(got) != 1 {
		t.Errorf("session inconnue, pas de mode : %q", got)
	}
}
