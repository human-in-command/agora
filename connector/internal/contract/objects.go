// The exchanged objects, field by field with the Python: the types carried
// by the contract between the connector, the adapters and Agora.
package contract

import "time"

// Installation: a tool found on this machine.
type Installation struct {
	Tool          string
	Binary        string
	Version       string
	SourceVersion string
	Compatibility Compatibility
}

// SessionRef: what Agora or the hook shim gives to find a session again
// (`session_id`, `session_key`, `pid`, `agent_type`). SessionID and PID are
// always integers in all the sites that build a SessionRef (never a string):
// `*int64`/`*int`, nil standing for absent — no `Avec*` flag, nil already
// says it.
type SessionRef struct {
	SessionID  *int64
	SessionKey string
	PID        *int
	AgentType  string
}

// LocalSession: a session of the tool, recognized in the local files.
// `Start` protects against the reuse of a PID. Empty values stand for None
// (PID 0, SessionID 0 with WithSessionID false).
type LocalSession struct {
	Tool      string
	Key       string
	PID       int
	Start     string
	Folder    string
	Version   string
	Socket    string
	Status    string
	SessionID int64
	// WithSessionID: SessionID is known (the Python: session_id not None).
	WithSessionID bool
}

// Context consumed, and the window if the tool knows it (0: unknown). `Le`:
// when the value was taken, ISO 8601 — empty: the tool does not say it (the
// age falls back on reception). `Nature` says what `Used` is — fill (what
// the model will see at the next turn, read at the source) or total (a sum
// of tokens that never goes down: estimate, exchange counter); a total is
// not compared to a window. `State`/`Reason` carry the failure of the read
// (echec: the exact sentence, bounded) — a session without a measurement is
// at last told apart from a failing measurement.
type Context struct {
	Used   int64
	Max    int64
	At     string
	Nature string // empty: fill (the old meaning)
	State  string // empty: implicit ok
	Reason string
}

// The natures and states of the measurement contract.
const (
	NatureFill       = "fill"
	NatureCumulative = "cumulative"
	FailureState     = "failed"
)

// Launch: what Agora asks to spawn.
type Launch struct {
	Folder      string
	Name        string
	Instruction string
	Role        string
	// Repository: the repository requested at spawn; empty for a spawn by folder
	// — the table gives it back to the session, which cannot read it in the
	// daemon's environment.
	Repository    string
	Permission    string
	RemoteControl bool
	Env           map[string]string
	Args          []string
	Binary        string
	// Model: the model requested at spawn, in the tool's dialect — already
	// validated against its catalogue by Agora and checked again by the
	// connector. Empty: the tool's default.
	Model string
	// Reasoning: the requested reasoning level (that of the session a
	// successor replaces), in the tool's dialect. Empty: the tool's default.
	// ZCode sets it with the model (its engine requires it); a tool that has
	// none ignores it.
	Reasoning string
	// Isolation: "worktree" when Agora asked for `--isolation worktree`;
	// empty: none, the session starts on the repository (the default).
	// Specific to claude-code; another tool ignores it (Agora refuses the
	// option for them).
	Isolation string
	// Thread, BriefMsg: the origin thread of the spawn (0: none, a successor)
	// and the message where the brief is dropped in full (0: none) — the
	// pointer of a first prompt whose brief is cut.
	Thread   int64
	BriefMsg int64
	// Action: the number of the spawn action; the session carries it at its
	// declaration, Agora attaches it as soon as it is declared. 0: unknown.
	Action int64
	// Provider, AccountKey, AccountType: the provider and account selected by
	// Agora for this launch (empty when not specified by the server).
	Provider    string
	AccountKey  string
	AccountType string
	// ColdStartMargin: extra startup grace when launching against a cold
	// endpoint (warm == false); zero when already warm or not applicable.
	ColdStartMargin time.Duration
}

// CatalogModel: an entry of a tool's model catalogue. ID in the tool's
// dialect ("claude-opus-5-5", "providerId/modelId"); Label short for the
// interface ("": the last segment of the identifier); Default: the model the
// tool serves without a choice — marked only when it is KNOWN from the tool
// (never guessed); Window: the context window of the model, read by the
// adapter at the tool's source — 0: the source says nothing.
type CatalogModel struct {
	ID      string
	Label   string
	Default bool
	Window  int
}

// LaunchedSession: what the adapter returns from a spawn.
type LaunchedSession struct {
	Job        string
	Name       string
	Via        string
	SessionKey string
	PID        int
	URL        string
	// Approval: what the tool had to set in order to spawn ("dossier
	// approuvé pour Claude Code : <path>"); empty otherwise.
	Approval string
}

// LocalAccountStatus holds live capacity and readiness metadata reported by a
// local OpenAI-compatible inference server (or similar slot-based provider).
type LocalAccountStatus struct {
	Available      bool
	Status         string // "ready", "busy", "offline"
	Warm           *bool
	MaxSlots       *int
	UsedSlots      *int
	AvailableSlots *int
}

// LocalAccount: an account of a provider. `Conf` only carries paths or
// variable names, never a secret value, and does not leave the machine.
type LocalAccount struct {
	Provider    string
	Label       string
	Type        string
	BillingTier string
	Tools       []string
	Conf        map[string]any
	// Models: optional per-account model catalog reported directly by the
	// provider (for example, a local OpenAI-compatible server's /status).
	Models []CatalogModel
	// LocalStatus: optional live readiness and slot capacity metadata.
	LocalStatus *LocalAccountStatus
	// ColdStartMargin: optional extra startup margin when LocalStatus.Warm is false.
	ColdStartMargin time.Duration
}

// Quota window: `5h`, `semaine`, `solde <currency>`, optionally scoped to a
// model family (`""` for account-wide limits).
type Window struct {
	Scope       string
	Window      string
	Utilization float64
	ResetAt     string
}

// Quotas: figures only.
type Quotas struct {
	Windows     []Window
	Plan        string
	Reliability string
}

// Signal: what the hook shim passes to the service (`start`, `pause`…),
// and what the deliverer keeps of a served session (messaging token
// included: never logged). A struct (the protocol has a closed set of
// fields, taken from the Python's `SignalFields`/`ChampsAccueil`); the
// `Avec*` fields tell a transmitted field apart from its zero value (`pid`,
// `boite` and `signe_le` carry this nuance on the Python side: None ≠
// 0/false). `View` serializes for the wire (socket, `etat/livraisons.json`);
// `SignalDe` reads back a decoded JSON value (received request, or state
// resumed from disk).
type Signal struct {
	Tool            string
	SessionID       int64
	WithSessionID   bool
	Key             string
	PID             int
	WithPID         bool
	Socket          string
	Token           string
	Mode            string
	Name            string
	Repository      string
	Cwd             string
	Remote          string
	RepoRoot        string
	Access          string
	Source          string
	Role            string
	Shell           string
	Inbox           bool
	WithInbox       bool
	SignalledAt     float64
	WithSignalledAt bool
	LiveWatch       bool
	// Action: the number of the spawn action the session is born from, when
	// the connector knows it; 0 otherwise. Job: the Claude Code job
	// (`CLAUDE_JOB_DIR`), from which the `claude` hook shim draws it.
	Action int64
	Job    string
}

// PermissionRequest: a permission the tool is waiting for, as the hook shim
// passes it to the machine's service, then the service to Agora (`PUT
// /api/v3/connector/permissions`). `Input`: the tool's input (JSON), 64 KiB at most
// — cut beyond (`InputTruncated`), the fingerprint remaining that of the whole
// input.
type PermissionRequest struct {
	Tool           string // Agora's tool (claude-code)
	Key            string // the tool's session key
	RequestID      string
	ToolName       string // Bash, Edit…
	Input          string
	InputTruncated bool
	InputSHA256    string
	Options        []string
	Since          string
	ExpiresAt      string
}

// View: the JSON form passed over the local socket.
func (d PermissionRequest) View() map[string]any {
	opts := make([]any, len(d.Options))
	for i, o := range d.Options {
		opts[i] = o
	}
	return map[string]any{"tool": d.Tool, "key": d.Key, "request_id": d.RequestID,
		"tool_name": d.ToolName, "input": d.Input, "input_truncated": d.InputTruncated,
		"input_sha256": d.InputSHA256, "options": opts, "since": d.Since, "expires_on": d.ExpiresAt}
}

// View: the JSON form of the signal, optional fields omitted when they are
// not transmitted (as the original map only carried the set keys).
func (s Signal) View() map[string]any {
	o := map[string]any{"tool": s.Tool, "key": s.Key}
	if s.WithSessionID {
		o["session_id"] = s.SessionID
	}
	if s.WithPID {
		o["pid"] = s.PID
	}
	for _, kv := range []struct{ k, v string }{
		{"socket", s.Socket}, {"token", s.Token}, {"mode", s.Mode}, {"name", s.Name},
		{"repository", s.Repository}, {"cwd", s.Cwd}, {"access", AccessToWire(s.Access)}, {"source", s.Source},
		{"role", s.Role}, {"shell", s.Shell},
	} {
		if kv.v != "" {
			o[kv.k] = kv.v
		}
	}
	if s.WithInbox {
		o["mailbox"] = s.Inbox
	}
	if s.WithSignalledAt {
		o["signalled_at"] = s.SignalledAt
	}
	if s.LiveWatch {
		o["live_watch"] = s.LiveWatch
	}
	if s.Action > 0 {
		o["action"] = s.Action
	}
	if s.Job != "" {
		o["job"] = s.Job
	}
	return o
}

// Delivery: the channel of a session the connector delivers to
// (`agora_contrat.Livraison`). `msg` carries at least `id` (the number of
// the message, or nil for a notice from the connector), and `fil` (its
// thread: the pointer of a cut message). Error of Deliver: *Failure.
type Delivery interface {
	Deliver(text string, msg map[string]any) error
	// Pulse: is the session still alive? (alive, why, endDecided).
	// endDecided: the end comes from a decision taken BEFORE this pulse (for
	// example agora/session.terminate already set) — not from a death
	// observed on its side. Ignored when alive; reporting the action that
	// decided the end already detaches the session on the server side, so
	// the pulse must not detach it a second time (a race on the order of
	// lines): only true when alive is false AND that is the case.
	Pulse() (bool, string, bool)
	// Refresh: the hook shim says the session again (resumption,
	// compaction, prompt).
	Refresh(sig Signal)
	// Detail: how it is delivered, one line without secret.
	Detail() string
	// SessionID: the Agora number of the session (0: unknown).
	SessionID() int64
	Close() error
}

// Entered: optional, the messages that ACTUALLY entered the session since
// the last call (a tool that acknowledges at entry: ZCode).
type Entered interface{ Entered() []string }

// CurrentTurn: optional, is the session busy with a turn the connector
// started and which holds its messages on the machine (Claude Code: `claude
// --resume -p`)? `tour` tells it apart from another turn (one ⏳ line per
// turn), `depuis` says when it started.
type CurrentTurn interface {
	CurrentTurn() (turn string, since time.Time, ok bool)
}

// BlockableDelivery: optional, delivery can be blocked by a permanent
// refusal of a guard. Blockage returns the reason, "" if nothing blocks; the
// stream says it to Agora (field `bloque`).
type BlockableDelivery interface {
	Blockage() string
}

// SignalledAt: optional, the last sign of life of the session (Unix seconds),
// kept in the state for resumption (ZCode).
type SignalledAt interface{ SignalledAt() float64 }

// DeliveryProperties: optional, the delivery attributes of the tool
// (`ecoute`, `ack_a_l_entree`, `pied_reponse` of the Python); without it:
// true, false, false (the Python's defaults; Claude Code implements it,
// footer included, like all the tools that deliver).
//   - Listening: dropping off proves the session is listening (the stream counts as wait and pulse); ZCode: no, it is its watch;
//   - AckOnInput: the acknowledgement waits for the actual entry (Entered), not the drop-off;
//   - ReplyFooter: each dropped message carries the reply instruction.
type DeliveryProperties interface {
	Listening() bool
	AckOnInput() bool
	ReplyFooter() bool
}

// Properties: the delivery attributes of a tool (the Python's defaults).
func Properties(o any) (listening, ackOnInput, replyFooter bool) {
	if p, ok := o.(DeliveryProperties); ok {
		return p.Listening(), p.AckOnInput(), p.ReplyFooter()
	}
	return true, false, false
}
