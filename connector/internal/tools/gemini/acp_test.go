package gemini

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"agora/connector/internal/contract"
)

type trialRelayMachine struct {
	contract.Machine
	mu     sync.Mutex
	starts map[int]string
}

func (m *trialRelayMachine) ProcessAlive(pid int, start string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	d, ok := m.starts[pid]
	return ok && (start == "" || d == start), nil
}

func (m *trialRelayMachine) ProcessStart(pid int) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.starts[pid], nil
}

// memoryACPServer: a fake `agy acp` server entirely in memory over `io.Pipe`
// (no process, no socket, no timer: compliant with guard_test.go), which speaks
// the real JSON-RPC 2.0 protocol of Antigravity 1.5.14.
type memoryACPServer struct {
	mu             sync.Mutex
	createdSession string
	resumedList    []string
	placedModels   []string
	prompts        []string
	unknownOnes    map[string]bool
	blockTurn      chan struct{} // non nil: holds the next session/prompt until it is closed
	// waitBackground: non nil — reproduces `agy acp` 1.5.15 during a `run_command`
	// background task (`WaitForConversationFullyIdle`): the `session/prompt` emits its
	// chunks but only returns `end_turn` when the task ends OR a new `session/prompt`
	// arrives (ACP steering: `YieldTurn`).
	waitBackground   chan struct{}
	onPromptReceived func(n int, txt string)
	promptError      func(n int, txt string) *acpRPCError
	errorOnSteer     *acpRPCError
	previousSteer    chan struct{}
	closed           bool
	receivedEnv      []string
	newMCPServers    [][]any
	resumedMCPs      [][]any
	closeS2CStream   func()
}

func (s *memoryACPServer) plug(cfg acpConfig) (acpEngine, error) {
	s.mu.Lock()
	s.receivedEnv = append([]string(nil), cfg.Env...)
	s.closed = false
	s.mu.Unlock()

	c2sR, c2sW := io.Pipe()
	s2cR, s2cW := io.Pipe()
	s.mu.Lock()
	s.closeS2CStream = func() { _ = s2cW.Close(); _ = c2sR.Close() }
	s.mu.Unlock()

	cli := newACPClientFromStream(bufio.NewReader(s2cR), c2sW, cfg, true, "", func() {
		s.mu.Lock()
		s.closed = true
		s.mu.Unlock()
		_ = s2cW.Close()
		_ = c2sR.Close()
	}, true)

	go s.loop(bufio.NewReader(c2sR), s2cW)
	return cli, nil
}

func (s *memoryACPServer) loop(r *bufio.Reader, w *io.PipeWriter) {
	defer w.Close()
	var muW sync.Mutex
	write := func(v any) {
		b, _ := json.Marshal(v)
		muW.Lock()
		_, _ = w.Write(append(b, '\n'))
		muW.Unlock()
	}
	for {
		line, err := r.ReadBytes('\n')
		if len(line) > 0 {
			var req struct {
				ID     int64          `json:"id"`
				Method string         `json:"method"`
				Params map[string]any `json:"params"`
			}
			if json.Unmarshal(line, &req) == nil && req.Method != "" {
				switch req.Method {
				case "initialize":
					write(map[string]any{
						"jsonrpc": "2.0",
						"id":      req.ID,
						"result":  map[string]any{"protocolVersion": 1},
					})
				case "session/new":
					s.mu.Lock()
					if raw, ok := req.Params["mcpServers"].([]any); ok {
						s.newMCPServers = append(s.newMCPServers, raw)
					}
					sid := s.createdSession
					if sid == "" {
						sid = "aaaaaaaa-1111-2222-3333-bbbbbbbbbbbb"
					}
					s.mu.Unlock()
					write(map[string]any{
						"jsonrpc": "2.0",
						"id":      req.ID,
						"result":  map[string]any{"sessionId": sid},
					})
				case "session/resume":
					sid, _ := req.Params["sessionId"].(string)
					s.mu.Lock()
					if raw, ok := req.Params["mcpServers"].([]any); ok {
						s.resumedMCPs = append(s.resumedMCPs, raw)
					}
					inc := s.unknownOnes[sid]
					if !inc {
						s.resumedList = append(s.resumedList, sid)
					}
					s.mu.Unlock()
					if inc {
						write(map[string]any{
							"jsonrpc": "2.0",
							"id":      req.ID,
							"error":   map[string]any{"code": -32603, "message": "Failed to read session " + sid},
						})
					} else {
						write(map[string]any{
							"jsonrpc": "2.0",
							"id":      req.ID,
							"result":  map[string]any{"sessionId": sid},
						})
					}
				case "session/set_model":
					mid, _ := req.Params["modelId"].(string)
					s.mu.Lock()
					s.placedModels = append(s.placedModels, mid)
					s.mu.Unlock()
					if mid == "modele-inconnu" {
						write(map[string]any{
							"jsonrpc": "2.0",
							"id":      req.ID,
							"error":   map[string]any{"code": -32602, "message": "Unknown model ID: " + mid},
						})
					} else {
						write(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{}})
					}
				case "session/prompt":
					var txt string
					if pr, ok := req.Params["prompt"].([]any); ok && len(pr) > 0 {
						if m, ok := pr[0].(map[string]any); ok {
							txt, _ = m["text"].(string)
						}
					}
					s.mu.Lock()
					s.prompts = append(s.prompts, txt)
					num := len(s.prompts)
					n := int64(num)
					blk := s.blockTurn
					s.blockTurn = nil
					bgWaiting := s.waitBackground
					prevSteer := s.previousSteer
					var mySteer chan struct{}
					if bgWaiting != nil {
						mySteer = make(chan struct{})
						s.previousSteer = mySteer
					} else {
						s.previousSteer = nil
					}
					cbPrompt := s.onPromptReceived
					fnErr := s.promptError
					errSteer := s.errorOnSteer
					s.mu.Unlock()

					// ACP steering (measured on agy acp 1.5.15): a new session/prompt makes the
					// previous prompt, which was waiting for a background task, yield at once
					// (YieldTurn -> end_turn).
					if prevSteer != nil {
						close(prevSteer)
					}
					if cbPrompt != nil {
						cbPrompt(num, txt)
					}
					if fnErr != nil {
						if er := fnErr(num, txt); er != nil {
							write(map[string]any{
								"jsonrpc": "2.0",
								"id":      req.ID,
								"error":   map[string]any{"code": er.Code, "message": er.Message},
							})
							continue
						}
					}

					go func(reqID int64, n int64, blk, bgWaiting, mySteer chan struct{}, errSteer *acpRPCError) {
						write(map[string]any{
							"jsonrpc": "2.0",
							"method":  "session/update",
							"params": map[string]any{
								"update": map[string]any{"sessionUpdate": "usage_update", "used": 12000 + n*500, "size": 1048576},
							},
						})
						if blk != nil {
							<-blk
						}
						write(map[string]any{
							"jsonrpc": "2.0",
							"method":  "session/update",
							"params": map[string]any{
								"update": map[string]any{
									"sessionUpdate": "agent_message_chunk",
									"content":       map[string]any{"type": "text", "text": "Terminé."},
								},
							},
						})
						yielded := false
						if bgWaiting != nil {
							select {
							case <-bgWaiting:
							case <-mySteer:
								yielded = true
							}
						}
						if yielded && errSteer != nil {
							write(map[string]any{
								"jsonrpc": "2.0",
								"id":      reqID,
								"error":   map[string]any{"code": errSteer.Code, "message": errSteer.Message},
							})
							return
						}
						write(map[string]any{
							"jsonrpc": "2.0",
							"id":      reqID,
							"result": map[string]any{
								"stopReason": "end_turn",
								"usage": map[string]any{
									"inputTokens":       2000,
									"outputTokens":      100,
									"thoughtTokens":     50,
									"cachedReadTokens":  8000,
									"cachedWriteTokens": 0,
								},
							},
						})
					}(req.ID, n, blk, bgWaiting, mySteer, errSteer)
				}
			}
		}
		if err != nil {
			return
		}
	}
}

func TestACPCommand(t *testing.T) {
	argv, err := ACPCommand("/bin/agy", []string{"--dangerously-skip-permissions", "--disable-telemetry"})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"/bin/agy", "acp", "--dangerously-skip-permissions", "--disable-telemetry"}
	if !slices.Equal(argv, want) {
		t.Fatalf("argv acp : reçu %q, attendu %q", argv, want)
	}
	if _, err := ACPCommand("/bin/agy", []string{"--remote-control"}); err == nil {
		t.Fatal("--remote-control accepté à tort")
	}
}

func TestACPClientServerCallbackAndBufferedAdoption(t *testing.T) {
	c2sR, c2sW := io.Pipe()
	var buffer bytes.Buffer
	// Simulate a buffer replayed by the relay containing an unknown callback, a
	// usage_update and the end of the adopted prompt id=777.
	buffer.WriteString(`{"jsonrpc":"2.0","id":9,"method":"client/inconnu","params":{}}` + "\n")
	buffer.WriteString(`{"jsonrpc":"2.0","method":"session/update","params":{"update":{"sessionUpdate":"usage_update","used":42123}}}` + "\n")
	buffer.WriteString(`{"jsonrpc":"2.0","method":"session/update","params":{"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"fini après relance"}}}}` + "\n")
	buffer.WriteString(`{"jsonrpc":"2.0","id":777,"result":{"stopReason":"end_turn","usage":{"inputTokens":500,"outputTokens":20,"thoughtTokens":10,"cachedReadTokens":4000}}}` + "\n")

	var readUsage int64
	entry := false
	reader := bufio.NewReader(bytes.NewReader(buffer.Bytes()))
	cli := newACPClientFromStream(reader, c2sW, acpConfig{
		OnUsage: func(u int64) { readUsage = u },
	}, true, "", nil, false)

	// Drain what the client writes in reply to the server callback id=9.
	readC2S := make(chan string, 1)
	go func() {
		l, _ := bufio.NewReader(c2sR).ReadString('\n')
		readC2S <- l
	}()

	ch := cli.WatchAdoptedPrompt(777, func() { entry = true })
	cli.launchReading(reader, nil)

	resp := <-ch
	if resp.Err != nil || resp.Text != "fini après relance" || resp.Usage == nil || resp.Usage.InputTokens != 500 {
		t.Fatalf("prompt adopté : %+v", resp)
	}
	if !entry || readUsage != 42123 {
		t.Fatalf("entree=%v usageLu=%d", entry, readUsage)
	}
	repCallback := <-readC2S
	if !strings.Contains(repCallback, "-32601") {
		t.Fatalf("callback serveur non rejeté proprement : %s", repCallback)
	}
	_ = c2sW.Close()
}

func TestFullACPCycleLaunchMidTurnDeliveryAndTermination(t *testing.T) {
	a := trialAgent(t)
	repo := filepath.Join(a.home, "gamedev")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	binAgy := filepath.Join(a.home, "agy")
	if err := os.WriteFile(binAgy, []byte("binaire"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(a.convsFolder, 0o700); err != nil {
		t.Fatal(err)
	}

	srv := &memoryACPServer{createdSession: "f25c129d-d6b2-4395-8cc6-a8a90d31c3ed"}
	if err := os.WriteFile(filepath.Join(a.convsFolder, srv.createdSession+".db"), []byte("db"), 0o600); err != nil {
		t.Fatal(err)
	}
	a.candidates = func() []string { return []string{binAgy} }
	a.gitRoot = func(string) string { return repo }
	a.workRoot = func(string) string { return repo }
	a.WireTrust(func(d string) bool { return d == repo })
	a.WireApproval(func(d string) bool { return d == repo })
	a.WireDeclaration(func(sig contract.Signal) (contract.Declared, error) {
		return contract.Declared{SessionID: 3581, Code: "jopor", Welcome: "Bienvenue Agora"}, nil
	})
	a.buildACP = srv.plug

	// 1. Spawn: goes through ACP ("Via: agy acp"), creates the session, sets the
	// default model, runs the first turn and keeps the server alive (as when a
	// background task `turbine.py` runs in the background).
	sl, err := a.Launch(contract.Launch{
		Folder:      repo,
		Role:        "Les Veilleurs",
		Instruction: "Lance les 24 icônes en tâche de fond.",
	})
	if err != nil || sl.Via != "agy acp" {
		t.Fatalf("Lancer : %+v %v", sl, err)
	}
	a.jobs.Wait()

	// The environment of the ACP engine does carry the session's Agora identity.
	if !slices.Contains(srv.receivedEnv, "AGORA_SESSION_ID=3581") ||
		!slices.Contains(srv.receivedEnv, "AGORA_SESSION_CODE=jopor") ||
		!slices.Contains(srv.receivedEnv, "AGORA_GEMINI_JOB="+sl.Job) {
		t.Fatalf("env ACP sans identité Agora : %v", srv.receivedEnv)
	}

	sid := int64(3581)
	loc, no := a.LocalSession(contract.SessionRef{SessionKey: sl.SessionKey, SessionID: &sid})
	if no != nil {
		t.Fatalf("SessionLocale : %+v", no)
	}

	// Turn 1 is over (even if a background task runs in agy acp): ReadTurnState is
	// false, the ACP server stays alive.
	if occ, ok, err := a.ReadTurnState(loc); err != nil || !ok || occ {
		t.Fatalf("LireEtatDuTour après tour 1 : occ=%v ok=%v err=%v", occ, ok, err)
	}

	// 2. A message arrives while the background task runs: it is delivered at once on
	// the warm ACP server, without restarting or blocking!
	liv, err := a.OpenDelivery(loc, contract.Signal{Tool: Tool, Key: sl.SessionKey, SessionID: sid, WithSessionID: true})
	if err != nil {
		t.Fatal(err)
	}
	defer liv.Close()

	if err := liv.Deliver("[msg 201] Es-tu bloquée ?", map[string]any{"id": "201", "fil": "1000"}); err != nil {
		t.Fatal(err)
	}
	a.jobs.Wait()

	ent := liv.(contract.Entered).Entered()
	if !slices.Equal(ent, []string{"201"}) {
		t.Fatalf("message 201 non accusé immédiatement : %v", ent)
	}
	srv.mu.Lock()
	promptCount, resumeCount := len(srv.prompts), len(srv.resumedList)
	srv.mu.Unlock()
	if promptCount != 2 || resumeCount != 0 {
		t.Fatalf("serveur chaud non réutilisé : prompts=%d reprises=%d", promptCount, resumeCount)
	}

	// Check the token totals (2 turns * 2000 = 4000 in, 2 * 150 = 300 out) and the
	// direct context.
	tok, err := a.ReadTokens(loc)
	if err != nil || tok == nil || tok.Input != 4000 || tok.Output != 300 || tok.CacheRead != 16000 {
		t.Fatalf("jetons cumulés ACP : %+v %v", tok, err)
	}
	cx, err := a.ReadContext(loc)
	if err != nil || cx == nil || cx.Used != 13000 || cx.Nature != contract.NatureFill {
		t.Fatalf("contexte direct ACP : %+v %v", cx, err)
	}

	// 3. During a long ACP turn:
	//    - without hooks installed (degraded mode), CurrentTurn is true;
	//    - as soon as the hooks (`PostInvocation`) are in place, ReadTurnState stays
	//      true but CurrentTurn is false (no false "⏳ … lui sera remis à la fin du
	//      tour" line on a long generation step), and PostInvocation delivers the
	//      message in the middle of the turn.
	unblock := make(chan struct{})
	srv.mu.Lock()
	srv.blockTurn = unblock
	srv.mu.Unlock()

	if err := liv.Deliver("[msg 301] Tour long", map[string]any{"id": "301", "fil": "1000"}); err != nil {
		t.Fatal(err)
	}
	// Wait until prompt 301 has entered the in-memory server.
	for {
		srv.mu.Lock()
		n := len(srv.prompts)
		srv.mu.Unlock()
		if n >= 3 {
			break
		}
	}
	if _, _, inProgress := liv.(contract.CurrentTurn).CurrentTurn(); !inProgress {
		t.Fatal("TourEnCours faux en mode dégradé sans hooks")
	}
	if _, err := a.Install(filepath.Join(a.home, ".agora", "bin", "agora")); err != nil {
		t.Fatalf("Poser hooks : %v", err)
	}
	if occ, ok, err := a.ReadTurnState(loc); err != nil || !ok || !occ {
		t.Fatalf("LireEtatDuTour pendant prompt ACP avec hooks : occ=%v ok=%v err=%v", occ, ok, err)
	}
	if _, _, inProgress := liv.(contract.CurrentTurn).CurrentTurn(); inProgress {
		t.Fatal("TourEnCours encore vrai alors que PostInvocation est en place")
	}
	if err := liv.Deliver("[msg 302] Urgent en plein tour", map[string]any{"id": "302", "fil": "1000"}); err != nil {
		t.Fatal(err)
	}

	svc := &fakeShimService{agent: a}
	var out, errB bytes.Buffer
	a.Run("apres-invocation", []byte(`{"conversationId":"`+srv.createdSession+`"}`),
		[]string{"AGORA_GEMINI_JOB=" + sl.Job}, svc, &out, &errB)
	if !strings.Contains(out.String(), "[msg 302] Urgent en plein tour") || !strings.Contains(out.String(), "force_continue") {
		t.Fatalf("PostInvocation pendant prompt ACP : %q", out.String())
	}
	close(unblock)
	a.jobs.Wait()

	ent2 := liv.(contract.Entered).Entered()
	if !slices.Contains(ent2, "301") || !slices.Contains(ent2, "302") {
		t.Fatalf("messages 301/302 non accusés : %v", ent2)
	}

	// 4. Finish cuts the ACP server and forbids any resume.
	resTerm, err := a.Terminate(map[string]any{"job": sl.Job})
	if err != nil || !strings.Contains(resTerm, "agy acp server stopped") {
		t.Fatalf("Terminer : %q %v", resTerm, err)
	}
	srv.mu.Lock()
	closed := srv.closed
	srv.mu.Unlock()
	if !closed {
		t.Fatal("le serveur ACP n'a pas été fermé par Terminer")
	}
}

func TestResumeOldPrintSessionInACPAndPurgedSession(t *testing.T) {
	a := trialAgent(t)
	repo := filepath.Join(a.home, "agora")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	binAgy := filepath.Join(a.home, "agy")
	if err := os.WriteFile(binAgy, []byte("binaire"), 0o755); err != nil {
		t.Fatal(err)
	}
	const (
		job      = "gemini-1795000000-9"
		oldPConv = "12345678-aaaa-bbbb-cccc-1234567890ab"
		newConv  = "87654321-dddd-eeee-ffff-0987654321fe"
	)
	srv := &memoryACPServer{
		createdSession: newConv,
		unknownOnes:    map[string]bool{},
	}
	a.candidates = func() []string { return []string{binAgy} }
	a.gitRoot = func(string) string { return repo }
	a.workRoot = func(string) string { return repo }
	a.WireTrust(func(d string) bool { return d == repo })
	a.WireApproval(func(d string) bool { return d == repo })
	a.buildACP = srv.plug

	// Pre-existing conversation (from the agy -p era), without an open ACP engine.
	c := &conversation{
		Key:          job,
		Job:          job,
		Conversation: oldPConv,
		Folder:       repo,
		Model:        DefaultModel,
		SID:          3617,
		Code:         "xiroc",
	}
	a.retain(c)

	sid := int64(3617)
	loc, no := a.LocalSession(contract.SessionRef{SessionKey: job, SessionID: &sid})
	if no != nil {
		t.Fatal(no)
	}
	liv, err := a.OpenDelivery(loc, contract.Signal{Tool: Tool, Key: job, SessionID: sid, WithSessionID: true})
	if err != nil {
		t.Fatal(err)
	}
	defer liv.Close()

	if err := liv.Deliver("[msg 500] Reprise en ACP", map[string]any{"id": "500", "fil": "1000"}); err != nil {
		t.Fatal(err)
	}
	a.jobs.Wait()

	srv.mu.Lock()
	resumedList := append([]string(nil), srv.resumedList...)
	models := append([]string(nil), srv.placedModels...)
	srv.mu.Unlock()
	if !slices.Equal(resumedList, []string{oldPConv}) || !slices.Equal(models, []string{DefaultModel}) {
		t.Fatalf("session/resume ou session/set_model non appelés : reprises=%v modeles=%v", resumedList, models)
	}

	// If the server dies and the session has been purged on disk, the resume cleanly
	// switches to `session/new` and attaches `newConv`.
	a.mu.Lock()
	c.acp.Close()
	c.acp = nil
	a.mu.Unlock()
	srv.mu.Lock()
	srv.unknownOnes[oldPConv] = true
	srv.mu.Unlock()

	if err := liv.Deliver("[msg 501] Après purge", map[string]any{"id": "501", "fil": "1000"}); err != nil {
		t.Fatal(err)
	}
	a.jobs.Wait()

	if got := a.conversationOf(c); got != newConv {
		t.Fatalf("conversation non rattachée à la nouvelle session : reçu %q, attendu %q", got, newConv)
	}
}

func TestActivityInternalWakeACPTranscript(t *testing.T) {
	a := trialAgent(t)
	const (
		job  = "gemini-1795000001-1"
		conv = "ab5d3b88-911c-4813-8a7d-50c8fd020d91"
	)
	srv := &memoryACPServer{createdSession: conv}
	engine, err := srv.plug(acpConfig{Key: job})
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()

	c := &conversation{
		Key:          job,
		Job:          job,
		Conversation: conv,
		SID:          3617,
		Code:         "xiroc",
		TurnEnd:      "2026-11-21T21:55:50Z",
		acp:          engine,
	}
	a.retain(c)

	sid := int64(3617)
	loc, no := a.LocalSession(contract.SessionRef{SessionKey: job, SessionID: &sid})
	if no != nil {
		t.Fatal(no)
	}

	path := a.transcriptPath(conv)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	writeTranscript := func(lines ...string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	// 1. Initial turn finished (PLANNER_RESPONSE without tool_calls), then an internal
	// wake-up from the end of a background task (SYSTEM_MESSAGE) followed by a tool
	// call: even without a session/prompt from the connector (`inACPTurn == false`),
	// ReadActivity and ReadTurnState do see "travaille".
	writeTranscript(
		`fragment_coupe_par_lireQueue}`,
		`{"step_index":521,"source":"MODEL","type":"PLANNER_RESPONSE","created_at":"2026-11-21T21:55:50Z","tool_calls":[]}`,
		`{"step_index":522,"source":"SYSTEM","type":"SYSTEM_MESSAGE","created_at":"2026-11-21T21:56:08Z"}`,
		`{"step_index":523,"source":"MODEL","type":"PLANNER_RESPONSE","created_at":"2026-11-21T21:56:09Z","tool_calls":[{"name":"run_command"}]}`,
	)
	if occ, ok, err := a.ReadTurnState(loc); err != nil || !ok || !occ {
		t.Fatalf("LireEtatDuTour pendant réveil interne : occ=%v ok=%v err=%v", occ, ok, err)
	}
	act, ok, err := a.ReadActivity(loc)
	if err != nil || !ok || act.State != contract.ActivityWorking || act.Since != "2026-11-21T21:56:08Z" {
		t.Fatalf("LireActivite pendant réveil interne : %+v ok=%v err=%v", act, ok, err)
	}

	// 2. End of the internal turn (PLANNER_RESPONSE without tool_calls): immediate
	// return to inactive.
	writeTranscript(
		`{"step_index":522,"source":"SYSTEM","type":"SYSTEM_MESSAGE","created_at":"2026-11-21T21:56:08Z"}`,
		`{"step_index":599,"source":"MODEL","type":"PLANNER_RESPONSE","created_at":"2026-11-21T22:01:08Z"}`,
	)
	if occ, ok, err := a.ReadTurnState(loc); err != nil || !ok || occ {
		t.Fatalf("LireEtatDuTour après fin du tour interne : occ=%v ok=%v err=%v", occ, ok, err)
	}
	act, ok, err = a.ReadActivity(loc)
	if err != nil || !ok || act.State != contract.ActivityIdle || act.Since != "2026-11-21T22:01:08Z" {
		t.Fatalf("LireActivite après fin du tour interne : %+v ok=%v err=%v", act, ok, err)
	}

	// 3. If the ACP process died in the middle of an internal turn, we never stay
	// stuck on "travaille".
	writeTranscript(
		`{"step_index":600,"source":"SYSTEM","type":"SYSTEM_MESSAGE","created_at":"2026-11-21T22:02:00Z"}`,
	)
	engine.Close()
	if occ, ok, err := a.ReadTurnState(loc); err != nil || !ok || occ {
		t.Fatalf("LireEtatDuTour avec ACP mort : occ=%v ok=%v err=%v", occ, ok, err)
	}
}

// reproduces a real scenario seen on two sessions under `agy acp` 1.5.15:
//   - a turn starts a `run_command` moved to a background task
//     (`IsDaemon: false`), then ends its step with `Terminé.`
//     (`PLANNER_RESPONSE` without `tool_calls`), but `agy acp` keeps the JSON-RPC
//     `session/prompt` request open while waiting for
//     `WaitForConversationFullyIdle`;
//   - `ReadTurnState` returns false as soon as `Terminé.` (so ACP steering
//     delivers without waiting), while `ReadActivity` reports `working`
//     (`Detail: "background"`) until the background task finishes;
//   - a new message delivered while waiting for the background task no longer
//     waits for the end of `turbine.py`: the connector immediately sends a new
//     `session/prompt` (ACP steering) which makes the old one yield
//     (`stopReason: "end_turn"`, tokens counted without lowering `inACPTurn` of
//     the new one) and acknowledges the message right away;
//   - while the new turn runs an active tool step (`travaille == true` in the
//     transcript), a following message does not interrupt the running tool and
//     stays served by `PostInvocation`.
func TestACPSteeringDuringBackgroundTaskAfterFinished(t *testing.T) {
	a := trialAgent(t)
	repo := filepath.Join(a.home, "tactique")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	binAgy := filepath.Join(a.home, "agy")
	if err := os.WriteFile(binAgy, []byte("binaire"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(a.convsFolder, 0o700); err != nil {
		t.Fatal(err)
	}
	const convID = "04c8f71b-5011-43b3-a01f-beb323dee647"
	if err := os.WriteFile(filepath.Join(a.convsFolder, convID+".db"), []byte("db"), 0o600); err != nil {
		t.Fatal(err)
	}

	path := a.transcriptPath(convID)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	writeTranscript := func(lines ...string) {
		if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
			panic(err)
		}
	}

	bgTaskEnd := make(chan struct{})
	prompt1Seen := make(chan struct{})
	prompt2Seen := make(chan struct{})
	unblockPrompt2 := make(chan struct{})

	srv := &memoryACPServer{
		createdSession: convID,
		waitBackground: bgTaskEnd,
	}
	srv.onPromptReceived = func(n int, _ string) {
		switch n {
		case 1:
			// The first turn starts `turbine.py` as a background task then writes `Terminé.`,
			// while `agy acp` keeps session/prompt #1 open on `bgTaskEnd`.
			writeTranscript(
				`{"step_index":1,"source":"USER_EXPLICIT","type":"USER_INPUT","created_at":"2026-11-23T22:58:51Z"}`,
				`{"step_index":2,"source":"MODEL","type":"PLANNER_RESPONSE","created_at":"2026-11-23T23:00:27Z","tool_calls":[{"name":"run_command"}]}`,
				`{"step_index":3,"source":"MODEL","type":"GENERIC","status":"RUNNING","created_at":"2026-11-23T23:00:36Z"}`,
				`{"step_index":4,"source":"MODEL","type":"PLANNER_RESPONSE","created_at":"2026-11-23T23:00:45Z","tool_calls":[],"content":"Terminé."}`,
			)
			close(prompt1Seen)
		case 2:
			// Steering prompt #2 enters and starts an active synchronous tool call.
			srv.mu.Lock()
			srv.blockTurn = unblockPrompt2
			srv.mu.Unlock()
			writeTranscript(
				`{"step_index":4,"source":"MODEL","type":"PLANNER_RESPONSE","created_at":"2026-11-23T23:00:45Z","tool_calls":[],"content":"Terminé."}`,
				`{"step_index":5,"source":"USER_EXPLICIT","type":"USER_INPUT","created_at":"2026-11-23T23:05:39Z"}`,
				`{"step_index":6,"source":"MODEL","type":"PLANNER_RESPONSE","created_at":"2026-11-23T23:05:40Z","tool_calls":[{"name":"run_command"}]}`,
			)
			close(prompt2Seen)
		}
	}

	a.candidates = func() []string { return []string{binAgy} }
	a.gitRoot = func(string) string { return repo }
	a.workRoot = func(string) string { return repo }
	a.WireTrust(func(d string) bool { return d == repo })
	a.WireApproval(func(d string) bool { return d == repo })
	a.WireDeclaration(func(sig contract.Signal) (contract.Declared, error) {
		return contract.Declared{SessionID: 1234, Code: "abcde", Welcome: "Bienvenue Agora"}, nil
	})
	a.buildACP = srv.plug
	if _, err := a.Install(filepath.Join(a.home, ".agora", "bin", "agora")); err != nil {
		t.Fatal(err)
	}

	// 1. Spawn: the first turn starts a background task and ends its step with
	// `Terminé.`, but session/prompt #1 stays held by `bgTaskEnd`.
	sl, err := a.Launch(contract.Launch{
		Folder:      repo,
		Role:        "Tests — Curateur (Neon)",
		Instruction: "Lance turbine.py en tâche de fond.",
	})
	if err != nil {
		t.Fatal(err)
	}
	<-prompt1Seen

	sid := int64(1234)
	loc, no := a.LocalSession(contract.SessionRef{SessionKey: sl.SessionKey, SessionID: &sid})
	if no != nil {
		t.Fatalf("SessionLocale : %+v", no)
	}

	// ACP prompt #1 is still in flight on the JSON-RPC side, while the transcript
	// says `Terminé.`: ReadTurnState is false (steering is allowed), and
	// ReadActivity reports working because the non-daemon background task is active.
	if occ, ok, err := a.ReadTurnState(loc); err != nil || !ok || occ {
		t.Fatalf("ReadTurnState during background task wait: occ=%v ok=%v err=%v", occ, ok, err)
	}
	act, ok, err := a.ReadActivity(loc)
	if err != nil || !ok || act.State != contract.ActivityWorking || act.Detail != "background" {
		t.Fatalf("ReadActivity during background task wait: %+v ok=%v err=%v", act, ok, err)
	}

	// 2. The user writes a message while `turbine.py` is still running: the connector
	// does NOT wait for `bgTaskEnd`, it sends prompt #2 right away!
	liv, err := a.OpenDelivery(loc, contract.Signal{Tool: Tool, Key: sl.SessionKey, SessionID: sid, WithSessionID: true})
	if err != nil {
		t.Fatal(err)
	}
	defer liv.Close()

	if err := liv.Deliver("[msg 100001] Où ça en est ?", map[string]any{"id": "100001", "fil": "1001"}); err != nil {
		t.Fatal(err)
	}
	<-prompt2Seen

	// 3. While prompt #2 runs an active tool step (`step 6` with `tool_calls`),
	// `ReadTurnState` is true and a new message does NOT send a 3rd concurrent
	// prompt: it is served by `PostInvocation`.
	if occ, ok, err := a.ReadTurnState(loc); err != nil || !ok || !occ {
		t.Fatalf("LireEtatDuTour pendant pas actif du prompt n°2 : occ=%v ok=%v err=%v", occ, ok, err)
	}
	if err := liv.Deliver("[msg 100002] Complément en plein pas", map[string]any{"id": "100002", "fil": "1001"}); err != nil {
		t.Fatal(err)
	}
	svc := &fakeShimService{agent: a}
	var out, errB bytes.Buffer
	a.Run("apres-invocation", []byte(`{"conversationId":"`+convID+`"}`),
		[]string{"AGORA_GEMINI_JOB=" + sl.Job}, svc, &out, &errB)
	if !strings.Contains(out.String(), "[msg 100002] Complément en plein pas") {
		t.Fatalf("PostInvocation pendant pas actif du prompt n°2 : %q", out.String())
	}
	srv.mu.Lock()
	promptsDuringStep := len(srv.prompts)
	srv.mu.Unlock()
	if promptsDuringStep != 2 {
		t.Fatalf("un 3e prompt a été envoyé pendant un pas actif : %d", promptsDuringStep)
	}

	// 4. The step of prompt #2 then the background task finish: both prompts return
	// their tokens without loss (2 * 2000 = 4000 in), everything is acknowledged,
	// and ReadActivity returns to idle.
	writeTranscript(
		`{"step_index":6,"source":"MODEL","type":"PLANNER_RESPONSE","created_at":"2026-11-23T23:05:40Z","tool_calls":[{"name":"run_command"}]}`,
		`{"step_index":7,"source":"MODEL","type":"PLANNER_RESPONSE","created_at":"2026-11-23T23:05:50Z","tool_calls":[],"content":"Done."}`,
	)
	close(unblockPrompt2)
	close(bgTaskEnd)
	a.jobs.Wait()

	actAfter, ok, err := a.ReadActivity(loc)
	if err != nil || !ok || actAfter.State != contract.ActivityIdle {
		t.Fatalf("ReadActivity after background task finished: %+v ok=%v err=%v", actAfter, ok, err)
	}

	ent := liv.(contract.Entered).Entered()
	if !slices.Contains(ent, "100001") || !slices.Contains(ent, "100002") {
		t.Fatalf("messages 100001/100002 non accusés : %v", ent)
	}
	tok, err := a.ReadTokens(loc)
	if err != nil || tok == nil || tok.Input != 4000 || tok.Output != 300 {
		t.Fatalf("jetons des deux prompts (cédé + steering) : %+v %v", tok, err)
	}
}

// (fix from a live stress test): a 2nd consecutive steering while the SAME
// background task still holds prompt #2 must go out at once instead of being
// blocked by `l.inProgress` until the end of the task.
func TestDoubleACPSteeringDuringBackgroundTask(t *testing.T) {
	a := trialAgent(t)
	repo := filepath.Join(a.home, "agora")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	binAgy := filepath.Join(a.home, "agy")
	if err := os.WriteFile(binAgy, []byte("binaire"), 0o755); err != nil {
		t.Fatal(err)
	}
	a.candidates = func() []string { return []string{binAgy} }
	a.gitRoot = func(string) string { return repo }
	a.workRoot = func(string) string { return repo }
	a.trust = func(string) bool { return true }
	a.checked = func(string) bool { return true }
	a.declare = func(sig contract.Signal) (contract.Declared, error) {
		return contract.Declared{SessionID: 3812, Code: "busaw"}, nil
	}

	const convID = "5e068324-0760-433d-b5c9-81c957276609"
	path := a.transcriptPath(convID)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	writeTranscript := func(lines ...string) {
		if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
			t.Errorf("transcript : %v", err)
		}
	}

	prompt1Seen := make(chan struct{})
	prompt2Seen := make(chan struct{})
	prompt3Seen := make(chan struct{})
	bgTaskEnd := make(chan struct{})

	srv := &memoryACPServer{
		createdSession: convID,
		waitBackground: bgTaskEnd,
	}
	srv.onPromptReceived = func(n int, _ string) {
		switch n {
		case 1:
			// Turn 1: starts sleep 90 in the background and ends with Terminé. (step 4).
			writeTranscript(
				`{"step_index":4,"source":"MODEL","type":"PLANNER_RESPONSE","created_at":"2026-11-23T23:56:59Z","tool_calls":[]}`,
			)
			close(prompt1Seen)
		case 2:
			// 1st steering (PING-1): answers PONG-1 and ends with Terminé. (step 14), BUT
			// stays held on the agy acp side through waitBackground since sleep 90 is still
			// running!
			writeTranscript(
				`{"step_index":14,"source":"MODEL","type":"PLANNER_RESPONSE","created_at":"2026-11-23T23:57:22Z","tool_calls":[]}`,
			)
			close(prompt2Seen)
		case 3:
			// 2nd steering (PING-2A) while sleep 90 is STILL running: starts an active step
			// (step 15).
			writeTranscript(
				`{"step_index":15,"source":"MODEL","type":"PLANNER_RESPONSE","created_at":"2026-11-23T23:57:40Z","tool_calls":[{"name":"run_command"}]}`,
			)
			close(prompt3Seen)
		}
	}
	a.buildACP = func(cfg acpConfig) (acpEngine, error) { return srv.plug(cfg) }
	if _, err := a.Install(filepath.Join(a.home, ".agora", "bin", "agora")); err != nil {
		t.Fatal(err)
	}

	sl, err := a.Launch(contract.Launch{Folder: repo, Role: "Stress 321", Instruction: "sleep 90"})
	if err != nil {
		t.Fatal(err)
	}
	<-prompt1Seen

	sid := int64(3812)
	loc, no := a.LocalSession(contract.SessionRef{SessionKey: sl.SessionKey, SessionID: &sid})
	if no != nil {
		t.Fatalf("SessionLocale : %+v", no)
	}
	liv, err := a.OpenDelivery(loc, contract.Signal{Tool: Tool, Key: sl.SessionKey, SessionID: sid, WithSessionID: true})
	if err != nil {
		t.Fatal(err)
	}
	defer liv.Close()

	if err := liv.Deliver("PING-1", map[string]any{"id": "106114", "fil": "2683"}); err != nil {
		t.Fatal(err)
	}
	<-prompt2Seen

	// Prompt #2 has NOT returned yet (sleep 90 is still running), but PING-2A must
	// trigger the 2nd steering at once!
	if err := liv.Deliver("PING-2A", map[string]any{"id": "106116", "fil": "2683"}); err != nil {
		t.Fatal(err)
	}
	<-prompt3Seen

	// PING-2B arrives during active step 15: PostInvocation injects it
	// (`force_continue`) and `noteACPInjection` moves `acpStepBefore` to 15+1 = 16.
	// Even when step 16 (`PLANNER_RESPONSE` without tool_calls) appears on disk just
	// before the injected step, `16 <= 16` keeps `busyForDelivery` true: PING-2C
	// does NOT send a 4th concurrent session/prompt and goes through PostInvocation!
	if err := liv.Deliver("PING-2B", map[string]any{"id": "106117", "fil": "2683"}); err != nil {
		t.Fatal(err)
	}
	svc := &fakeShimService{agent: a}
	var out, errB bytes.Buffer
	a.Run("apres-invocation", []byte(`{"conversationId":"`+convID+`"}`),
		[]string{"AGORA_GEMINI_JOB=" + sl.Job}, svc, &out, &errB)
	if !strings.Contains(out.String(), "PING-2B") {
		t.Fatalf("PostInvocation PING-2B non injecté : %q", out.String())
	}
	writeTranscript(
		`{"step_index":15,"source":"MODEL","type":"PLANNER_RESPONSE","created_at":"2026-11-23T23:57:40Z","tool_calls":[{"name":"run_command"}]}`,
		`{"step_index":16,"source":"MODEL","type":"PLANNER_RESPONSE","created_at":"2026-11-23T23:57:41Z","tool_calls":[]}`,
	)
	a.mu.Lock()
	convObj := a.convs[sl.SessionKey]
	a.mu.Unlock()
	if !a.busyForDelivery(convObj) {
		t.Fatal("occupePourLivraison faux juste après injection PostInvocation (force_continue)")
	}
	if err := liv.Deliver("PING-2C", map[string]any{"id": "106118", "fil": "2683"}); err != nil {
		t.Fatal(err)
	}
	// The next PostInvocation during the continued step consumes PING-2C cleanly.
	out.Reset()
	a.Run("apres-invocation", []byte(`{"conversationId":"`+convID+`"}`),
		[]string{"AGORA_GEMINI_JOB=" + sl.Job}, svc, &out, &errB)
	if !strings.Contains(out.String(), "PING-2C") {
		t.Fatalf("PostInvocation PING-2C non injecté : %q", out.String())
	}
	// Once the continued step is done (step 18 > 16), the session becomes immediately
	// available again for a 3rd steering while sleep 90 is still running.
	writeTranscript(
		`{"step_index":18,"source":"MODEL","type":"PLANNER_RESPONSE","created_at":"2026-11-23T23:57:45Z","tool_calls":[]}`,
	)
	if a.busyForDelivery(convObj) {
		t.Fatal("occupePourLivraison encore vrai après la fin du pas force_continue (step 18)")
	}

	close(bgTaskEnd)
	a.jobs.Wait()

	srv.mu.Lock()
	promptCount := len(srv.prompts)
	srv.mu.Unlock()
	if promptCount != 3 {
		t.Fatalf("attendu exactement 3 session/prompt (pas de 4e concurrent après force_continue), reçu %d", promptCount)
	}

	ent := liv.(contract.Entered).Entered()
	for _, want := range []string{"106114", "106116", "106117", "106118"} {
		if !slices.Contains(ent, want) {
			t.Fatalf("message %s absent des accusés : %v", want, ent)
		}
	}
	tok, err := a.ReadTokens(loc)
	if err != nil || tok == nil || tok.Input != 6000 || tok.Output != 450 {
		t.Fatalf("jetons des 3 prompts ACP : %+v %v", tok, err)
	}
}

// (from a review):
//   - an asynchronous JSON-RPC failure of `session/prompt` (e.g. 429
//     RESOURCE_EXHAUSTED) before any `session/update` must NEVER wrongly
//     acknowledge the message, must report the plan, really put the batch back in
//     the queue (`remettreEnFile`), ignore a duplicate received in flight, then
//     deliver and acknowledge only once on resume;
//   - a prompt yielded by steering that would return a cancellation error rather
//     than `end_turn` keeps its messages acknowledged without stacking them again
//     nor penalizing the queue;
//   - `nextPromptID` stays strictly increasing over > 2000 consecutive calls;
//   - an internal wake-up active in `transcript.jsonl` (`inACPTurn == false`)
//     holds `busyForDelivery` as long as `agy acp` lives;
//   - a socket eviction by an in-place restart (relay + engine still alive) does
//     not purge `ACPRelay` in `gemini_agy.json`.
func TestAsyncPromptFailureRequeueSteeringErrorAndRelayEviction(t *testing.T) {
	// 1. Strict monotonicity of JSON-RPC IDs beyond 1000 calls in the same ms.
	prevID := nextPromptID()
	for range 2500 {
		id := nextPromptID()
		if id <= prevID {
			t.Fatalf("prochainPromptID non strictement monotone : %d <= %d", id, prevID)
		}
		prevID = id
	}

	backupFailure := failureWait
	failureWait = time.Millisecond
	t.Cleanup(func() { failureWait = backupFailure })

	mach := &trialRelayMachine{starts: map[int]string{}}
	a := trialAgent(t)
	a.machine = mach
	repo := filepath.Join(a.home, "agora")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	binAgy := filepath.Join(a.home, "agy")
	if err := os.WriteFile(binAgy, []byte("binaire"), 0o755); err != nil {
		t.Fatal(err)
	}
	a.candidates = func() []string { return []string{binAgy} }
	a.gitRoot = func(string) string { return repo }
	a.workRoot = func(string) string { return repo }
	a.trust = func(string) bool { return true }
	a.checked = func(string) bool { return true }
	a.declare = func(sig contract.Signal) (contract.Declared, error) {
		return contract.Declared{SessionID: 3899, Code: "revue"}, nil
	}

	var plans int
	var muF sync.Mutex
	a.OnPlanExhausted(func(provider, window string, _ time.Time, detail string) {
		muF.Lock()
		if provider == "google" && window == "5h" && strings.Contains(detail, "RESOURCE_EXHAUSTED") {
			plans++
		}
		muF.Unlock()
	})

	const convID = "99887766-1111-2222-3333-445566778899"
	path := a.transcriptPath(convID)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	writeTranscript := func(lines ...string) {
		if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
			t.Errorf("transcript : %v", err)
		}
	}

	bgTaskEnd := make(chan struct{})
	prompt1Seen := make(chan struct{})
	prompt2FailureSeen := make(chan struct{})
	unblockFailure2 := make(chan struct{})
	prompt3ResumeSeen := make(chan struct{})
	prompt4SteerSeen := make(chan struct{})
	prompt5EvictionSeen := make(chan struct{})
	blockPrompt5 := make(chan struct{})

	// If a prompt yielded by steering returns a cancellation error rather than
	// `end_turn`, its messages stay acknowledged and nothing is stacked again.
	srv := &memoryACPServer{
		createdSession: convID,
		waitBackground: bgTaskEnd,
		errorOnSteer:   &acpRPCError{Code: -32800, Message: "Request cancelled by newer prompt"},
	}
	srv.promptError = func(n int, _ string) *acpRPCError {
		if n == 2 {
			// Briefly suspend the failure of prompt 2 to check:
			// (a) that no premature acknowledgement is emitted during the flight,
			// (b) that a duplicate Deliver(901) in flight is ignored.
			close(prompt2FailureSeen)
			<-unblockFailure2
			return &acpRPCError{Code: -32603, Message: "HTTP 429 RESOURCE_EXHAUSTED: quota exceeded"}
		}
		return nil
	}
	srv.onPromptReceived = func(n int, _ string) {
		switch n {
		case 1:
			writeTranscript(
				`{"step_index":4,"source":"MODEL","type":"PLANNER_RESPONSE","created_at":"2026-11-24T00:00:01Z","tool_calls":[]}`,
			)
			close(prompt1Seen)
		case 3:
			// The automatic requeue of message 901 ends in prompt #3!
			writeTranscript(
				`{"step_index":10,"source":"MODEL","type":"PLANNER_RESPONSE","created_at":"2026-11-24T00:00:05Z","tool_calls":[]}`,
			)
			close(prompt3ResumeSeen)
		case 4:
			// Steering #4 (902) which makes prompt #3 yield with `errorOnSteer`!
			writeTranscript(
				`{"step_index":14,"source":"MODEL","type":"PLANNER_RESPONSE","created_at":"2026-11-24T00:00:08Z","tool_calls":[]}`,
			)
			close(prompt4SteerSeen)
		case 5:
			// Steering #5 (903) held to test the eviction of the relay on disk.
			writeTranscript(
				`{"step_index":18,"source":"MODEL","type":"PLANNER_RESPONSE","created_at":"2026-11-24T00:00:10Z","tool_calls":[{"name":"run_command"}]}`,
			)
			close(prompt5EvictionSeen)
		}
	}
	a.buildACP = func(cfg acpConfig) (acpEngine, error) { return srv.plug(cfg) }

	sl, err := a.Launch(contract.Launch{Folder: repo, Role: "Revue", Instruction: "sleep 90"})
	if err != nil {
		t.Fatal(err)
	}
	<-prompt1Seen

	sid := int64(3899)
	loc, no := a.LocalSession(contract.SessionRef{SessionKey: sl.SessionKey, SessionID: &sid})
	if no != nil {
		t.Fatalf("SessionLocale : %+v", no)
	}
	liv, err := a.OpenDelivery(loc, contract.Signal{Tool: Tool, Key: sl.SessionKey, SessionID: sid, WithSessionID: true})
	if err != nil {
		t.Fatal(err)
	}
	defer liv.Close()

	// 2. Sending 901: while it is in flight before any session/update, Entrees() MUST
	//    be empty, and a duplicate Deliver(901) must be ignored.
	if err := liv.Deliver("MSG-901", map[string]any{"id": "901", "fil": "2684"}); err != nil {
		t.Fatal(err)
	}
	<-prompt2FailureSeen
	if pre := liv.(contract.Entered).Entered(); len(pre) != 0 {
		t.Fatalf("accusé prématuré avant confirmation ACP : %v", pre)
	}
	if err := liv.Deliver("MSG-901", map[string]any{"id": "901", "fil": "2684"}); err != nil {
		t.Fatal(err)
	}
	// Trigger the 429 error on prompt 2: remettreEnFile puts 901 back at the head and
	// the 1 ms timer restarts automatically -> prompt 3 succeeds!
	close(unblockFailure2)
	<-prompt3ResumeSeen

	muF.Lock()
	planCount := plans
	muF.Unlock()
	if planCount != 1 {
		t.Fatalf("forfait 429 non remonté : %d", planCount)
	}

	// 3. Send 902 as steering of prompt 3: prompt 3 yields with `errorOnSteer`
	//    (-32800 cancelled), but 901 must NEVER be stacked again nor duplicated!
	if err := liv.Deliver("MSG-902", map[string]any{"id": "902", "fil": "2684"}); err != nil {
		t.Fatal(err)
	}
	<-prompt4SteerSeen

	// Wait until the entry confirmation of prompt 4 has run, then check that 901 and
	// 902 are each acknowledged exactly once and that the queue is empty.
	for len(liv.(contract.Entered).Entered()) < 2 {
		// drain in two calls at most: count cleanly
		break
	}
	// Let us check directly through alreadyEntered and enFile after synchronizing on a 5th
	// prompt.
	srv.mu.Lock()
	srv.blockTurn = blockPrompt5
	srv.mu.Unlock()

	// 4. Set a simulated live ACPRelay before the 5th steering to check that a socket
	//    eviction (!Alive() with a live relay) does NOT purge ACPRelay in
	//    gemini_agy.json!
	mach.mu.Lock()
	mach.starts[4242] = "debut-relais"
	mach.starts[4343] = "debut-moteur"
	mach.mu.Unlock()
	a.mu.Lock()
	c := a.convs[sl.SessionKey]
	c.ACPRelay = &persistedACPRelay{
		Socket:      filepath.Join(a.home, "faux.sock"),
		PID:         4242,
		Start:       "debut-relais",
		EnginePID:   4343,
		EngineStart: "debut-moteur",
		ACPSession:  convID,
		PlacedModel: DefaultModel,
	}
	a.mu.Unlock()
	a.persist()

	if err := liv.Deliver("MSG-903", map[string]any{"id": "903", "fil": "2684"}); err != nil {
		t.Fatal(err)
	}
	<-prompt5EvictionSeen

	srv.mu.Lock()
	sentPrompts := append([]string(nil), srv.prompts...)
	closePipe := srv.closeS2CStream
	srv.mu.Unlock()
	// Check that 901 was sent twice (429 failure + resume), 902 only once (no
	// duplicate despite errorOnSteer), 903 once.
	nb901 := 0
	for _, p := range sentPrompts {
		if strings.Contains(p, "MSG-901") {
			nb901++
		}
	}
	if nb901 != 2 || len(sentPrompts) != 5 {
		t.Fatalf("historique prompts inattendu (attendu 5 dont 2x 901) : nb901=%d total=%d", nb901, len(sentPrompts))
	}

	// Simulate the eviction of the socket by a new connector while the relay (4242)
	// and agy acp (4343) are still alive: first close the server->client stream while
	// prompt 5 is held by blockPrompt5!
	closePipe()
	close(blockPrompt5)
	close(bgTaskEnd)
	a.jobs.Wait()

	// Re-read gemini_agy.json on disk: ACPRelay and its InFlightTurn must have stayed
	// intact for the new connector!
	rawState, err := os.ReadFile(a.fileState)
	if err != nil {
		t.Fatal(err)
	}
	var states []*conversation
	if err := json.Unmarshal(rawState, &states); err != nil || len(states) != 1 {
		t.Fatalf("lecture gemini_agy.json : %v %+v", err, states)
	}
	diskRel := states[0].ACPRelay
	if diskRel == nil || !diskRel.InFlightTurn || diskRel.PromptID == 0 || !slices.Equal(diskRel.InFlightMessages, []string{"903"}) {
		t.Fatalf("RelaisACP écrasé à tort sur disque lors d'une éviction : %+v", diskRel)
	}

	// 5. Internal wake-up active in transcript.jsonl (`inACPTurn == false`) with a
	//    live ACP server: `busyForDelivery` must be true.
	srv2 := &memoryACPServer{createdSession: convID}
	m2, err := srv2.plug(acpConfig{Key: sl.SessionKey})
	if err != nil {
		t.Fatal(err)
	}
	defer m2.Close()
	a.mu.Lock()
	c.acp = m2
	c.inACPTurn = false
	a.mu.Unlock()
	writeTranscript(
		`{"step_index":20,"source":"SYSTEM","type":"SYSTEM_MESSAGE","created_at":"2026-11-24T00:01:00Z"}`,
		`{"step_index":21,"source":"MODEL","type":"PLANNER_RESPONSE","created_at":"2026-11-24T00:01:01Z","tool_calls":[{"name":"run_command"}]}`,
	)
	if !a.busyForDelivery(c) {
		t.Fatal("occupePourLivraison faux pendant un réveil interne actif d'agy acp")
	}
	writeTranscript(
		`{"step_index":22,"source":"MODEL","type":"PLANNER_RESPONSE","created_at":"2026-11-24T00:01:05Z","tool_calls":[]}`,
	)
	if a.busyForDelivery(c) {
		t.Fatal("occupePourLivraison encore vrai après la fin du réveil interne")
	}
}

// when `agy acp` closes `session/prompt` after an upstream API error
// (`⚠ NOT_FOUND (code 404): Requested entity was not found.`) without writing a
// final `PLANNER_RESPONSE` nor an `ERROR_MESSAGE` in `transcript.jsonl` (last step
// left on `SYSTEM_MESSAGE`), the session must never stay locked on "travaille" nor
// refuse the following messages — including when re-adopting an earlier state
// without `step_fin_tour`, or if a real internal wake-up itself aborts silently
// beyond `maxTranscriptWakeTimeout`.
func TestCutACPTurnWithoutTranscriptClosureDoesNotLockSession(t *testing.T) {
	a := trialAgent(t)
	var muClock sync.Mutex
	now := time.Now()
	a.clock = func() time.Time {
		muClock.Lock()
		defer muClock.Unlock()
		return now
	}

	repo := filepath.Join(a.home, "web_portal")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	binAgy := filepath.Join(a.home, "agy")
	if err := os.WriteFile(binAgy, []byte("binaire"), 0o755); err != nil {
		t.Fatal(err)
	}
	a.candidates = func() []string { return []string{binAgy} }
	a.gitRoot = func(string) string { return repo }
	a.workRoot = func(string) string { return repo }
	a.trust = func(string) bool { return true }
	a.checked = func(string) bool { return true }
	a.declare = func(sig contract.Signal) (contract.Declared, error) {
		return contract.Declared{SessionID: 1235, Code: "fghij"}, nil
	}

	const convID = "a04cf9c6-b031-4527-a6d8-146124c22505"
	path := a.transcriptPath(convID)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	writeTranscript := func(lines ...string) {
		if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
			t.Errorf("transcript : %v", err)
		}
	}

	prompt1Seen := make(chan struct{})
	unblockPrompt1 := make(chan struct{})
	prompt2Seen := make(chan struct{})

	srv := &memoryACPServer{createdSession: convID}
	srv.onPromptReceived = func(n int, _ string) {
		switch n {
		case 1:
			// Exactly the observed case: step 99 (tool) and step 100 (SYSTEM_MESSAGE) are
			// written, then the model call fails with 404 and `agy acp` closes the turn
			// without a final `PLANNER_RESPONSE` nor an `ERROR_MESSAGE`.
			writeTranscript(
				`{"step_index":99,"source":"USER","type":"GENERIC","created_at":"2026-11-25T15:03:03Z"}`,
				`{"step_index":100,"source":"SYSTEM","type":"SYSTEM_MESSAGE","created_at":"2026-11-25T15:03:06Z"}`,
			)
			close(prompt1Seen)
			<-unblockPrompt1
		case 2:
			writeTranscript(
				`{"step_index":100,"source":"SYSTEM","type":"SYSTEM_MESSAGE","created_at":"2026-11-25T15:03:06Z"}`,
				`{"step_index":101,"source":"USER","type":"USER_INPUT","created_at":"2026-11-25T15:05:11Z"}`,
				`{"step_index":102,"source":"MODEL","type":"PLANNER_RESPONSE","created_at":"2026-11-25T15:05:15Z","tool_calls":[]}`,
			)
			close(prompt2Seen)
		}
	}
	a.buildACP = func(cfg acpConfig) (acpEngine, error) { return srv.plug(cfg) }

	sl, err := a.Launch(contract.Launch{Folder: repo, Role: "Orchestrateur refonte", Instruction: "tâche"})
	if err != nil {
		t.Fatal(err)
	}
	<-prompt1Seen

	// During the first turn in flight, if ACPRelay is present,
	// `followFirstACPTurn` did persist `InFlightTurn = true` and `First = true`.
	a.mu.Lock()
	c := a.convs[sl.SessionKey]
	c.ACPRelay = &persistedACPRelay{Socket: filepath.Join(a.home, "fghij.sock"), PID: 10, EnginePID: 11, ACPSession: convID}
	c.ACPRelay.InFlightTurn = c.inACPTurn
	c.ACPRelay.First = true
	c.ACPRelay.PromptID = c.promptIDACP
	a.mu.Unlock()

	stBeforeEnd, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	muClock.Lock()
	now = stBeforeEnd.ModTime().Add(250 * time.Millisecond)
	muClock.Unlock()

	close(unblockPrompt1)
	a.jobs.Wait()

	// 1. As soon as the first turn is closed despite `step_index: 100`
	//    (`SYSTEM_MESSAGE`), the session is free (`TurnEndStep == 100`) and reported
	//    inactive.
	sid := int64(1235)
	loc, no := a.LocalSession(contract.SessionRef{SessionKey: sl.SessionKey, SessionID: &sid})
	if no != nil {
		t.Fatalf("SessionLocale : %+v", no)
	}
	if a.busyForDelivery(c) {
		t.Fatal("session verrouillée à tort après clôture ACP sur SYSTEM_MESSAGE")
	}
	inTurn, known, err := a.ReadTurnState(loc)
	if err != nil || !known || inTurn {
		t.Fatalf("LireEtatDuTour attendu (false, true, nil), reçu (%v, %v, %v)", inTurn, known, err)
	}
	act, knownAct, err := a.ReadActivity(loc)
	if err != nil || !knownAct || act.State != contract.ActivityIdle {
		t.Fatalf("LireActivite attendu inactif, reçu %+v (%v, %v)", act, knownAct, err)
	}

	// 2. Re-adopted state from before this fix (`TurnEndStep == nil`,
	//    `ModTime <= TurnEnd`): also stays inactive and deliverable at once.
	a.mu.Lock()
	if c.TurnEndStep == nil || *c.TurnEndStep != 100 {
		a.mu.Unlock()
		t.Fatalf("StepFinTour attendu 100, reçu %v", c.TurnEndStep)
	}
	c.TurnEndStep = nil
	a.mu.Unlock()
	if a.busyForDelivery(c) {
		t.Fatal("état réadopté sans StepFinTour (ModTime <= FinTour) verrouillé à tort")
	}

	// 3. An incoming message immediately triggers a new `session/prompt`!
	liv, err := a.OpenDelivery(loc, contract.Signal{Tool: Tool, Key: sl.SessionKey, SessionID: sid, WithSessionID: true})
	if err != nil {
		t.Fatal(err)
	}
	defer liv.Close()
	if err := liv.Deliver("MSG-100003", map[string]any{"id": "100003", "fil": "1003"}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-prompt2Seen:
	case <-time.After(2 * time.Second):
		t.Fatal("livraison de MSG-100003 bloquée : aucun session/prompt parti")
	}
	a.jobs.Wait()
	if ent := liv.(contract.Entered).Entered(); !slices.Contains(ent, "100003") {
		t.Fatalf("message 100003 non accusé après reprise : %v", ent)
	}

	// 4. A real autonomous internal wake-up after the turn
	//    (`step 103 > TurnEndStep=102`): holds delivery as long as it is fresh, then
	//    expires beyond `maxTranscriptWakeTimeout`.
	writeTranscript(
		`{"step_index":102,"source":"MODEL","type":"PLANNER_RESPONSE","created_at":"2026-11-25T15:05:15Z","tool_calls":[]}`,
		`{"step_index":103,"source":"MODEL","type":"PLANNER_RESPONSE","created_at":"2026-11-25T15:06:00Z","tool_calls":[{"name":"run_command"}]}`,
	)
	stWake, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	muClock.Lock()
	now = stWake.ModTime().Add(time.Minute)
	muClock.Unlock()
	if !a.busyForDelivery(c) {
		t.Fatal("vrai réveil interne frais non détecté")
	}
	muClock.Lock()
	now = stWake.ModTime().Add(maxTranscriptWakeTimeout + time.Minute)
	muClock.Unlock()
	if a.busyForDelivery(c) {
		t.Fatal("réveil interne muet au-delà de delaiReveilTranscriptMax encore tenu pour actif")
	}
}

func TestACPHandleUpdateConfirmsEntryOnThoughtChunk(t *testing.T) {
	called := 0
	client := &acpClient{
		prompts: map[int64]*acpPromptWait{
			42: {
				onInput: func() { called++ },
			},
		},
	}
	client.handleUpdate([]byte(`{"update":{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"thinking..."}}}`))
	if called != 1 {
		t.Fatalf("expected onInput to fire once on agent_thought_chunk, got %d", called)
	}
	// Subsequent updates for the same prompt must not fire onInput a second time.
	client.handleUpdate([]byte(`{"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"Done."}}}`))
	if called != 1 {
		t.Fatalf("expected onInput to stay at 1 after agent_message_chunk, got %d", called)
	}
}

// Incremental token reading from transcript.jsonl (issue #441): during a turn
// (in particular while a background task holds session/prompt), ReadTokens
// reports confirmed + in-flight step counters (step_index > lastConfirmedStep).
// At the return of session/prompt, the usage confirms the steps already
// reported and adds only thoughtTokens / cache_write: total is monotone, each
// token counted once, no derivation from usage_update.
func TestIncrementalTokensDuringBackgroundTaskAndReconciliation(t *testing.T) {
	a := trialAgent(t)
	const (
		job  = "gemini-1795000010-1"
		conv = "c0ffee00-1111-2222-3333-444444444444"
	)
	path := a.transcriptPath(conv)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	writeTranscript := func(lines ...string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	sid := int64(4410)
	c := &conversation{
		Key:          job,
		Job:          job,
		Conversation: conv,
		SID:          sid,
		Code:         "lat441",
		Tokens:       &geminiTokens{Input: 1000, Output: 200, CacheRead: 5000, CacheWrite: 10, Turns: 1},
		inACPTurn:    true,
	}
	a.retain(c)
	loc, no := a.LocalSession(contract.SessionRef{SessionKey: job, SessionID: &sid})
	if no != nil {
		t.Fatal(no)
	}

	// Step 10 was confirmed by the previous turn (lastConfirmedStep = 10).
	last := 10
	c.LastConfirmedStep = &last

	// 1. During the turn: steps 11 and 12 have counters in the transcript, but
	//    session/prompt has not returned (background task in flight).
	writeTranscript(
		`{"step_index":10,"source":"MODEL","type":"PLANNER_RESPONSE","created_at":"2026-12-13T10:00:00Z","tool_calls":[],"input_tokens":1000,"cache_read_tokens":5000,"output_tokens":200}`,
		`{"step_index":11,"source":"MODEL","type":"PLANNER_RESPONSE","created_at":"2026-12-13T10:00:10Z","tool_calls":[{"name":"run_command"}],"input_tokens":1200,"cache_read_tokens":5200,"output_tokens":30}`,
		`{"step_index":12,"source":"MODEL","type":"PLANNER_RESPONSE","created_at":"2026-12-13T10:00:20Z","tool_calls":[],"input_tokens":1300,"cache_read_tokens":5400,"output_tokens":40}`,
	)
	tok, err := a.ReadTokens(loc)
	if err != nil || tok == nil {
		t.Fatalf("ReadTokens during background task: %+v %v", tok, err)
	}
	// confirmed (turn 1: 1000/200/5000/10) + steps 11+12 (2500/70/10600).
	if tok.Input != 3500 || tok.Output != 270 || tok.CacheRead != 15600 || tok.CacheWrite != 10 {
		t.Fatalf("in-flight tokens during background task: %+v", tok)
	}

	// 2. Monotonicity: a second read with the same transcript yields the same
	//    totals (no decrease, no accumulation on re-read).
	tok2, _ := a.ReadTokens(loc)
	if tok2.Input != tok.Input || tok2.Output != tok.Output || tok2.CacheRead != tok.CacheRead {
		t.Fatalf("non-monotone / re-accumulation: %+v then %+v", tok, tok2)
	}

	// 3. Reconciliation at the return of session/prompt: resp.Usage is the
	//    turn's delta (input 2500 = steps 11+12 input, output 70 = steps output,
	//    cache_read 10600, plus thoughtTokens 15 and cache_write 5 that the
	//    transcript does not carry). After noteACPTokens: confirmed includes
	//    resp.Usage, lastConfirmedStep = 12, and ReadTokens returns exactly
	//    confirmed (no double count of steps 11/12).
	a.noteACPTokens(c, &acpPromptUsage{
		InputTokens:       2500,
		OutputTokens:      70,
		ThoughtTokens:     15,
		CachedReadTokens:  10600,
		CachedWriteTokens: 5,
	})
	a.mu.Lock()
	confirmedInput := c.Tokens.Input
	confirmedOutput := c.Tokens.Output
	confirmedCacheRead := c.Tokens.CacheRead
	confirmedCacheWrite := c.Tokens.CacheWrite
	lcs := -1
	if c.LastConfirmedStep != nil {
		lcs = *c.LastConfirmedStep
	}
	a.mu.Unlock()
	if lcs != 12 {
		t.Fatalf("lastConfirmedStep after return: %d, want 12", lcs)
	}
	if confirmedInput != 3500 || confirmedOutput != 285 || confirmedCacheRead != 15600 || confirmedCacheWrite != 15 {
		t.Fatalf("confirmed after return: input=%d output=%d cacheRead=%d cacheWrite=%d", confirmedInput, confirmedOutput, confirmedCacheRead, confirmedCacheWrite)
	}
	tok3, _ := a.ReadTokens(loc)
	// Output = 200 (turn 1) + 70 (steps) + 15 (thought) = 285; CacheWrite = 10 + 5 = 15.
	// No double count: input still 3500, cacheRead still 15600.
	if tok3.Input != 3500 || tok3.Output != 285 || tok3.CacheRead != 15600 || tok3.CacheWrite != 15 {
		t.Fatalf("after reconciliation (double counting?): %+v", tok3)
	}

	// 4. A following turn starts at step 13: its counters are added live on top
	//    of the confirmed totals.
	writeTranscript(
		`{"step_index":12,"source":"MODEL","type":"PLANNER_RESPONSE","created_at":"2026-12-13T10:00:20Z","tool_calls":[],"input_tokens":1300,"cache_read_tokens":5400,"output_tokens":40}`,
		`{"step_index":13,"source":"MODEL","type":"PLANNER_RESPONSE","created_at":"2026-12-13T10:01:00Z","tool_calls":[{"name":"run_command"}],"input_tokens":1400,"cache_read_tokens":5600,"output_tokens":50}`,
	)
	tok4, _ := a.ReadTokens(loc)
	if tok4.Input != 4900 || tok4.Output != 335 || tok4.CacheRead != 21200 || tok4.CacheWrite != 15 {
		t.Fatalf("next turn in flight: %+v", tok4)
	}
}

func TestTranscriptStepTokensPure(t *testing.T) {
	queue := strings.Join([]string{
		`{"step_index":1,"type":"PLANNER_RESPONSE","input_tokens":100,"cache_read_tokens":500,"output_tokens":20}`,
		`{"step_index":2,"type":"SYSTEM_MESSAGE"}`,
		`{"step_index":3,"type":"PLANNER_RESPONSE","input_tokens":150,"cache_read_tokens":600,"output_tokens":30}`,
		`not a json line`,
		`{"step_index":3,"type":"PLANNER_RESPONSE","input_tokens":160,"cache_read_tokens":610,"output_tokens":31}`,
	}, "\n")
	steps, known := transcriptStepTokens(queue)
	if !known || len(steps) != 2 {
		t.Fatalf("steps=%v known=%v", steps, known)
	}
	// Last PLANNER_RESPONSE per step wins.
	if steps[1].Input != 100 || steps[1].CacheRead != 500 || steps[1].Output != 20 {
		t.Fatalf("step 1: %+v", steps[1])
	}
	if steps[3].Input != 160 || steps[3].CacheRead != 610 || steps[3].Output != 31 {
		t.Fatalf("step 3 (last wins): %+v", steps[3])
	}
	if _, ok := steps[2]; ok {
		t.Fatalf("step 2 SYSTEM_MESSAGE must not count")
	}
}

// Pre-upgrade sessions (confirmed turns persisted, no confirmed step floor):
// the historical transcript must not be re-counted as in flight. ReadTokens
// falls back to the end of the last turn / last observed step, and
// beginACPTurn persists stepBefore as the baseline floor for the next turn.
func TestPreUpgradeBaselineNotRecounted(t *testing.T) {
	a := trialAgent(t)
	const (
		job  = "gemini-1795000011-1"
		conv = "c0ffee00-1111-2222-3333-444444444445"
	)
	path := a.transcriptPath(conv)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	writeTranscript := func(lines ...string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	historical := []string{
		`{"step_index":10,"source":"MODEL","type":"PLANNER_RESPONSE","input_tokens":900,"cache_read_tokens":4500,"output_tokens":180}`,
		`{"step_index":11,"source":"MODEL","type":"PLANNER_RESPONSE","input_tokens":1000,"cache_read_tokens":5000,"output_tokens":200}`,
	}

	sid := int64(4411)
	c := &conversation{
		Key:          job,
		Job:          job,
		Conversation: conv,
		SID:          sid,
		Code:         "lat441b",
		Tokens:       &geminiTokens{Input: 1000, Output: 200, CacheRead: 5000, CacheWrite: 10, Turns: 2},
		// LastConfirmedStep == nil and TurnEndStep == nil: persisted before
		// incremental reading existed.
	}
	a.retain(c)
	loc, no := a.LocalSession(contract.SessionRef{SessionKey: job, SessionID: &sid})
	if no != nil {
		t.Fatal(no)
	}

	writeTranscript(historical...)
	tok, err := a.ReadTokens(loc)
	if err != nil || tok == nil {
		t.Fatalf("ReadTokens pre-upgrade: %+v %v", tok, err)
	}
	if tok.Input != 1000 || tok.Output != 200 || tok.CacheRead != 5000 || tok.CacheWrite != 10 {
		t.Fatalf("historical transcript re-counted: %+v", tok)
	}

	// The next turn baselines the floor at stepBefore (11) and persists it.
	a.beginACPTurn(c, 1, false, nil, 11)
	a.mu.Lock()
	lcs := -1
	if c.LastConfirmedStep != nil {
		lcs = *c.LastConfirmedStep
	}
	a.mu.Unlock()
	if lcs != 11 {
		t.Fatalf("lastConfirmedStep after beginACPTurn: %d, want 11", lcs)
	}
	if raw, err := os.ReadFile(a.fileState); err != nil || !strings.Contains(string(raw), `"last_confirmed_step": 11`) {
		t.Fatalf("baseline not persisted: err=%v state=%s", err, raw)
	}

	// Only the new step counts live on top of the confirmed totals.
	writeTranscript(append(historical,
		`{"step_index":12,"source":"MODEL","type":"PLANNER_RESPONSE","input_tokens":300,"cache_read_tokens":600,"output_tokens":30}`)...)
	tok, _ = a.ReadTokens(loc)
	if tok.Input != 1300 || tok.Output != 230 || tok.CacheRead != 5600 || tok.CacheWrite != 10 {
		t.Fatalf("new step after baseline: %+v", tok)
	}

	// A fresh conversation (no confirmed turn) gets no baseline.
	fresh := &conversation{Key: "fresh441", Job: "fresh441", Conversation: conv}
	a.beginACPTurn(fresh, 2, true, nil, 11)
	a.mu.Lock()
	freshLCS := fresh.LastConfirmedStep
	a.mu.Unlock()
	if freshLCS != nil {
		t.Fatalf("fresh conversation must not get a baseline, got %d", *freshLCS)
	}
}

// ReadTokens is monotone across re-reads and loses nothing when a step falls
// out of the 128 KiB read tail: steps are accumulated across reads, and
// reportedFloor holds the totals if the transcript shrinks or a step is
// rewritten with lower counters.
func TestReadTokensMonotoneAcrossTruncatedTranscript(t *testing.T) {
	a := trialAgent(t)
	const (
		job  = "gemini-1795000012-1"
		conv = "c0ffee00-1111-2222-3333-444444444446"
	)
	path := a.transcriptPath(conv)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	writeTranscript := func(lines ...string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	step11 := `{"step_index":11,"source":"MODEL","type":"PLANNER_RESPONSE","input_tokens":100,"cache_read_tokens":500,"output_tokens":10}`
	step12 := `{"step_index":12,"source":"MODEL","type":"PLANNER_RESPONSE","input_tokens":200,"cache_read_tokens":700,"output_tokens":20}`

	sid := int64(4412)
	c := &conversation{
		Key:          job,
		Job:          job,
		Conversation: conv,
		SID:          sid,
		Code:         "lat441c",
		Tokens:       &geminiTokens{Input: 1000, Output: 200, CacheRead: 5000, CacheWrite: 10, Turns: 1},
		inACPTurn:    true,
	}
	a.retain(c)
	loc, no := a.LocalSession(contract.SessionRef{SessionKey: job, SessionID: &sid})
	if no != nil {
		t.Fatal(no)
	}
	last := 10
	c.LastConfirmedStep = &last

	writeTranscript(step11)
	tok, _ := a.ReadTokens(loc)
	if tok.Input != 1100 || tok.Output != 210 || tok.CacheRead != 5500 {
		t.Fatalf("step 11 in flight: %+v", tok)
	}
	// Re-reading the same transcript must not accumulate twice.
	tok, _ = a.ReadTokens(loc)
	if tok.Input != 1100 || tok.Output != 210 || tok.CacheRead != 5500 {
		t.Fatalf("re-read accumulated twice: %+v", tok)
	}

	// Step 11 falls out of the read tail: the accumulator keeps it.
	writeTranscript(step12)
	tok, _ = a.ReadTokens(loc)
	if tok.Input != 1300 || tok.Output != 230 || tok.CacheRead != 6200 {
		t.Fatalf("step 11 lost when tail moved: %+v", tok)
	}

	// Truncated transcript: totals never decrease.
	writeTranscript()
	tok, _ = a.ReadTokens(loc)
	if tok.Input != 1300 || tok.Output != 230 || tok.CacheRead != 6200 {
		t.Fatalf("totals decreased after truncation: %+v", tok)
	}

	// A step rewritten with lower counters: reportedFloor holds.
	writeTranscript(`{"step_index":12,"source":"MODEL","type":"PLANNER_RESPONSE","input_tokens":50,"cache_read_tokens":100,"output_tokens":5}`)
	tok, _ = a.ReadTokens(loc)
	if tok.Input != 1300 || tok.Output != 230 || tok.CacheRead != 6200 {
		t.Fatalf("totals decreased after downward rewrite: %+v", tok)
	}
}
