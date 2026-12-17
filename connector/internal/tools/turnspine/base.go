package turnspine

// The shared agent base of the turn-based adapters (pi, dsh): persisted
// state, spawn prelude, delivery pre-flight checks. Each adapter's Agent
// embeds Core[C], its conversation embeds Record; the adapter wires only
// the four hooks that differ. The on-disk state does not change. Locks: the
// Spine hooks run with the core's lock held when the spine holds it; the
// maps are read WITH the lock held; the Record methods are nil-safe (no
// `any(c) == nil` guard — it would not catch a typed nil).

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/state"
)

// BaseConv: the conversation as the base sees it — Conv plus the fields the
// base reads and writes. Record implements it.
type BaseConv interface {
	Conv
	SpineJob() string
	SpineFolder() string
	SpineRepository() string
	SpineRole() string
	SpineSID() int64
	SetSpineSID(int64)
	SpineCode() string
	SetSpineCode(string)
	SpineLastTool() string
	SetSpineLastTool(string)
	SetSpineTerminated(bool)
	SpineTurnSince() string
	SignalFirstDone()
}

// TurnPrep: a batch turn prepared by the adapter, ready to launch.
type TurnPrep[C BaseConv] struct {
	Conv       C
	Folder     string
	Argv       []string
	Env        []string // the checked environment — what is checked is what runs
	PromptFile string   // the turn's prompt file, when the prompt does not go on the command line
}

// Load: reads the adapter's persisted conversations (connector restart).
func Load[C BaseConv](c *Core[C]) {
	raw, err := os.ReadFile(c.FileState)
	if err != nil {
		return
	}
	var l []C
	if state.Unmarshal(raw, &l) != nil {
		return
	}
	c.Mu.Lock()
	defer c.Mu.Unlock()
	for _, cv := range l {
		if key := cv.SpineKey(); key != "" && c.KeyRe.MatchString(key) {
			c.Convs[key] = cv
			if j := cv.SpineJob(); j != "" {
				c.ByJob[j] = cv
			}
		}
	}
}

// Persist: writes the adapter's conversations (atomic).
func Persist[C BaseConv](c *Core[C]) {
	c.Mu.Lock()
	l := make([]C, 0, len(c.Convs))
	for _, cv := range c.Convs {
		l = append(l, cv)
	}
	raw, err := json.MarshalIndent(l, "", "  ")
	c.Mu.Unlock()
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(c.FileState), 0o700); err == nil {
		if err := machine.WriteAtomic(c.FileState, raw, 0o600); err != nil {
			c.SpineJournal("state not written (%v)", err)
		}
	}
}

// Retain: adds a conversation to the adapter's maps and persists.
func Retain[C BaseConv](c *Core[C], cv C) {
	c.Mu.Lock()
	c.Convs[cv.SpineKey()] = cv
	if j := cv.SpineJob(); j != "" {
		c.ByJob[j] = cv
	}
	c.Mu.Unlock()
	Persist(c)
}

// Convs: the map's values as a slice (call with the lock held).
func Convs[C Conv](m map[string]C) []C {
	list := make([]C, 0, len(m))
	for _, cv := range m {
		list = append(list, cv)
	}
	return list
}

// Binary: the tool's binary — the configured one (expanded) when it is a
// regular file, else the first candidate that is one, "" if none.
func Binary[C BaseConv](c *Core[C], configured string) string {
	if configured == "" {
		if v := c.Conf.Get("binaire"); pyjson.Truthy(v) {
			configured = pyjson.Str(v)
		}
	}
	if configured != "" {
		return FirstFile([]string{machine.Expand(configured)})
	}
	return FirstFile(c.Candidates())
}

// ConfEnv: the machine configuration's `env` object as a map.
func ConfEnv[C BaseConv](c *Core[C]) map[string]string {
	out := map[string]string{}
	eo := pyjson.Obj(c.Conf.Get("env"))
	for _, k := range eo.Keys() {
		out[k] = pyjson.Str(eo.Get(k))
	}
	return out
}

// ConfArgs: the machine configuration's `args` list.
func ConfArgs[C BaseConv](c *Core[C]) []string {
	var out []string
	for _, x := range pyjson.List(c.Conf.Get("args")) {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// TurnEnv: the turn's environment — the connector's, minus the discarded
// prefixes, plus extra, the role and the session identity.
func TurnEnv[C BaseConv](c *Core[C], extra map[string]string, role string, sup ...[2]string) []string {
	return machine.LaunchEnv(os.Environ(), c.Discarded, extra, role, sup...)
}

// SamePath (pure): path equality per OS (case-insensitive on Windows).
func SamePath(goos, x, y string) bool {
	x, y = filepath.Clean(x), filepath.Clean(y)
	if goos == "windows" {
		return strings.EqualFold(x, y)
	}
	return x == y
}

// ChosenRepo: the git root and work root of `folder`, with the guard rails —
// never outside a git project, never the home directory or a root.
func ChosenRepo[C BaseConv](c *Core[C], folder string) (mainTree, work string, err error) {
	if folder != "" {
		mainTree, work = c.GitRoot(folder), c.WorkRoot(folder)
	}
	if mainTree == "" || work == "" {
		return "", "", contract.NewRefusal("never run %s outside a git project: %s is not in any project", c.Tool, folder)
	}
	for _, r := range []string{mainTree, work} {
		if SamePath(c.Goos, r, c.Home) || filepath.Dir(filepath.Clean(r)) == filepath.Clean(r) {
			return "", "", contract.NewRefusal("never run %s on %s: the home directory or a root, "+
				"even if versioned, would include the entire profile", c.Tool, r)
		}
	}
	return mainTree, work, nil
}

// Approved: the repository is under a confirmed root and approved in Odea.
func Approved[C BaseConv](c *Core[C], repo string) error {
	if c.Trust == nil || !c.Trust(repo) {
		return contract.NewRefusal("project not approved for %s: %s is not under any confirmed root on this "+
			"machine; check its root (odea install --review, or the Machines view)", c.Tool, repo)
	}
	if c.Checked == nil || !c.Checked(repo) {
		return contract.NewRefusal("%s — %s (%s)", contract.RefusalRepositoryNotApproved, repo, c.Tool)
	}
	return nil
}

// LocalSession: contract.Tool — the local view of a spawned conversation.
func LocalSession[C BaseConv](c *Core[C], ref contract.SessionRef) (*contract.LocalSession, *contract.No) {
	key := strings.TrimSpace(ref.SessionKey)
	if !c.KeyRe.MatchString(key) {
		return nil, &contract.No{Reason: c.Tool + " session without readable key"}
	}
	c.Mu.Lock()
	cv, ok := c.Convs[key]
	c.Mu.Unlock()
	if !ok {
		return nil, &contract.No{Reason: c.Tool + " conversation unknown to this connector (only spawned ones are tracked)"}
	}
	if cv.SpineTerminated() {
		return nil, &contract.No{Reason: c.Tool + " conversation ended by Odea"}
	}
	s := &contract.LocalSession{Tool: c.Tool, Key: key, Folder: cv.SpineFolder()}
	if ref.SessionID != nil {
		s.SessionID, s.WithSessionID = *ref.SessionID, true
	}
	return s, nil
}

// Checked: the shared checks after PreTurn — binary present, repo chosen and
// approved. ok=false with the queue outcome when the turn must not start.
func Checked[C BaseConv](c *Core[C], key string, cv C) (folder, bin, name string, ok bool, outcome int) {
	c.Mu.Lock()
	folder = cv.SpineFolder()
	sid := cv.SpineSID()
	code := cv.SpineCode()
	c.Mu.Unlock()
	if sid == 0 {
		sid = DeliveriesSID(c, key)
	}
	bin = Binary(c, "")
	if bin == "" {
		c.SpineJournal("conversation %s: %s not found, delivery deferred", key, c.Tool)
		c.TurnFailed(key, false, c.Tool+" not found, delivery deferred")
		return "", "", "", false, TurnFailed
	}
	mainTree, _, err := ChosenRepo(c, folder)
	if err != nil {
		return "", "", "", false, TurnRefused(c, key, err)
	}
	if err := Approved(c, mainTree); err != nil {
		c.SpineJournal("conversation %s: turn deferred, %v", key, err)
		c.TurnFailed(key, false, err.Error())
		return "", "", "", false, TurnFailed
	}
	name = code
	if name == "" {
		name = fmt.Sprint(sid)
	}
	return folder, bin, name, true, 0
}

// PreTurnChecked: PreTurn + Checked.
func PreTurnChecked[C BaseConv](c *Core[C], key string) (cv C, folder, bin, name string, ok bool, outcome int) {
	cv, ok, outcome = PreTurn(c, key)
	if !ok {
		return cv, "", "", "", false, outcome
	}
	folder, bin, name, ok, outcome = Checked(c, key, cv)
	return cv, folder, bin, name, ok, outcome
}

// Reply: what the log says of a turn's reply.
func Reply[C BaseConv](c *Core[C], cv C, f Facts) string {
	c.Mu.Lock()
	since := cv.SpineTurnSince()
	c.Mu.Unlock()
	return contract.JournalReply(f.Text, since, time.Now())
}
