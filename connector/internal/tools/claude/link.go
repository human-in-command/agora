// Linking a conversation to the connector's table through a hook shim signal.
package claude

import (
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
)

// resumeMode: the permission mode of the resume turn — the hook shim's
// attestation when it gives one (bypass → bypassPermissions, prompting →
// default), otherwise the permission of the machine configuration, otherwise
// bypassPermissions: like ZCode's yolo, the wake-up must be able to act.
func resumeMode(mode string, conf *pyjson.Object) string {
	switch mode {
	case "bypass":
		return "bypassPermissions"
	case "prompting":
		return "default"
	}
	p := "bypassPermissions"
	if conf != nil {
		if v := conf.Get("permission"); pyjson.Truthy(v) {
			for _, x := range Permissions {
				if x == pyjson.Str(v) {
					p = pyjson.Str(v)
				}
			}
		}
	}
	return p
}

// linkUp: the hook shim has stated again an already served session (demarrer on
// its re-declaration, pause on its compaction). The first re-declaration brings
// the conversation into the connector's table: dead, it can be woken; an already
// known conversation only changes if its directory was missing. The signal values
// complete what the connector does not know about a conversation it did not spawn
// (directory, role, mode).
func (c *Claude) linkUp(key string, sig contract.Signal) {
	if key == "" {
		return
	}
	c.lmu.Lock()
	defer c.lmu.Unlock()
	attested := attestable(sig.Mode)
	if r := c.byKey(key); r != nil {
		if r.Folder == "" && sig.Cwd != "" {
			r.Folder = sig.Cwd
			c.persist()
		}
		if attested {
			// A signal that attests the mode makes it a fact (the resume default is not
			// one) — and the freshest wins (a resume may change the mode of the spawn).
			r.Mode, r.SeenMode = resumeMode(sig.Mode, c.conf), true
			c.persist()
		}
		return
	}
	bin := c.Binary()
	if bin == "" {
		bin = "claude"
	}
	r := &launchedConversation{Job: newJob(), Key: key, Folder: sig.Cwd, Binary: bin,
		Mode: resumeMode(sig.Mode, c.conf), SeenMode: attested, Role: sig.Role, LaunchedAt: float64(time.Now().Unix())}
	c.launchedList[r.Job] = r
	c.persist()
	c.journal("conversation %s linked to connector (%s): wakeable via claude --resume", key, r.Job)
}

// processOf: the live processes of the registry that carry this conversation
// (pid → start). Lmu not held.
func (c *Claude) processOf(key string) map[int]string {
	out := map[int]string{}
	if key == "" || !c.hasPrimitive() {
		return out
	}
	for _, e := range c.Registry() {
		if pyjson.Str(e.Get("sessionId")) != key {
			continue
		}
		if pid, ok := pidOf(e.Get("pid")); ok {
			out[pid] = RegistryStart(e)
		}
	}
	return out
}

// reopenIfResumed (D): a conversation ended by Agora (`termine` in
// claude-lancees.json, set by `claude stop`) can come back: a resume of the same
// conversation (`claude --resume`, or a wake-up started just before the end, seen
// on a real session) declares itself under a new session. The mark stayed: the
// resume lived as long as its process, then, removed by the daemon ("idle 60m"),
// its polling answered "ended by Agora" and it was no longer served. A live
// process that declares itself on this key, and is not one of those Agora was
// stopping, erases the mark: the conversation becomes wakeable by `--resume`
// again. Lmu not held.
func (c *Claude) reopenIfResumed(key string, pid int) {
	if key == "" || pid <= 1 {
		return
	}
	start, err := c.machine.ProcessStart(pid)
	if err != nil || start == "" {
		return // dead, or we cannot tell: nothing is reopened
	}
	c.lmu.Lock()
	defer c.lmu.Unlock()
	r := c.byKey(key)
	if r == nil || !r.Terminated {
		return
	}
	if d, ok := r.endPIDs[pid]; ok && (d == "" || d == start) {
		return // the process Agora is stopping: not a resume
	}
	r.Terminated, r.endPIDs = false, nil
	r.bgFailures, r.printFallback = 0, false
	r.succeed()
	c.persist()
	c.journal("conversation %s resumed (process %d) after Agora termination: wakeable again via claude --resume", key, pid)
}

// WokenByConnector: contract.ConnectorWakeup — the connector knows
// this conversation through its own table, and it is not ended: dead, it wakes it
// (Deliverer.Request then calls it "listening").
func (c *Claude) WokenByConnector(key string) bool {
	c.lmu.Lock()
	defer c.lmu.Unlock()
	r := c.byKey(key)
	return r != nil && !r.Terminated
}
