// Spawning and ending a conversation — through holding only.
package zcode

import (
	"fmt"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
	"agora/connector/internal/pyjson"
)

var turnNumber atomic.Int64

// Launch: contract.Launches (agora/host.session.spawn). The conversation is born held:
// its first turn goes through the live engine. An engine that does not start: the
// action fails with its cause (nothing falls back to another mode), the conversation
// is forgotten — Agora knows it and can spawn again.
func (z *ZCode) Launch(d contract.Launch) (*contract.LaunchedSession, error) {
	if !filepath.IsAbs(d.Folder) || !machine.IsDir(d.Folder) {
		return nil, contract.NewRefusal("folder not found on this machine: %s", d.Folder)
	}
	if strings.TrimSpace(d.Instruction) == "" || strings.HasPrefix(d.Instruction, "-") {
		return nil, contract.NewRefusal("instruction empty or starts with a hyphen")
	}
	// like Claude Code, no spawn outside a git repository — the hook shim would refuse to
	// declare the session ("dépôt aucun"), better say it at spawn than spawn a silent
	// conversation.
	root := z.root1(d.Folder)
	if root == "" {
		return nil, contract.NewRefusal("never run ZCode outside a git project from Agora: %s is not in any project "+
			"(trust is only granted to an approved project)", d.Folder)
	}
	if err := z.checkedRepo(root); err != nil {
		return nil, err
	}
	if err := z.checkGlobalMCP(); err != nil {
		return nil, contract.NewRefusal("%v", err)
	}
	instruction := d.Instruction
	if notice := projectMCPNotice(d.Folder, root); notice != "" {
		instruction = notice + "\n\n" + instruction
	}
	bin := d.Binary
	if bin == "" {
		bin = z.Binary()
	}
	if bin == "" {
		return nil, contract.NewRefusal(`zcode binary not found (ZCode app, connector PATH, or "binary" in configuration)`)
	}
	mode := ModeOf(d.Permission)
	r := &launchedConversation{Job: fmt.Sprintf("zcode-%d-%d", time.Now().UnixMilli(), turnNumber.Add(1)),
		Folder: d.Folder, Mode: mode, Model: d.Model, Reasoning: d.Reasoning, Role: d.Role,
		Action: d.Action, LaunchedAt: float64(time.Now().Unix())}
	z.lmu.Lock()
	z.launchedList[r.Job] = r
	z.lmu.Unlock()
	key, err := z.launchHold(r, instruction)
	if err == nil {
		z.journal("conversation spawned and held (%s, %s)", r.Job, d.Folder)
		return &contract.LaunchedSession{Job: r.Job, Name: d.Name,
			Via: "sentinel (live engine)", SessionKey: key}, nil
	}
	// The holding did not start and the conversation does not exist: the action says so
	// (the instruction is not silently lost), the conversation is forgotten.
	z.journal("spawn %s failed: hold did not start (%v)", r.Job, contract.JournalCause(err.Error()))
	z.lmu.Lock()
	delete(z.launchedList, r.Job)
	z.persist()
	z.lmu.Unlock()
	return nil, contract.NewFailure("tenue : %v", err)
}

// root1: the git root of the directory, "" outside a repository.
func (z *ZCode) root1(folder string) string {
	if z.gitRoot != nil {
		return z.gitRoot(folder)
	}
	return machine.GitRoot(folder)
}

func scopeCondition(m contract.Machine, i *contract.Installation) string {
	if !m.DetachedLaunchProven() {
		return "ZCode spawning is supported on Linux and Windows only (tested there only)"
	}
	if i == nil || i.Binary == "" {
		return "zcode binary not found (ZCode app, connector PATH, or \"binary\" in its configuration)"
	}
	return ""
}

func (z *ZCode) LaunchCondition(i *contract.Installation) string {
	return scopeCondition(z.machine, i)
}

func (z *ZCode) TerminateCondition(i *contract.Installation) string {
	return scopeCondition(z.machine, i)
}

// Terminate: contract.Terminates (agora/session.terminate). `lancee`: `job`,
// `session_key`. The session is closed in its engine if it is still alive, the engine
// cut if it no longer serves ("zero orphan" criterion).
func (z *ZCode) Terminate(launched map[string]any) (string, error) {
	job, key := "", ""
	if v := launched["job"]; pyjson.Truthy(v) {
		job = pyjson.Str(v)
	}
	if v := launched["session_key"]; pyjson.Truthy(v) {
		key = pyjson.Str(v)
	}
	z.lmu.Lock()
	r := z.launchedList[job]
	if r == nil {
		r = z.byKey(key)
	}
	if r == nil {
		z.lmu.Unlock()
		return "", contract.NewRefusal("ZCode conversation unknown to connector (job %s): not spawned by it?", job)
	}
	r.Terminated = true
	name, folder := r.Key, r.Folder
	r.Hold = false
	z.persist()
	z.lmu.Unlock()
	if name == "" {
		name = r.Job
	}
	if err := z.endHold(name, folder); err != nil {
		z.journal("conversation %s ended (engine: %v)", name, contract.JournalCause(err.Error()))
	} else {
		z.journal("conversation %s ended (session closed in engine)", name)
	}
	return fmt.Sprintf("zcode: held conversation %s ended (session closed in engine)", name), nil
}
