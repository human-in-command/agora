package gemini

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
)

type fakeShimService struct {
	agent *Agent
	calls int
}

func (s *fakeShimService) Send(command string, sig contract.Signal, _ time.Duration, _ bool) map[string]any {
	s.calls++
	if command != ShimSignal || s.agent == nil {
		return nil
	}
	obj, err := s.agent.shimSignal(sig.View(), 0, false)
	if err != nil || obj == nil {
		return nil
	}
	v, _ := pyjson.Load([]byte(pyjson.Dumps(obj, -1)))
	if o := pyjson.Obj(v); o != nil {
		out := map[string]any{}
		for _, k := range o.Keys() {
			out[k] = o.Get(k)
		}
		return out
	}
	return nil
}

func (*fakeShimService) Unsubscribed(string) bool { return false }
func (*fakeShimService) Log(string)               {}

func trialAgent(t *testing.T) *Agent {
	t.Helper()
	d := t.TempDir()
	t.Setenv("HOME", d)
	a := &Agent{
		goos:          "linux",
		home:          d,
		configFolder:  filepath.Join(d, ".gemini", "config"),
		convsFolder:   filepath.Join(d, ".gemini", "antigravity-cli", "conversations"),
		enginesFolder: filepath.Join(d, "gemini-moteurs"),
		fileState:     filepath.Join(d, "gemini_agy.json"),
		convs:         map[string]*conversation{},
		byJob:         map[string]*conversation{},
	}
	binDir := filepath.Join(d, ".odea", "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(binDir, "odea"), []byte("bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	return a
}

func TestGeminiHooksPlaceVerifyRemove(t *testing.T) {
	a := trialAgent(t)
	bin := filepath.Join(a.home, ".odea", "bin", "odea")
	path := filepath.Join(a.configFolder, "hooks.json")

	if currentState, err := a.Verify(); err != nil || !strings.HasSuffix(currentState, "missing") {
		t.Fatalf("avant pose : %q %v", currentState, err)
	}
	if _, err := a.Install(bin); err != nil {
		t.Fatalf("poser : %v", err)
	}
	if currentState, err := a.Verify(); err != nil || currentState != "in place" {
		t.Fatalf("après pose : %q %v", currentState, err)
	}
	// Idempotence: a second installation writes nothing.
	l2, err := a.Install(bin)
	if err != nil || !strings.Contains(l2, "already in place") {
		t.Fatalf("idempotence : %q %v", l2, err)
	}
	// Exact shape expected by agy: grouped PreToolUse (matcher+hooks), flat
	// PostInvocation (type+command+timeout).
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	v, err := pyjson.Load(raw)
	if err != nil {
		t.Fatal(err)
	}
	ag := pyjson.Obj(pyjson.Obj(v).Get("odea"))
	if ag == nil {
		t.Fatalf("lot agora absent : %s", raw)
	}
	pre := pyjson.List(ag.Get("PreToolUse"))
	post := pyjson.List(ag.Get("PostInvocation"))
	if len(pre) != 1 || pyjson.Str(pyjson.Obj(pre[0]).Get("matcher")) != "run_command" ||
		len(pyjson.List(pyjson.Obj(pre[0]).Get("hooks"))) != 1 {
		t.Fatalf("PreToolUse mal formé : %s", raw)
	}
	if len(post) != 1 || pyjson.Obj(post[0]).Get("hooks") != nil ||
		!strings.HasSuffix(pyjson.Str(pyjson.Obj(post[0]).Get("command")), "shim gemini after-invocation") {
		t.Fatalf("PostInvocation mal formé : %s", raw)
	}

	// Removal on a file created by Odea: the file disappears.
	lr, err := a.Remove()
	if err != nil || !strings.Contains(lr, "file deleted") {
		t.Fatalf("retrait seul : %q %v", lr, err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("hooks.json encore présent : %v", err)
	}

	// With a foreign set: installation and removal leave it intact.
	foreign := `{"perso":{"Stop":[{"type":"command","command":"echo fin"}]}}` + "\n"
	if err := os.MkdirAll(a.configFolder, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(foreign), 0o600); err != nil {
		t.Fatal(err)
	}
	if currentState, err := a.Verify(); err != nil || currentState != "none (tool not wired)" {
		t.Fatalf("lot étranger seul : %q %v", currentState, err)
	}
	if _, err := a.Install(bin); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Remove(); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("fichier supprimé malgré lot étranger : %v", err)
	}
	va, _ := pyjson.Load(after)
	ra := pyjson.Obj(va)
	if ra == nil || !ra.Has("perso") || ra.Has("odea") {
		t.Fatalf("lot étranger altéré ou agora resté : %s", after)
	}
}

func TestShimDeliveryMidTurnAndSubagent(t *testing.T) {
	a := trialAgent(t)
	a.clock = func() time.Time { return time.Date(2026, 11, 21, 18, 5, 0, 0, time.UTC) }
	const (
		job      = "gemini-1795265832-1"
		mainConv = "f25c129d-d6b2-4395-8cc6-a8a90d31c3ed"
		subConv  = "99999999-1111-2222-3333-444444444444"
		fromISO  = "2026-11-21T18:00:00.000000Z"
	)
	c := &conversation{
		Key:          job,
		Job:          job,
		Conversation: mainConv,
		Folder:       a.home,
		SID:          3581,
		Code:         "jopor",
		TurnSince:    fromISO,
		inACPTurn:    true,
		acpMessages:  []string{"99"},
	}
	a.retain(c)

	// identite carries ODEA_GEMINI_JOB for all turns (first and resumes).
	id := identity(c)
	if !slices.Contains(id, [2]string{"ODEA_GEMINI_JOB", job}) || !slices.Contains(id, [2]string{"ODEA_SESSION_CODE", "jopor"}) {
		t.Fatalf("identite incomplète : %v", id)
	}

	sid := int64(3581)
	sl, no := a.LocalSession(contract.SessionRef{SessionKey: job, SessionID: &sid})
	if no != nil {
		t.Fatalf("SessionLocale : %+v", no)
	}
	liv, err := a.OpenDelivery(sl, contract.Signal{Tool: Tool, Key: job, SessionID: sid, WithSessionID: true})
	if err != nil {
		t.Fatal(err)
	}
	defer liv.Close()

	// CurrentTurn: true only without hooks installed; as soon as PostInvocation is in
	// place, false (delivery in the middle of a turn is active, no waiting until the
	// end of the turn).
	tc, ok := liv.(contract.CurrentTurn)
	if !ok {
		t.Fatal("livraisonAgent n'implémente pas contrat.TourEnCours")
	}
	turnKey, since, inProgress := tc.CurrentTurn()
	if !inProgress || turnKey != job+":"+fromISO || since.Year() != 2026 {
		t.Fatalf("TourEnCours sans hooks : %q %v %v", turnKey, since, inProgress)
	}
	binHook := filepath.Join(a.home, ".odea", "bin", "odea")
	if _, err := a.Install(binHook); err != nil {
		t.Fatal(err)
	}
	if _, _, inProgress := tc.CurrentTurn(); inProgress {
		t.Fatal("TourEnCours vrai malgré PostInvocation en place")
	}
	if _, err := a.Remove(); err != nil {
		t.Fatal(err)
	}

	// Two messages arrive during the turn in progress: they stay in the queue.
	if err := liv.Deliver("[msg 101] Premier message", map[string]any{"id": "101", "fil": "1002"}); err != nil {
		t.Fatal(err)
	}
	if err := liv.Deliver("[msg 102] Second message", map[string]any{"id": "102", "fil": "1002"}); err != nil {
		t.Fatal(err)
	}
	a.jobs.Wait()

	svc := &fakeShimService{agent: a}
	envOutsideAgora := []string{"PATH=/usr/bin"}
	agoraEnv := []string{"ODEA_GEMINI_JOB=" + job, "ODEA_SESSION_ID=3581", "ODEA_SESSION_CODE=jopor"}

	// 1. Outside an Odea session: PostInvocation returns `{}`, PreToolUse returns
	//    `{"decision":"ask"}`, without a call to the service.
	var out, errBuf bytes.Buffer
	a.Run("apres-invocation", []byte(`{"conversationId":"`+mainConv+`"}`), envOutsideAgora, svc, &out, &errBuf)
	if strings.TrimSpace(out.String()) != "{}" || svc.calls != 0 {
		t.Fatalf("hors Odea PostInvocation : out=%q appels=%d", out.String(), svc.calls)
	}
	out.Reset()
	a.Run("avant-outil", []byte(`{"conversationId":"`+mainConv+`","toolCall":{"name":"run_command","args":{"CommandLine":"ls"}}}`), envOutsideAgora, svc, &out, &errBuf)
	if strings.TrimSpace(out.String()) != `{"decision":"ask"}` || svc.calls != 0 {
		t.Fatalf("hors Odea PreToolUse : out=%q appels=%d", out.String(), svc.calls)
	}

	// 2. Subagent: PostInvocation does NOT consume the parent's queue.
	out.Reset()
	a.Run("apres-invocation", []byte(`{"conversationId":"`+subConv+`"}`), agoraEnv, svc, &out, &errBuf)
	if strings.TrimSpace(out.String()) != "{}" {
		t.Fatalf("sous-agent PostInvocation a injecté : %q", out.String())
	}

	// 3. Subagent: PreToolUse allows `odea lire` (local `allow`), refuses
	//    `odea ecrire` (`deny`).
	callsBefore := svc.calls
	out.Reset()
	a.Run("avant-outil", []byte(`{"conversationId":"`+subConv+`","toolCall":{"name":"run_command","args":{"CommandLine":"odea lire 1002"}}}`), agoraEnv, svc, &out, &errBuf)
	if strings.TrimSpace(out.String()) != `{"decision":"allow"}` || svc.calls != callsBefore {
		t.Fatalf("lecture agora a interrogé le service ou bloqué : out=%q appels=%d→%d", out.String(), callsBefore, svc.calls)
	}
	out.Reset()
	a.Run("avant-outil", []byte(`{"conversationId":"`+subConv+`","toolCall":{"name":"run_command","args":{"CommandLine":"odea ecrire 1002 <<'FIN'\nsalut\nFIN"}}}`), agoraEnv, svc, &out, &errBuf)
	if !strings.Contains(out.String(), `"decision": "deny"`) && !strings.Contains(out.String(), `"decision":"deny"`) {
		t.Fatalf("sous-agent écriture non refusée : %q", out.String())
	}

	// 4. Main agent: PreToolUse allows `odea ecrire` (`{"decision":"allow"}`).
	out.Reset()
	a.Run("avant-outil", []byte(`{"conversationId":"`+mainConv+`","toolCall":{"name":"run_command","args":{"CommandLine":"odea ecrire 1002 <<'FIN'\nsalut\nFIN"}}}`), agoraEnv, svc, &out, &errBuf)
	if strings.TrimSpace(out.String()) != `{"decision":"allow"}` {
		t.Fatalf("agent principal bloqué à tort : %q", out.String())
	}

	// 5. Main agent: PostInvocation injects the 2 messages + force_continue, and
	//    acknowledges at once the turn's message (99) + the injected ones (101, 102).
	out.Reset()
	a.Run("apres-invocation", []byte(`{"conversationId":"`+mainConv+`"}`), agoraEnv, svc, &out, &errBuf)
	resp := out.String()
	if !strings.Contains(resp, "[msg 101] Premier message") || !strings.Contains(resp, "[msg 102] Second message") ||
		!strings.Contains(resp, "force_continue") || !strings.Contains(resp, "odea -s jopor") {
		t.Fatalf("injection en plein tour inattendue : %q", resp)
	}
	ent := liv.(contract.Entered).Entered()
	if !slices.Equal(ent, []string{"99", "101", "102"}) {
		t.Fatalf("entrées accusées : reçu %v, attendu [99 101 102]", ent)
	}
	// Queue emptied: the next PostInvocation returns `{}` and Entrees() does not
	// duplicate.
	out.Reset()
	a.Run("apres-invocation", []byte(`{"conversationId":"`+mainConv+`"}`), agoraEnv, svc, &out, &errBuf)
	if strings.TrimSpace(out.String()) != "{}" {
		t.Fatalf("deuxième PostInvocation non vide : %q", out.String())
	}
	if rest := liv.(contract.Entered).Entered(); len(rest) != 0 {
		t.Fatalf("doublon d'entrées : %v", rest)
	}

	// End of the turn: CurrentTurn goes back to false.
	a.mu.Lock()
	c.inACPTurn = false
	c.acpMessages = nil
	a.mu.Unlock()
	if _, _, inProgress := tc.CurrentTurn(); inProgress {
		t.Fatal("TourEnCours encore vrai après la fin du tour")
	}
}
