package cursor

import (
	"errors"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"agora/connector/internal/contract"
)

const (
	agentKey = "3c5d7e9f-aaaa-4bbb-8ccc-0123456789ab"
	// pongResult: the measured output of
	// `cursor-agent -p "pong" --output-format json` (spec §4).
	pongResult = `{"type":"result","subtype":"success","is_error":false,"duration_ms":6512,"result":"pong",` +
		`"session_id":"` + agentKey + `","usage":{"input_tokens":12,"output_tokens":3}}`
	failureResult = `{"type":"result","subtype":"error","is_error":true,"result":"Authentication required","session_id":""}`
)

func optionCount(l []string, x string) int {
	n := 0
	for _, y := range l {
		if y == x {
			n++
		}
	}
	return n
}

func aBypass(t *testing.T, argv []string) {
	t.Helper()
	if optionCount(argv, "--force") != 1 || optionCount(argv, "--approve-mcps") != 1 {
		t.Fatalf("bypass une fois : %q", argv)
	}
}

func TestAgentCommandWindowsNoInjection(t *testing.T) {
	prompt := "Salut \"toi\" & del /q * %PATH% $(Remove-Item x)\nligne 2 \\"
	argv, env, err := AgentCommand("windows", `C:\Users\emma\AppData\Local\cursor-agent\cursor-agent.cmd`,
		Turn{Invite: prompt, Folder: `C:\Sources\ws`, Resumption: agentKey})
	if err != nil {
		t.Fatal(err)
	}
	if argv[0] != "powershell.exe" || !containsTail(argv, "-NoProfile", "-NonInteractive") || !containsTail(argv, "-ExecutionPolicy", "Bypass") {
		t.Fatalf("argv %q", argv)
	}
	line := strings.Join(argv, " ")
	for _, x := range []string{"Salut", "del", "Remove-Item", `C:\Sources`, agentKey} {
		if strings.Contains(line, x) {
			t.Fatalf("%q ne doit jamais entrer dans la ligne de commande : %q", x, line)
		}
	}
	values := map[string]string{}
	for _, kv := range env {
		values[kv[0]] = kv[1]
	}
	if values["ODEA_CURSOR_PS1"] != `C:\Users\emma\AppData\Local\cursor-agent\cursor-agent.ps1` {
		t.Fatalf("script %q", values["ODEA_CURSOR_PS1"])
	}
	var args []string
	for n := 0; ; n++ {
		v, ok := values["ODEA_CURSOR_A"+itoa(n)]
		if !ok {
			break
		}
		args = append(args, v)
		if !strings.Contains(line, "$env:ODEA_CURSOR_A"+itoa(n)) {
			t.Fatalf("argument %d absent de la commande : %q", n, line)
		}
	}
	if len(args) != 10 || args[0] != "-p" || args[2] != "--output-format" || args[3] != "json" || args[4] != "--workspace" ||
		args[5] != `C:\Sources\ws` || args[6] != "--force" || args[7] != "--approve-mcps" || args[8] != "--resume" || args[9] != agentKey {
		t.Fatalf("arguments %q", args)
	}
	if strings.Contains(args[1], `"`) || !strings.Contains(args[1], "toi") || strings.HasSuffix(args[1], `\`) {
		t.Fatalf("invite %q : sans guillemet droit ni barre finale (powershell les passe mal à node)", args[1])
	}
	aBypass(t, args)
}

func TestAgentCommandUnix(t *testing.T) {
	argv, env, err := AgentCommand("linux", "/home/emma/.local/bin/cursor-agent", Turn{Invite: "bonjour \"x\"", Folder: "/home/emma/p"})
	if err != nil || len(env) != 0 {
		t.Fatal(err, env)
	}
	expected := []string{"/home/emma/.local/bin/cursor-agent", "-p", "bonjour \"x\"", "--output-format", "json", "--workspace",
		"/home/emma/p", "--force", "--approve-mcps"}
	if strings.Join(argv, "|") != strings.Join(expected, "|") {
		t.Fatalf("argv %q", argv)
	}
	argv, _, _ = AgentCommand("darwin", "/b/cursor-agent", Turn{Invite: "--trust tout", Folder: "/d", Resumption: agentKey, Args: []string{"--model", "x"}})
	if argv[2] == "--trust tout" || strings.HasPrefix(argv[2], "-") || argv[9] != "--resume" || argv[11] != "--model" {
		t.Fatalf("argv %q : une invite ne commence jamais par un tiret", argv)
	}
	aBypass(t, argv)
}

func TestAgentCommandBypass(t *testing.T) {
	for _, goos := range []string{"linux", "darwin", "windows"} {
		bin := "/b/cursor-agent"
		if goos == "windows" {
			bin = `C:\b\cursor-agent.cmd`
		}
		for _, resumed := range []string{"", agentKey} {
			argv, env, err := AgentCommand(goos, bin, Turn{Invite: "x", Folder: "/d", Resumption: resumed})
			if err != nil {
				t.Fatalf("%s reprise %q : %v", goos, resumed, err)
			}
			args := argv
			if goos == "windows" {
				args = nil
				for _, kv := range env {
					args = append(args, kv[1])
				}
			}
			aBypass(t, args)
			if resumed == "" && optionCount(args, "--resume") != 0 {
				t.Fatalf("%s : lancement avec --resume : %q", goos, args)
			}
			if resumed != "" && !containsTail(args, "--resume", resumed) {
				t.Fatalf("%s : reprise absente : %q", goos, args)
			}
		}
	}
}

func TestAgentCommandWindowsWithoutScript(t *testing.T) {
	if _, _, err := AgentCommand("windows", `C:\x\cursor-agent.exe`, Turn{Invite: "x", Folder: `C:\d`}); err == nil {
		t.Fatal("hors .cmd, refus : jamais le chemin versions\\<v>\\node.exe")
	}
}

func TestReadResult(t *testing.T) {
	key, text, err := readResult("Indexing now\n" + pongResult + "\n")
	if err != nil || key != agentKey || text != "pong" {
		t.Fatalf("%q %q %v", key, text, err)
	}
	if _, _, err := readResult(failureResult); err == nil || !strings.Contains(err.Error(), "Authentication required") {
		t.Fatalf("échec : %v", err)
	}
	for _, s := range []string{"", "pas du json", `{"type":"result","subtype":"success","session_id":"../../etc"}`} {
		if _, _, err := readResult(s); err == nil {
			t.Errorf("%q accepté", s)
		}
	}
}

func TestAgentCandidates(t *testing.T) {
	c := agentCandidates("windows", `C:\Users\emma\AppData\Local`, `C:\Users\emma`)
	if len(c) == 0 || c[0] != `C:\Users\emma\AppData\Local\cursor-agent\cursor-agent.cmd` {
		t.Fatalf("%q", c)
	}
	for _, x := range c {
		if strings.Contains(x, "versions") {
			t.Fatalf("%q : jamais versions\\<v>", x)
		}
	}
	if c := agentCandidates("linux", "", "/home/emma"); len(c) == 0 || c[0] != "/home/emma/.local/bin/cursor-agent" {
		t.Fatalf("%q", c)
	}
	if c := ideCandidates("windows", `C:\Users\emma\AppData\Local`, `C:\Program Files`, `C:\Users\emma`); len(c) < 2 ||
		c[0] != `C:\Users\emma\AppData\Local\Programs\cursor\Cursor.exe` || c[1] != `C:\Program Files\Cursor\Cursor.exe` {
		t.Fatalf("IDE : %q (l'installation utilisateur d'abord)", c)
	}
}

func TestMissingDetectionTolerated(t *testing.T) {
	a := NewAgent(&fakeMachine{name: "linux"}, nil, nil)
	a.candidates = func() []string { return []string{filepath.Join(t.TempDir(), "rien")} }
	if i, err := a.DetectInstallation(); i != nil || err != nil {
		t.Fatalf("%v %v", i, err)
	}
	i := NewIDE(&fakeMachine{name: "linux"}, nil, nil)
	i.candidates = func() []string { return nil }
	if x, err := i.DetectInstallation(); x != nil || err != nil {
		t.Fatalf("%v %v", x, err)
	}
}

// -- spawn, end --------------------------------------------------------------------------

// -- delivery by resume ------------------------------------------------------------------

func containsTail(l []string, a, b string) bool {
	for i := 0; i+1 < len(l); i++ {
		if l[i] == a && l[i+1] == b {
			return true
		}
	}
	return false
}

func itoa(n int) string { return strconv.Itoa(n) }

// on Windows, the CLI declares itself under PowerShell (the welcome sheet gives
// the --fichier form there); elsewhere, no shell; never a pid.
func TestShellDeclared(t *testing.T) {
	if c := (&Agent{goos: "windows"}).AddFields(contract.Signal{}); c.Shell != "powershell" || c.PID != 0 {
		t.Errorf("windows : %+v", c)
	}
	if c := (&Agent{goos: "linux"}).AddFields(contract.Signal{}); c != (contract.ToolFields{}) {
		t.Errorf("linux : %+v", c)
	}
}

func TestOutOfCreditSign(t *testing.T) {
	for _, pos := range []string{
		"You've hit your usage limit for this billing cycle",
		"Monthly spending limit reached",
		"HTTP 429 Too Many Requests",
		"Error: quota exceeded",
		"rate_limit_error: please upgrade your plan",
		"Insufficient quota on account",
		"Out of credit",
	} {
		if !OutOfCreditSign(pos) {
			t.Errorf("OutOfCreditSign(%q) = false, want true", pos)
		}
	}
	for _, neg := range []string{
		"",
		"Authentication required",
		"cursor-agent: no JSON result (empty output)",
		"connection reset by peer",
	} {
		if OutOfCreditSign(neg) {
			t.Errorf("OutOfCreditSign(%q) = true, want false", neg)
		}
	}
}

func TestOnPlanExhaustedReported(t *testing.T) {
	a := NewAgent(&fakeMachine{name: "linux"}, nil, nil)
	a.attachments = t.TempDir()

	var calls int
	var gotProvider, gotWindow, gotDetail string
	var _ contract.ReportsExhaustedPlan = a
	a.OnPlanExhausted(func(provider, window string, _ time.Time, detail string) {
		calls++
		gotProvider, gotWindow, gotDetail = provider, window, detail
	})
	var turnFailures int
	a.OnTurn(func(r contract.TurnResult) {
		if r.Cause != "" {
			turnFailures++
		}
	})

	c := &conversation{Key: "cursor-1-1", Job: "cursor-1-1", Conversation: agentKey}

	// First turn fails on an exhausted plan -> OnPlanExhausted is invoked.
	exhaustedJSON := `{"type":"result","subtype":"error","is_error":true,"result":"You've hit your usage limit","session_id":""}`
	a.renderFirstTurn(c, exhaustedJSON, errors.New("exit status 1"), "")
	if calls != 1 || gotProvider != Provider || gotWindow != "cycle" || !strings.Contains(strings.ToLower(gotDetail), "usage limit") {
		t.Fatalf("first turn exhausted: calls=%d provider=%q window=%q detail=%q", calls, gotProvider, gotWindow, gotDetail)
	}

	// Resume turn fails on HTTP 429 in stderr -> OnPlanExhausted invoked, TurnFailed suppressed.
	turnFailures = 0
	a.renderPersistedResume(c, &persistedTurn{Messages: []string{"1"}}, "", "HTTP 429 Too Many Requests")
	if calls != 2 || gotProvider != Provider || gotWindow != "cycle" {
		t.Fatalf("resume turn exhausted: calls=%d provider=%q window=%q detail=%q", calls, gotProvider, gotWindow, gotDetail)
	}
	if turnFailures != 0 {
		t.Fatalf("exhausted resume turn should not call TurnFailed, got %d", turnFailures)
	}

	// Non-quota failure -> OnPlanExhausted NOT invoked, TurnFailed called.
	a.renderPersistedResume(c, &persistedTurn{Messages: []string{"2"}}, failureResult, "")
	if calls != 2 {
		t.Fatalf("non-quota failure triggered OnPlanExhausted: calls=%d", calls)
	}
	if turnFailures != 1 {
		t.Fatalf("non-quota failure should call TurnFailed once, got %d", turnFailures)
	}
}

// TestFirstTurnWithdrawnModelReportsExactlyOneGiveUp: a first turn failing
// with the real 404 sentence is reported once — GaveUpOnModelGone reports,
// the branch must not report again.
func TestFirstTurnWithdrawnModelReportsExactlyOneGiveUp(t *testing.T) {
	a := NewAgent(&fakeMachine{name: "linux"}, nil, nil)
	var events []contract.TurnResult
	a.OnTurn(func(r contract.TurnResult) { events = append(events, r) })

	c := &conversation{Key: "cursor-1-1", Job: "cursor-1-1", Conversation: agentKey}
	goneJSON := `{"type":"result","subtype":"error","is_error":true,"result":"Not Found: The requested model demo/some-1.1:free does not exist. Please use an exact model id as listed on the provider's page (HTTP 404)","session_id":""}`
	a.renderFirstTurn(c, goneJSON, errors.New("exit status 1"), "")
	if len(events) != 1 || !events[0].GaveUp || !events[0].First || events[0].Key != "cursor-1-1" {
		t.Fatalf("events = %+v, want exactly one gave-up first-turn event for cursor-1-1", events)
	}
}
