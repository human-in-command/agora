package turnspine

// The shared agent base of the turn-based adapters (pi, dsh): the persisted
// conversations, the spawn prelude, the declare/launch of the first turn,
// the folds of a finished turn (first, delivered, readopted) around the single
// verdict of Classify, the termination, and the delivery batch skeleton.
//
// Each adapter keeps its Agent and conversation structs and its own names as
// thin wrappers over these functions (its callers and its tests construct
// the structs directly and call the methods); it supplies only what is its
// own: the output format it reads (CollectFacts), the durable session it
// resumes from (Resumable), the command it builds (PrepareTurn), and the
// fields its conversation carries. The on-disk state does not change: same
// file names, same JSON fields.
//
// Lock discipline: the Spine hooks run with the adapter's lock held when the
// spine holds it; the Base getter hooks (BaseDeclare, BaseTrust, …) lock
// the adapter themselves and are called WITHOUT the lock held; the map hooks
// (BaseConvs, BaseByJob) are called WITH the lock held. The Conv methods are
// nil-safe, so no nil guard is needed anywhere — a typed nil in an interface
// is not nil, and `any(c) == nil` would not catch it.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/state"
)

// BaseConv: the adapter's conversation record, as the base sees it — Conv
// plus the fields the base reads and writes. All methods nil-safe.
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
}

// TurnPrep: a batch turn prepared by the adapter, ready to launch.
type TurnPrep[C BaseConv] struct {
	Conv   C
	Folder string
	Argv   []string
	Env    []string // the checked environment — what is checked is what runs
}

// Base: the adapter hooks the shared base drives.
type Base[C BaseConv] interface {
	Spine[C]
	QueueHooks[C]
	BaseTool() string
	BaseKeyRe() *regexp.Regexp
	BaseConf() *pyjson.Object
	BaseHome() string
	BaseFileState() string
	BaseCandidates() func() []string
	BaseGitRoot() func(string) string
	BaseWorkRoot() func(string) string
	// The getter hooks lock the adapter themselves — call WITHOUT the lock.
	BaseDeclare() func(contract.Signal) (contract.Declared, error)
	BaseTrust() func(folder string) bool
	BaseChecked() func(repo string) bool
	BaseAccountProvider() string
	BaseOnPlan() func(provider, window string, resumed time.Time, detail string)
	// The map hooks are called WITH the lock held.
	BaseConvs() map[string]C
	BaseByJob() map[string]C
	// NewConv: a fresh conversation for a spawn (the per-tool fields set).
	NewConv(job, root string, l contract.Launch, model, thinking string) C
	// NewEnded: a terminated placeholder for an unknown key.
	NewEnded(key string) C
	// CollectFacts: read the turn's facts from its output (the per-tool
	// format), recording the durable readings on the conversation.
	CollectFacts(c C, output, errs string) Facts
	// Resumable: a failed first turn can be resumed (a durable session
	// exists on disk).
	Resumable(c C) bool
	// Reply: the one-line journal reply of a turn.
	Reply(c C, f Facts) string
	// PrepareTurn: the per-tool pre-flight of a batch turn (guards, argv,
	// checked env). ok=false with the queue outcome when the turn must not
	// start.
	PrepareTurn(key string, batch []Entry) (TurnPrep[C], int, bool)
	// The turn-report hooks (contract.TurnReporter).
	BaseTurnFailed(key string, first bool, cause string)
	BaseTurnGaveUp(key string, first bool, cause string)
	BaseTurnSucceeded(key string)
}

// -- persisted state -----------------------------------------------------------------------

// Load: reads the adapter's persisted conversations (connector restart).
func Load[C BaseConv](b Base[C]) {
	raw, err := os.ReadFile(b.BaseFileState())
	if err != nil {
		return
	}
	var l []C
	if state.Unmarshal(raw, &l) != nil {
		return
	}
	b.SpineLock()
	defer b.SpineUnlock()
	for _, c := range l {
		if key := c.SpineKey(); key != "" && b.BaseKeyRe().MatchString(key) {
			b.BaseConvs()[key] = c
			if j := c.SpineJob(); j != "" {
				b.BaseByJob()[j] = c
			}
		}
	}
}

// Persist: writes the adapter's conversations (atomic).
func Persist[C BaseConv](b Base[C]) {
	b.SpineLock()
	l := make([]C, 0, len(b.BaseConvs()))
	for _, c := range b.BaseConvs() {
		l = append(l, c)
	}
	raw, err := json.MarshalIndent(l, "", "  ")
	b.SpineUnlock()
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(b.BaseFileState()), 0o700); err == nil {
		if err := machine.WriteAtomic(b.BaseFileState(), raw, 0o600); err != nil {
			b.SpineJournal("state not written (%v)", err)
		}
	}
}

// Retain: adds a conversation to the adapter's maps and persists.
func Retain[C BaseConv](b Base[C], c C) {
	b.SpineLock()
	b.BaseConvs()[c.SpineKey()] = c
	if j := c.SpineJob(); j != "" {
		b.BaseByJob()[j] = c
	}
	b.SpineUnlock()
	Persist(b)
}

// Convs: the map's values as a slice (call with the lock held).
func Convs[C Conv](m map[string]C) []C {
	list := make([]C, 0, len(m))
	for _, c := range m {
		list = append(list, c)
	}
	return list
}

// -- spawn prelude -------------------------------------------------------------------------

// Binary: the tool's binary — the configured one (expanded) when it is a
// regular file, else the first candidate that is one, "" if none.
func Binary(conf *pyjson.Object, configured string, candidates func() []string) string {
	if configured == "" {
		if v := conf.Get("binaire"); pyjson.Truthy(v) {
			configured = pyjson.Str(v)
		}
	}
	if configured != "" {
		return FirstFile([]string{machine.Expand(configured)})
	}
	return FirstFile(candidates())
}

// ConfEnv: the machine configuration's `env` object as a map.
func ConfEnv(conf *pyjson.Object) map[string]string {
	out := map[string]string{}
	eo := pyjson.Obj(conf.Get("env"))
	for _, k := range eo.Keys() {
		out[k] = pyjson.Str(eo.Get(k))
	}
	return out
}

// ConfArgs: the machine configuration's `args` list.
func ConfArgs(conf *pyjson.Object) []string {
	var out []string
	for _, x := range pyjson.List(conf.Get("args")) {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// TurnEnv: the turn's environment — the connector's, minus `discarded`,
// plus extra, the role and the session identity.
func TurnEnv(discarded []string, extra map[string]string, role string, sup ...[2]string) []string {
	return machine.LaunchEnv(os.Environ(), discarded, extra, role, sup...)
}

// SamePath (pure): path equality per OS (case-insensitive on Windows).
func SamePath(goos, x, y string) bool {
	x, y = filepath.Clean(x), filepath.Clean(y)
	if goos == "windows" {
		return strings.EqualFold(x, y)
	}
	return x == y
}

// ChosenRepo: the git root and the work root of `folder`, with the guard
// rails — never outside a git project, never the home directory or a root.
func ChosenRepo(goos, home, tool, folder string, gitRoot, workRoot func(string) string) (mainTree, work string, err error) {
	if folder != "" {
		mainTree, work = gitRoot(folder), workRoot(folder)
	}
	if mainTree == "" || work == "" {
		return "", "", contract.NewRefusal("never run %s outside a git project: %s is not in any project", tool, folder)
	}
	for _, r := range []string{mainTree, work} {
		if SamePath(goos, r, home) || filepath.Dir(filepath.Clean(r)) == filepath.Clean(r) {
			return "", "", contract.NewRefusal("never run %s on %s: the home directory or a root, "+
				"even if versioned, would include the entire profile", tool, r)
		}
	}
	return mainTree, work, nil
}

// Approved: the repository is under a confirmed root and approved in Odea.
func Approved(tool string, trust, checked func(string) bool, repo string) error {
	if trust == nil || !trust(repo) {
		return contract.NewRefusal("project not approved for %s: %s is not under any confirmed root on this "+
			"machine; check its root (odea install --review, or the Machines view)", tool, repo)
	}
	if checked == nil || !checked(repo) {
		return contract.NewRefusal("%s — %s (%s)", contract.RefusalRepositoryNotApproved, repo, tool)
	}
	return nil
}

// LocalSession: contract.Tool — the local view of a spawned conversation.
func LocalSession[C BaseConv](b Base[C], tool string, ref contract.SessionRef) (*contract.LocalSession, *contract.No) {
	key := strings.TrimSpace(ref.SessionKey)
	if !b.BaseKeyRe().MatchString(key) {
		return nil, &contract.No{Reason: tool + " session without readable key"}
	}
	b.SpineLock()
	c := b.ConvFor(key)
	b.SpineUnlock()
	if c.SpineKey() == "" {
		return nil, &contract.No{Reason: tool + " conversation unknown to this connector (only spawned ones are tracked)"}
	}
	if c.SpineTerminated() {
		return nil, &contract.No{Reason: tool + " conversation ended by Odea"}
	}
	s := &contract.LocalSession{Tool: tool, Key: key, Folder: c.SpineFolder()}
	if ref.SessionID != nil {
		s.SessionID, s.WithSessionID = *ref.SessionID, true
	}
	return s, nil
}
