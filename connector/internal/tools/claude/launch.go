// Spawning, ending and listing sessions.
package claude

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
	"agora/connector/internal/pyjson"
)

// LaunchModeFor: contract.LaunchMode — `--permission-mode` as is
// (LaunchCommand); "" for a mode the spawn refuses.
func (*Claude) LaunchModeFor(permission string) string {
	for _, p := range Permissions {
		if p == permission {
			return p
		}
	}
	return ""
}

// LaunchCommand follows `commande_lancement` (pure): the first message is
// the last argument, never an option.
func LaunchCommand(binary string, d contract.Launch) ([]string, error) {
	known := false
	for _, p := range Permissions {
		if p == d.Permission {
			known = true
		}
	}
	if !known {
		return nil, contract.NewRefusal("unknown permission mode: %s", d.Permission)
	}
	if d.Name == "" {
		return nil, contract.NewRefusal("empty session name")
	}
	cmd := []string{binary, "--bg", "--permission-mode", d.Permission, "-n", d.Name}
	if d.RemoteControl {
		cmd = append(cmd, "--remote-control", d.Name)
	}
	// The model requested at spawn (alias or full identifier, both accepted by
	// claude --model — the catalog only returns full identifiers, the only ones
	// visible to the measurement).
	if d.Model != "" {
		cmd = append(cmd, "--model", d.Model)
	}
	// The requested effort level (`odea lancer --effort`, or the former session's
	// for a handoff), validated by Odea.
	if d.Reasoning != "" {
		cmd = append(cmd, "--effort", d.Reasoning)
	}
	iso := d.Isolation
	if iso != "worktree" {
		iso = "aucune" // the default of a spawn: on the repository
	}
	cmd = append(cmd, IsolationSettings(iso)...)
	cmd = append(cmd, d.Args...)
	if d.Instruction == "" || strings.HasPrefix(d.Instruction, "-") {
		return nil, contract.NewRefusal("instruction empty or starts with a hyphen")
	}
	return append(cmd, d.Instruction), nil
}

// settingsWithoutIsolation: Claude Code gives background sessions the "Background
// Session" prompt and refuses them any write into the main tree until they have
// entered a worktree. `worktree.bgIsolation: none` removes it: the session works
// on the repository. Measured (CLI 2.1.319): passed as `--settings` to
// `claude --bg`, it applies to the session served by the daemon; without it,
// "Error writing file" in the main tree.
const settingsWithoutIsolation = `{"worktree":{"bgIsolation":"none"}}`

// IsolationSettings: the isolation arguments of a spawn or of a `--bg --resume`
// wake-up (which, the job being removed first, keeps nothing of the original
// option: measured, the resume without `--settings` falls back to the refusal).
// The regime is that of the conversation table: "aucune" (on the repository) sets
// `--settings`; "worktree" — or "": an entry from before the option, spawned
// under the former regime — sets nothing, Claude Code isolates the session as
// before.
func IsolationSettings(isolation string) []string {
	if isolation != "aucune" {
		return nil
	}
	return []string{"--settings", settingsWithoutIsolation}
}

// LaunchEnv follows `env_lancement`: the connector's environment without
// what belongs to another session, plus the machine configuration, plus the role
// (common core with `tools/zcode` in `machine.LaunchEnv`).
func LaunchEnv(base []string, extra map[string]string, role string) []string {
	return machine.LaunchEnv(base, discardedEnv, extra, role)
}

// ReadBgJob follows `lire_job_bg`.
func ReadBgJob(output string) string {
	if m := bgJobRe.FindStringSubmatch(output); m != nil {
		return m[1]
	}
	return ""
}

func binaryCondition(i *contract.Installation) string {
	if i == nil || i.Binary == "" {
		return "claude binary not found (connector PATH, or \"binary\" in its configuration)"
	}
	return ""
}

// ErrorName: the `type(e).__name__` of a process start error.
func ErrorName(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "TimeoutExpired"
	case errors.Is(err, exec.ErrNotFound), errors.Is(err, fs.ErrNotExist):
		return "FileNotFoundError"
	case errors.Is(err, fs.ErrPermission):
		return "PermissionError"
	case isArgListTooLong(err):
		return "ArgumentListTooLong"
	}
	return "OSError"
}

// execute: `subprocess.run(cmd, capture_output=True, timeout=…)`; the exit
// code, stdout, stderr. An error: the process could not run, or the timeout
// expired.
func execute(cmd []string, folder string, env []string, timeout time.Duration) (int, string, string, error) {
	ctx, end := context.WithTimeout(context.Background(), timeout)
	defer end()
	var out, errb bytes.Buffer
	prepare := func(outsideJob bool) *exec.Cmd {
		c := exec.CommandContext(ctx, cmd[0], cmd[1:]...)
		c.Dir = folder
		c.Env = env
		out.Reset()
		errb.Reset()
		c.Stdout, c.Stderr = &out, &errb
		exitJob(c, outsideJob)
		return c
	}
	// On Windows, outside the scheduled task's job when it allows it
	// (process_windows.go); elsewhere, no effect.
	c := prepare(true)
	err := c.Start()
	if err != nil && jobExitRefused(err) {
		c = prepare(false)
		err = c.Start()
	}
	if err == nil {
		err = c.Wait()
	}
	if ctx.Err() != nil {
		return 0, "", "", context.DeadlineExceeded
	}
	code := 0
	if err != nil {
		var ee *exec.ExitError
		if !errors.As(err, &ee) {
			return 0, "", "", err
		}
		code = ee.ExitCode()
	}
	return code, out.String(), errb.String(), nil
}

// runCLI: executer, or its simulation (tests).
func (c *Claude) runCLI(cmd []string, folder string, env []string, timeout time.Duration) (int, string, string, error) {
	if c.runCmd != nil {
		return c.runCmd(cmd, folder, env, timeout)
	}
	return execute(cmd, folder, env, timeout)
}

// outsideService: the command outside the connector's control group
// (machine.OutsideService); without a primitive set, as is.
func (c *Claude) outsideService(cmd []string, unit string) []string {
	if c.offService == nil {
		return cmd
	}
	return c.offService(cmd, unit)
}

// Launch: the session in `d.Folder` (already checked by the connector).
func (c *Claude) Launch(d contract.Launch) (*contract.LaunchedSession, error) {
	binary := d.Binary
	if binary == "" {
		binary = c.Binary()
	}
	if binary == "" {
		binary = "claude"
	}
	if !filepath.IsAbs(d.Folder) || !machine.IsDir(d.Folder) {
		return nil, contract.NewRefusal("folder not found on this machine: %s", d.Folder)
	}
	// Only in a repository ticked in Odea — before any command, and before writing
	// the trust into Claude Code's file.
	if err := c.checkedRepo(d.Folder); err != nil {
		return nil, err
	}
	// An instruction over the CLI argument limit (E2BIG at execve) is spilled to
	// a private file the session reads first. The refusal on an empty or
	// hyphen-prefixed instruction stays LaunchCommand's, even oversized.
	if len(d.Instruction) > promptMax && !strings.HasPrefix(d.Instruction, "-") {
		spillDir, path, err := c.spillLaunchInstruction(d.Instruction)
		if err != nil {
			return nil, contract.NewFailure("launch: save oversized instruction (%d bytes): %v", len(d.Instruction), err)
		}
		spilled := d
		spilled.Args = append(slices.Clone(d.Args), "--add-dir", spillDir)
		spilled.Instruction = launchSpillPrompt(path)
		d = spilled
	}
	cmd, err := LaunchCommand(binary, d)
	if err != nil {
		return nil, err
	}
	// No role in the environment — the session is born from the daemon, which does
	// not pass it on; it comes from the table (FixSignal).
	env := BgLaunchEnv(os.Environ(), d.Env)
	// The directory, already validated under the machine roots by the connector, is
	// approved for Claude Code if it is not yet.
	approval, err := c.approveForLaunch(d.Folder, env)
	if err != nil {
		return nil, err
	}
	// Outside the connector's group — the `claude daemon run` daemon that this first
	// `--bg` creates, and the sessions it hosts, then survive its restart.
	unit := fmt.Sprintf("odea-claude-lancement-%d-%d", time.Now().UnixMilli(), resumeNumber.Add(1))
	started := time.Now()
	code, out, errs, err := c.runCLI(c.outsideService(cmd, unit), d.Folder, env, 90*time.Second)
	if err != nil {
		if name := ErrorName(err); name != "OSError" {
			return nil, contract.NewFailure("launch: %s", name)
		}
		// A bare OSError says nothing: keep the cause.
		return nil, contract.NewFailure("launch: OSError (%s)", contract.Prefix(err.Error(), 200))
	}
	output := out + errs
	job := ReadBgJob(output)
	if code != 0 || job == "" {
		return nil, contract.NewFailure("claude --bg (code %d) : %s", code, contract.Prefix(strings.TrimSpace(output), 300))
	}
	var key, url string
	var pid int
	end := time.Now().Add(20 * time.Second)
	for time.Now().Before(end) && !(key != "" && pid != 0) {
		if rc, q, _, err := c.runCLI([]string{binary, "agents", "--json"}, "", nil, 15*time.Second); err == nil {
			_ = rc
			text := q
			if text == "" {
				text = "[]"
			}
			if v, err := pyjson.Load([]byte(text)); err == nil {
				for _, x := range pyjson.List(v) {
					o := pyjson.Obj(x)
					if pyjson.Str(o.Get("id")) == job && o.Get("id") != nil && pyjson.Truthy(o.Get("sessionId")) {
						key = pyjson.Str(o.Get("sessionId"))
						pid = 0
						if pyjson.Truthy(o.Get("pid")) {
							pid, _ = pyIntValue(o.Get("pid"))
						}
					}
				}
			}
		}
		if !(key != "" && pid != 0) {
			time.Sleep(time.Second)
		}
	}
	if pid != 0 && d.RemoteControl {
		end = time.Now().Add(20 * time.Second)
		for time.Now().Before(end) {
			if b, err := os.ReadFile(filepath.Join(c.root, "sessions", strconv.Itoa(pid)+".json")); err == nil {
				if v, err := pyjson.Load(b); err == nil {
					if br := pyjson.Obj(v).Get("bridgeSessionId"); pyjson.Truthy(br) {
						url = "https://claude.ai/code/" + pyjson.Str(br)
						break
					}
				}
			}
			time.Sleep(time.Second)
		}
	}
	via := "claude --bg"
	if d.RemoteControl {
		via += " --remote-control"
	}
	// The conversation enters the connector's table: dead, it will be woken
	// (claude --resume).
	c.recordLaunched(job, key, d, binary)
	if key != "" {
		c.startFirstLoginWatch(key, job, started)
	}
	return &contract.LaunchedSession{Job: job, Name: d.Name, Via: via, SessionKey: key, PID: pid, URL: url, Approval: approval}, nil
}

func (c *Claude) LaunchCondition(i *contract.Installation) string { return binaryCondition(i) }

// Terminate: `claude stop <job>`. `sans_session` (the server designates a spawn
// that never declared itself, by its action) only trusts the connector's spawn
// table: job known and not already stopped, otherwise refusal — before any
// command.
func (c *Claude) Terminate(launched map[string]any) (string, error) {
	job := ""
	if v := launched["job"]; pyjson.Truthy(v) {
		job = pyjson.Str(v)
	}
	if !jobRe.MatchString(job) {
		return "", contract.NewRefusal("missing job ID: session not spawned via --bg?")
	}
	if pyjson.Truthy(launched["sans_session"]) {
		if err := c.stoppableLaunched(job); err != nil {
			return "", err
		}
	}
	binary := ""
	if v := launched["binaire"]; pyjson.Truthy(v) {
		binary = pyjson.Str(v)
	}
	if binary == "" {
		binary = c.Binary()
	}
	if binary == "" {
		binary = "claude"
	}
	// The end is decided BEFORE `claude stop`, as outside a spawn (decideEnd): a
	// wake-up that arrives during the stop sees it. Observed on a real session: the
	// table only recorded it when the stop returned; the wake-up, already past its
	// check, went all the way to `claude rm` (2 s later) and then
	// `--bg --resume`. A failed stop gives the conversation back to the wake-ups.
	cancel, fresh := c.markJobEnd(job)
	code, out, errs, err := c.runCLI([]string{binary, "stop", job}, "", nil, 60*time.Second)
	if err != nil {
		cancel()
		return "", contract.NewFailure("claude stop : %s", ErrorName(err))
	}
	if code != 0 {
		m := errs
		if m == "" {
			m = out
		}
		// The `--bg` job no longer exists (daemon restarted) — the conversation then
		// only lives through the connector's `claude --resume` resumes, and
		// `claude stop` fails ("couldn't confirm … was stopped"). If no live process
		// carries it in the registry, the end succeeds anyway: the conversation leaves
		// the wake-ups, the connector stops waking it. A live process carries it? A real
		// failure, the end will be requested again.
		if key := c.keyOf(launched, job); key != "" && c.hasPrimitive() && !c.aliveInRegistry(key) {
			if fresh {
				c.terminateConversation(job)
			}
			return fmt.Sprintf("claude stop %s failed (%s): no live process holds "+
				"conversation %s…, removed from connector wake-ups",
				job, contract.Prefix(strings.TrimSpace(m), 200), contract.Prefix(key, 8)), nil
		}
		cancel()
		return "", contract.NewFailure("claude stop %s : %s", job, contract.Prefix(strings.TrimSpace(m), 300))
	}
	// The conversation leaves the wake-up table.
	if fresh {
		c.terminateConversation(job)
	}
	return "claude stop " + job, nil
}

func (c *Claude) TerminateCondition(i *contract.Installation) string { return binaryCondition(i) }

// keyOf: the session key targeted by an end — that of the action parameters,
// otherwise that of the wake-up table for this job.
func (c *Claude) keyOf(launched map[string]any, job string) string {
	if v := launched["session_key"]; pyjson.Truthy(v) {
		return pyjson.Str(v)
	}
	c.lmu.Lock()
	defer c.lmu.Unlock()
	if r := c.launchedList[job]; r != nil {
		return r.Key
	}
	return ""
}

// ListSessions: the registry sessions.
func (c *Claude) ListSessions() ([]contract.LocalSession, error) {
	var out []contract.LocalSession
	for _, e := range c.Registry() {
		out = append(out, *c.session(e, contract.SessionRef{}))
	}
	return out, nil
}

func (c *Claude) ListSessionsCondition(*contract.Installation) string {
	if !c.hasPrimitive() {
		return "machine adapter " + c.machine.Name() + " cannot tell whether a process is alive"
	}
	if !machine.IsDir(filepath.Join(c.root, "sessions")) {
		return "sessions registry missing (~/.claude/sessions)"
	}
	return ""
}

// WireApproval: contract.RepositoryApproval.
func (c *Claude) WireApproval(checked func(repo string) bool) {
	c.cmu.Lock()
	defer c.cmu.Unlock()
	c.checked = checked
}

// checkedRepo: the directory's repository (its git root) is ticked in Odea,
// otherwise the refusal.
func (c *Claude) checkedRepo(folder string) error {
	repo := c.root1(folder)
	if repo == "" {
		return contract.NewRefusal("never run Claude Code outside a git project from Odea: %s is not in any project "+
			"(trust is only granted to an approved project)", folder)
	}
	if !c.ApprovalJudge()(repo) {
		return contract.NewRefusal("%s — %s (claude-code)", contract.RefusalRepositoryNotApproved, repo)
	}
	return nil
}

// ApprovalJudge: the repository's tick box in Odea — discovery counts "to
// approve" from it, no longer from Claude Code's trust file. Without a judge:
// nothing is approved.
func (c *Claude) ApprovalJudge() func(string) bool {
	c.cmu.Lock()
	checked := c.checked
	c.cmu.Unlock()
	return func(repo string) bool { return checked != nil && checked(repo) }
}

// ClaudeTrust: what Claude Code's trust file says about a directory,
// re-read on each call (ConfigFile; $CLAUDE_CONFIG_DIR included). Only used
// for the initial state of the tick boxes at installation (an already approved
// repository starts ticked).
func (c *Claude) ClaudeTrust() func(string) bool {
	p := Projects(ConfigFile(os.Environ()))
	return func(path string) bool { return IsApproved(path, p) }
}
