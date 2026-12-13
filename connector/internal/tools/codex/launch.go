package codex

// Spawning and ending sessions through the shared daemon (no screen needed):
//
//   - thread/start {cwd, model?, reasoningEffort?} creates the thread and
//     returns its id, which is the session key (the same id the SessionStart
//     hook reports); the reasoning effort is the thread's default, served by
//     every turn;
//   - turn/start {threadId, input, model?, effort?} runs the first turn with
//     the brief (the model and effort asked at spawn are also kept in the
//     launch record, to repeat them on the following turns, daemon.go);
//   - thread/archive {threadId} ends the session.
//
// The daemon passes its own environment on to its hooks, so nothing about the
// spawn can travel as an environment variable. The role, the repository and the
// spawn action are written to a small file next to the thread's mailbox before
// the first turn starts; the SessionStart hook reads it to declare the session
// (launch.json). For the same reason, a daemon the connector starts receives an
// environment without what belongs to a session (daemonEnv). Nothing here logs
// in, changes `config.toml`, or passes a configuration override: telemetry,
// updates and memories stay as the machine owner set them.

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
)

// The methods spawning and ending a session depend on.
const (
	ThreadStartMethod   = "thread/start"
	TurnStartMethod     = "turn/start"
	ThreadArchiveMethod = "thread/archive"
)

const launchTimeout = 30 * time.Second

// How long readyDaemon gives the daemon to be joined, and the rhythm of its looks.
const (
	joinWait  = 15 * time.Second
	pollEvery = 200 * time.Millisecond
)

var effortRe = regexp.MustCompile(`^[a-z]{2,10}$`)

// authRefusedRe: the daemon's answer when the login it runs with is not
// accepted — the status (401), alone or with its reason, or the word.
var authRefusedRe = regexp.MustCompile(`(?i)\b401\b|\bunauthorized\b`)

// authRefused: the daemon's answer says it does not accept the login it runs with.
func authRefused(rpc *RPCError) bool { return authRefusedRe.MatchString(rpc.Message) }

// launchRecord: what the SessionStart hook needs to declare a spawned session,
// and what a following turn repeats (Model, Effort: models.go, daemon.go).
type launchRecord struct {
	Role       string `json:"role,omitempty"`
	Repository string `json:"repository,omitempty"`
	Action     int64  `json:"action,omitempty"`
	Folder     string `json:"folder,omitempty"`
	Model      string `json:"model,omitempty"`
	Effort     string `json:"effort,omitempty"`
}

func launchFile(root, thread string) string {
	return filepath.Join(mailboxOf(root, thread), "launch.json")
}

func writeLaunchRecord(root, thread string, r launchRecord) error {
	b := mailboxOf(root, thread)
	if err := os.MkdirAll(b, 0o700); err != nil {
		return err
	}
	body, err := json.Marshal(r)
	if err != nil {
		return err
	}
	tmp := launchFile(root, thread) + ".tmp"
	if err := os.WriteFile(tmp, body, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, launchFile(root, thread))
}

// readLaunchRecord: the record of a spawned thread; ok is false for a thread
// this connector did not spawn.
func readLaunchRecord(root, thread string) (launchRecord, bool) {
	var r launchRecord
	raw, err := os.ReadFile(launchFile(root, thread))
	if err != nil || json.Unmarshal(raw, &r) != nil {
		return launchRecord{}, false
	}
	return r, true
}

// LaunchCondition: contract.Launches.
func (c *Codex) LaunchCondition(inst *contract.Installation) string {
	if inst == nil || inst.Binary == "" {
		return "codex not found on this machine"
	}
	return ""
}

// TerminateCondition: contract.Terminates.
func (c *Codex) TerminateCondition(inst *contract.Installation) string {
	return c.LaunchCondition(inst)
}

// readyDaemon: the daemon, once joined. On a machine nobody logs in to, nobody
// started it: when its socket is missing, the connector starts it
// (`codex app-server daemon start`, idempotent, detached from the connector so
// it outlives a restart of it), then waits for the socket.
func (c *Codex) readyDaemon() (*Daemon, error) {
	d := c.Daemon()
	started := false
	deadline := c.now().Add(joinWait)
	for {
		ready, _, reason := d.State()
		if ready {
			return d, nil
		}
		there := socketExists(d.socket)
		if !started && !there {
			started = true
			if err := c.ensureDaemon(); err != nil {
				return nil, contract.NewRefusal("Codex daemon not running and not startable: %v", err)
			}
			// A cold start is slow (the managed daemon is unpacked first): the delay to
			// be joined runs from the return of `daemon start`, not from the arrival here.
			deadline = c.now().Add(joinWait)
			there = socketExists(d.socket)
		}
		// The client retries on its own rhythm, up to maxWait apart after a long absence:
		// someone is waiting and the socket is there, it tries again at once.
		if there {
			d.Wake()
		}
		if c.now().After(deadline) {
			if reason == "" {
				reason = "not connected"
			}
			return nil, contract.NewRefusal("Codex daemon unreachable (%s)", reason)
		}
		c.pause(pollEvery)
	}
}

// discardedEnv: what must not reach the daemon from the connector's
// environment. The daemon hands its environment to the hooks and commands of
// every session it carries: an Agora identity, a role, a repository, a pause,
// or the identity variable of a tool would then be in all of them. The rest
// goes as it is (the proxy, the locale, the variables that lead the `agora`
// command of the sessions to this connector).
var discardedEnv = []string{"CLAUDECODE", "CLAUDE_CODE_", "CLAUDE_ENV_FILE", "AGORA_SESSION_", "AGORA_OFF",
	"AGORA_REPO", "AGORA_ROLE", "ZCODE_SESSION_ID", "ZCODE_PROJECT_DIR", ThreadVariable}

// daemonEnv: the environment `codex app-server daemon start` runs with — the
// connector's without what belongs to a session, and CODEX_HOME forced to
// `home`: one value, whatever the connector inherited.
func daemonEnv(base []string, home string) []string {
	return machine.LaunchEnv(base, discardedEnv, nil, "", [2]string{"CODEX_HOME", home})
}

// ensureDaemon: starts the daemon through the CLI.
func (c *Codex) ensureDaemon() error {
	if c.startDaemon != nil {
		return c.startDaemon()
	}
	bin := c.Binary()
	if bin == "" {
		return errors.New("codex not found")
	}
	cmd, end := machine.CommandWithTimeout(30*time.Second, bin, "app-server", "daemon", "start")
	defer end()
	cmd.Env = daemonEnv(os.Environ(), c.home)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("`codex app-server daemon start`: %v (%s)", err, contract.Truncate(strings.TrimSpace(string(out)), 200))
	}
	c.say("Codex daemon started by connector")
	return nil
}

// Launch: contract.Launches.
func (c *Codex) Launch(l contract.Launch) (*contract.LaunchedSession, error) {
	if c.Binary() == "" {
		return nil, contract.NewRefusal("codex not found on this machine")
	}
	folder := machine.Expand(strings.TrimSpace(l.Folder))
	if folder == "" || !filepath.IsAbs(folder) {
		return nil, contract.NewRefusal("spawn folder must be an absolute path")
	}
	if st, err := os.Stat(folder); err != nil || !st.IsDir() {
		return nil, contract.NewRefusal("spawn folder not found: %s", folder)
	}
	if err := c.checkedRepo(folder); err != nil {
		return nil, err
	}
	if strings.TrimSpace(l.Instruction) == "" {
		return nil, contract.NewRefusal("no instruction to start the Codex session with")
	}
	d, err := c.readyDaemon()
	if err != nil {
		return nil, err
	}
	// Nobody sits at the screen to approve: never ask. The sandbox is set on
	// the first turn (and holds for the next ones), see sandboxPolicy.
	start := map[string]any{"cwd": folder, "approvalPolicy": "never"}
	model := strings.TrimSpace(l.Model)
	if model != "" {
		start["model"] = model
	}
	effort := ""
	if e := strings.ToLower(strings.TrimSpace(l.Reasoning)); e != "" && effortRe.MatchString(e) {
		effort = e
		// The thread's default effort: every turn of the thread serves it,
		// the queued ones included (the first turn repeats it below).
		start["reasoningEffort"] = e
	}
	raw, err := d.Do(ThreadStartMethod, start, launchTimeout)
	if err != nil {
		return nil, c.spawnRefused(ThreadStartMethod, err)
	}
	var started struct {
		Thread struct {
			ID string `json:"id"`
		} `json:"thread"`
	}
	if json.Unmarshal(raw, &started) != nil || !ThreadRe.MatchString(started.Thread.ID) {
		return nil, contract.NewFailure("%s: no readable thread id in the daemon's answer", ThreadStartMethod)
	}
	thread := started.Thread.ID
	if err := writeLaunchRecord(c.mailboxes, thread, launchRecord{
		Role: l.Role, Repository: strings.TrimSpace(l.Repository), Action: l.Action, Folder: folder,
		Model: model, Effort: effort,
	}); err != nil {
		c.archiveQuietly(d, thread)
		return nil, contract.NewFailure("spawn record not written, Codex session not started: %v", err)
	}
	turn := map[string]any{"threadId": thread, "input": inputText(l.Instruction), "approvalPolicy": "never",
		"sandboxPolicy": sandboxPolicy(folder, l.Permission)}
	if model != "" {
		turn["model"] = model
	}
	if effort != "" {
		turn["effort"] = effort
	}
	c.firstTurns.Store(thread, true)
	if _, err := d.Do(TurnStartMethod, turn, launchTimeout); err != nil {
		c.archiveQuietly(d, thread)
		return nil, c.spawnRefused(TurnStartMethod, err)
	}
	c.say(fmt.Sprintf("spawn: thread %s… started in %s", contract.Prefix(thread, 8), folder))
	return &contract.LaunchedSession{Job: thread, Name: l.Name, Via: "codex app-server (thread/start + turn/start)", SessionKey: thread}, nil
}

// sandboxPolicy: writing in the workspace WITH network access. Codex's default
// workspace-write sandbox cuts the network, and the `agora` command reaches the
// connector and the server over the local network: without it the agent could
// neither read nor write in its thread. A spawn that asked to bypass
// permissions gets no sandbox at all.
func sandboxPolicy(folder, permission string) map[string]any {
	if p := strings.ToLower(permission); strings.Contains(p, "bypass") || strings.Contains(p, "full") {
		return map[string]any{"type": "dangerFullAccess"}
	}
	return map[string]any{"type": "workspaceWrite", "networkAccess": true, "writableRoots": []string{folder}}
}

// launchError: an RPC refusal is the daemon saying no (a refusal, with its
// reason); anything else is a failure to reach it. A refused login is the
// exception: the refusal names what the machine owner has to do, and never
// repeats the daemon's text (spawnRefused keeps it in the machine log). The
// connector restarts nothing itself: the daemon carries the other sessions.
func launchError(method string, err error) error {
	var rpc *RPCError
	if errors.As(err, &rpc) {
		if authRefused(rpc) {
			return contract.NewRefusal("Codex refused %s: 401 Unauthorized. A daemon started before `codex login` "+
				"keeps this answer until it is restarted. For the machine owner: `codex login`, then "+
				"`codex app-server daemon restart` — the restart interrupts the Codex sessions the daemon "+
				"carries, so the connector does not do it on its own", method)
		}
		return contract.NewRefusal("Codex refused %s: %s", method, rpc.Message)
	}
	return contract.NewFailure("%s: %v", method, err)
}

// spawnRefused: the error of a spawn request the daemon refused, as
// launchError gives it to Agora. The text of a refused login goes to the
// machine log alone: an authentication failure may quote account details.
func (c *Codex) spawnRefused(method string, err error) error {
	var rpc *RPCError
	if errors.As(err, &rpc) && authRefused(rpc) {
		c.say("spawn refused, login not accepted (" + method + "): " + contract.Truncate(rpc.Message, 300))
	}
	return launchError(method, err)
}

func (c *Codex) archiveQuietly(d *Daemon, thread string) {
	_, _ = d.Do(ThreadArchiveMethod, map[string]any{"threadId": thread}, requestTimeout)
}

// Terminate: contract.Terminates — archives the thread. Idempotent for a
// thread the daemon no longer knows.
func (c *Codex) Terminate(launched map[string]any) (string, error) {
	thread, _ := launched["session_key"].(string)
	if thread == "" {
		thread, _ = launched["job"].(string)
	}
	thread = strings.TrimSpace(thread)
	if !ThreadRe.MatchString(thread) {
		return "", contract.NewRefusal("no readable Codex thread to end")
	}
	d, err := c.readyDaemon()
	if err != nil {
		return "", err
	}
	if _, err := d.Do(ThreadArchiveMethod, map[string]any{"threadId": thread}, launchTimeout); err != nil {
		var rpc *RPCError
		if errors.As(err, &rpc) {
			msg := strings.ToLower(rpc.Message)
			if strings.Contains(msg, "not found") || strings.Contains(msg, "no rollout") || strings.Contains(msg, "archived") {
				return "Codex thread " + contract.Prefix(thread, 8) + "… already archived or unknown, nothing to end", nil
			}
			return "", contract.NewRefusal("Codex refused %s: %s", ThreadArchiveMethod, rpc.Message)
		}
		return "", contract.NewFailure("%s: %v", ThreadArchiveMethod, err)
	}
	_ = markEnd(c.mailboxes, thread)
	return "Codex thread " + contract.Prefix(thread, 8) + "… archived", nil
}

var _ contract.Launches = (*Codex)(nil)
var _ contract.Terminates = (*Codex)(nil)

func socketExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
