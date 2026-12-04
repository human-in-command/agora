// Detection of the installation and matching with a session of the registry
// `~/.claude/sessions/<pid>.json`.
package claude

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
	"agora/connector/internal/pyjson"
)

// Binary: the configuration (`binaire`, executable), otherwise `claude` in the
// PATH.
func (c *Claude) Binary() string {
	if b := c.conf.Get("binaire"); pyjson.Truthy(b) {
		p := machine.Expand(pyjson.Str(b))
		if executable(p, c.machine.Name()) {
			return p
		}
		return ""
	}
	p, err := exec.LookPath("claude")
	if err != nil {
		return ""
	}
	return p
}

func executable(p, goos string) bool {
	st, err := os.Stat(p)
	if err != nil || !st.Mode().IsRegular() {
		return false
	}
	if goos == "windows" { // no x bit: the extension decides
		return ExecutableWindows(p)
	}
	return st.Mode()&0o111 != 0
}

// ExecutableWindows: a name Windows executes (.exe, .cmd, .bat, .com).
func ExecutableWindows(p string) bool {
	switch strings.ToLower(filepath.Ext(p)) {
	case ".exe", ".cmd", ".bat", ".com":
		return true
	}
	return false
}

// DetectInstallation: the binary, and its version (name of the link target,
// otherwise `claude --version`).
func (c *Claude) DetectInstallation() (*contract.Installation, error) {
	b := c.Binary()
	if b == "" {
		return nil, nil
	}
	name := machine.Base(machine.RealPath(b))
	if VersionRe.MatchString(name) {
		return &contract.Installation{Tool: Tool, Binary: b, Version: name, SourceVersion: "nom du binaire"}, nil
	}
	cmd, end := machine.CommandWithTimeout(20*time.Second, b, "--version")
	defer end()
	out, err := cmd.Output()
	if err == nil {
		if v := strings.Fields(string(out)); len(v) > 0 && VersionRe.MatchString(v[0]) {
			return &contract.Installation{Tool: Tool, Binary: b, Version: v[0], SourceVersion: "claude --version"}, nil
		}
	}
	return &contract.Installation{Tool: Tool, Binary: b}, nil
}

// Registry: the registry entries whose process is alive (and is the same one:
// `procStart`). An unreadable entry is ignored.
func (c *Claude) Registry() []*pyjson.Object {
	files, _ := filepath.Glob(filepath.Join(escapedGlob(c.root, c.machine.Name()), "sessions", "*.json"))
	sort.Strings(files)
	var out []*pyjson.Object
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		v, err := pyjson.Load(b)
		if err != nil {
			continue
		}
		e := pyjson.Obj(v)
		if e == nil {
			continue
		}
		pid, ok := pidOf(e.Get("pid"))
		if !ok {
			continue
		}
		alive, err := c.machine.ProcessAlive(pid, RegistryStart(e))
		if err == nil && alive {
			out = append(out, e)
		}
	}
	return out
}

// RegistryStart: the process start time as Claude Code writes it in its
// registry: `procStart` (Linux: /proc/<pid>/stat, field 22), otherwise
// `procStartFt` (Windows: FILETIME of GetProcessTimes, in decimal; read in the
// 2.1.286 binary), the form of machine.ProcessStart on each system. "" if none.
func RegistryStart(e *pyjson.Object) string {
	if d := e.Get("procStart"); d != nil {
		return pyjson.Str(d)
	}
	if d, ok := e.Get("procStartFt").(string); ok {
		return d
	}
	return ""
}

// pidOf: `int(pid)` as MachineLinux.processus_vivant accepts it.
func pidOf(v any) (int, bool) {
	if v == nil {
		return 0, false
	}
	if _, ok := v.(bool); ok {
		n, _ := pyInt(v)
		return int(n), true
	}
	n, ok := pyInt(v)
	return int(n), ok
}

func escapedGlob(p, goos string) string {
	if goos == "windows" {
		return WindowsEscapedGlob(p)
	}
	r := strings.NewReplacer(`\`, `\\`, `*`, `\*`, `?`, `\?`, `[`, `\[`)
	return r.Replace(p)
}

// WindowsEscapedGlob: on Windows, `\` is the separator and escapes nothing in
// filepath.Match: special characters become classes.
func WindowsEscapedGlob(p string) string {
	return strings.NewReplacer(`*`, `[*]`, `?`, `[?]`, `[`, `[[]`).Replace(p)
}

func (c *Claude) session(e *pyjson.Object, ref contract.SessionRef) *contract.LocalSession {
	s := &contract.LocalSession{Tool: Tool, Key: ""}
	if k := e.Get("sessionId"); pyjson.Truthy(k) {
		s.Key = pyjson.Str(k)
	}
	s.PID, _ = pidOf(e.Get("pid"))
	s.Start = RegistryStart(e)
	if d, ok := e.Get("cwd").(string); ok {
		s.Folder = d
	}
	if v, ok := e.Get("version").(string); ok && VersionRe.MatchString(v) {
		s.Version = v
	}
	if so := e.Get("messagingSocketPath"); pyjson.Truthy(so) {
		s.Socket = pyjson.Str(so)
	}
	if st, ok := e.Get("status").(string); ok {
		s.Status = st
	}
	if ref.SessionID != nil {
		s.SessionID, s.WithSessionID = *ref.SessionID, true
	}
	return s
}

func (c *Claude) hasPrimitive() bool {
	_, err := c.machine.ProcessAlive(0, "")
	return !contract.IsNotSupported(err)
}

// LocalSession: by the declared pid, otherwise by `sessionId` = `session_key`.
func (c *Claude) LocalSession(ref contract.SessionRef) (*contract.LocalSession, *contract.No) {
	return c.LocalSessionIn(ref, nil)
}

// OpenRegistry: contract.OpenableRegistry — the registry read once for a whole
// round of sessions.
func (c *Claude) OpenRegistry() contract.Registry { return c.Registry() }

// LocalSessionWithRegistry: contract.OpenableRegistry — same as LocalSession,
// in the registry already opened by OpenRegistry (nil or of another type:
// re-read).
func (c *Claude) LocalSessionWithRegistry(ref contract.SessionRef, registry contract.Registry) (*contract.LocalSession, *contract.No) {
	r, _ := registry.([]*pyjson.Object)
	return c.LocalSessionIn(ref, r)
}

// KeyWithPID: contract.CompositeKey — a Claude Code process carries a single
// session: the pid designates it.
func (c *Claude) KeyWithPID() bool { return true }

// LocalSessionIn: same, in an already read registry (nil: re-read).
func (c *Claude) LocalSessionIn(ref contract.SessionRef, registry []*pyjson.Object) (*contract.LocalSession, *contract.No) {
	if !c.hasPrimitive() {
		return nil, &contract.No{Reason: "l'adaptateur machine " + c.machine.Name() + " ne sait pas dire si un " +
			"process is alive: sessions registry unreadable"}
	}
	if registry == nil {
		registry = c.Registry()
	}
	pid, key := ref.PID, ref.SessionKey
	var e *pyjson.Object
	if pid != nil {
		for _, x := range registry {
			if pyjson.Equal(x.Get("pid"), *pid) {
				e = x
				break
			}
		}
	}
	if e == nil && pyjson.Truthy(key) {
		for _, x := range registry {
			if pyjson.Equal(x.Get("sessionId"), key) {
				e = x
				break
			}
		}
	}
	if e == nil {
		// A conversation the connector knows through its own table (spawned by it, or
		// linked by a hook shim) stays resolvable without a live process: dead, the
		// connector wakes it (claude --resume). The "process not found" refusal stays for
		// the others (desktop, remote driving from another machine) — distinct from this
		// case.
		if pyjson.Truthy(key) {
			if r := c.launchedByKey(pyjson.Str(key)); r != nil {
				c.lmu.Lock()
				folder, finished := r.Folder, r.Terminated
				c.lmu.Unlock()
				if !finished {
					s := &contract.LocalSession{Tool: Tool, Key: pyjson.Str(key), Folder: folder}
					if ref.SessionID != nil {
						s.SessionID, s.WithSessionID = *ref.SessionID, true
					}
					return s, nil
				}
			}
		}
		return nil, &contract.No{Reason: "session not found in local registry ~/.claude/sessions " +
			"(process not found)"}
	}
	return c.session(e, ref), nil
}

// Version: that of the session, otherwise that of the installation.
func (c *Claude) Version(s *contract.LocalSession) string {
	if s != nil && s.Version != "" {
		return s.Version
	}
	i, _ := c.DetectInstallation()
	if i == nil {
		return ""
	}
	return i.Version
}

// ProcessSessions: pid → session key, from the registry.
func (c *Claude) ProcessSessions() map[int]string {
	out := map[int]string{}
	for _, e := range c.Registry() {
		n, ok := pyjson.Int(e.Get("pid"))
		if ok && pyjson.Truthy(e.Get("sessionId")) {
			out[int(n)] = pyjson.Str(e.Get("sessionId"))
		}
	}
	return out
}

func isSocket(p string) (bool, error) {
	st, err := os.Stat(p)
	if err != nil {
		return false, err
	}
	return st.Mode()&fs.ModeSocket != 0, nil
}

// DeliverCondition follows `condition_livrer`.
func (c *Claude) DeliverCondition(s *contract.LocalSession) string {
	if s == nil {
		return "unreadable session"
	}
	if s.Version != "" && VersionBelow(s.Version, MessagingVersion) {
		return "version " + s.Version + " sous " + MessagingVersion + " (no messaging)"
	}
	if c.deliveries.De(s) != nil {
		return ""
	}
	if c.WokenByConnector(s.Key) {
		// Dead, it is woken by claude --resume when a message arrives.
		return ""
	}
	if s.Socket == "" {
		return "no messaging socket in session registry"
	}
	ok, err := isChannel(s.Socket)
	if err != nil {
		return "socket de messagerie de la session disparue"
	}
	if !ok {
		return "la socket de messagerie de la session n'est plus une socket"
	}
	return "no deliverer: the machine connector does not deliver to this session (it " +
		"will be handed over on its next startup)"
}

// ExecutableName: contract.ExecutableName.
func (c *Claude) ExecutableName() string { return "claude" }
