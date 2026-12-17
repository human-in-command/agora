package turnspine

// Record: the state of a turn-based adapter's conversation, EMBEDDED by each
// adapter's conversation (pi adds thinking/tokens, dsh dsh_session_id/
// last_phase/tokens). Same JSON tags for every tool: a state file written by
// an older connector is read and written back identical. Its accessors exist
// once, here, nil-safe (a typed nil in an interface is not nil).

import "time"

// Record: one conversation of a turn-based adapter.
type Record struct {
	Key           string     `json:"key"`
	Job           string     `json:"job"`
	Folder        string     `json:"folder"`
	Repository    string     `json:"repository,omitempty"`
	Role          string     `json:"role,omitempty"`
	Provider      string     `json:"provider,omitempty"`    // the Odea provider chosen at spawn (LocalProvider on a local subscription)
	AccountKey    string     `json:"account_key,omitempty"` // the account chosen at spawn (multi-account tools; "" on single-account ones)
	AccountType   string     `json:"account_type,omitempty"`
	Model         string     `json:"model,omitempty"`      // requested at spawn
	TurnModel     string     `json:"turn_model,omitempty"` // what the session really ran on
	SID           int64      `json:"session_id,omitempty"`
	Code          string     `json:"code,omitempty"`
	TurnSince     string     `json:"turn_since,omitempty"`
	TurnEnd       string     `json:"turn_end,omitempty"`
	Persisted     *Persisted `json:"persisted_turn,omitempty"`
	ToAcknowledge []string   `json:"to_acknowledge,omitempty"`
	LastTool      string     `json:"last_tool,omitempty"`
	Terminated    bool       `json:"terminated,omitempty"`

	// FirstDone: closed once when the first turn has been folded in (runtime).
	FirstDone chan struct{} `json:"-"`

	// runtime, not serialized
	turn          Turn
	awaitsFirst   bool
	firstSignaled bool
}

// NewRecord: a fresh record for a spawn — FirstDone is armed (the spawn
// sets awaitsFirst through SetSpineAwaitsFirst).
func NewRecord(key, job, folder, repository, role, model string) Record {
	return Record{
		Key: key, Job: job, Folder: folder, Repository: repository, Role: role, Model: model,
		FirstDone: make(chan struct{}),
	}
}

// SignalFirstDone: closes FirstDone once (the caller must hold the lock).
func (r *Record) SignalFirstDone() {
	if r == nil || r.FirstDone == nil || r.firstSignaled {
		return
	}
	r.firstSignaled = true
	close(r.FirstDone)
}

func (r *Record) SpineKey() string {
	if r == nil {
		return ""
	}
	if r.Key != "" {
		return r.Key
	}
	return r.Job
}

func (r *Record) SpineName() string {
	if r == nil {
		return ""
	}
	if r.Job != "" {
		return r.Job
	}
	return r.Key
}

func (r *Record) SpineTerminated() bool { return r == nil || r.Terminated }

func (r *Record) SetSpineTerminated(v bool) {
	if r == nil {
		return
	}
	r.Terminated = v
}

func (r *Record) SpineTurn() Turn {
	if r == nil {
		return nil
	}
	return r.turn
}

func (r *Record) SetSpineTurn(t Turn) {
	if r == nil {
		return
	}
	r.turn = t
}

func (r *Record) SpinePersisted() *Persisted {
	if r == nil {
		return nil
	}
	return r.Persisted
}

func (r *Record) SetSpinePersisted(p *Persisted) {
	if r == nil {
		return
	}
	r.Persisted = p
}

func (r *Record) SpineAwaitsFirst() bool { return r != nil && r.awaitsFirst }

func (r *Record) SetSpineAwaitsFirst(v bool) {
	if r == nil {
		return
	}
	r.awaitsFirst = v
}

func (r *Record) SetSpineTurnSince(s string) {
	if r == nil {
		return
	}
	r.TurnSince = s
}

func (r *Record) SetSpineTurnEnd(s string) {
	if r == nil {
		return
	}
	r.TurnEnd = s
}

func (r *Record) SpineTurnSince() string {
	if r == nil {
		return ""
	}
	return r.TurnSince
}

func (r *Record) SpineAcks() []string {
	if r == nil {
		return nil
	}
	return r.ToAcknowledge
}

func (r *Record) SetSpineAcks(ids []string) {
	if r == nil {
		return
	}
	r.ToAcknowledge = ids
}

func (r *Record) SpineJob() string {
	if r == nil {
		return ""
	}
	return r.Job
}

func (r *Record) SpineFolder() string {
	if r == nil {
		return ""
	}
	return r.Folder
}

func (r *Record) SpineRepository() string {
	if r == nil {
		return ""
	}
	return r.Repository
}

func (r *Record) SpineRole() string {
	if r == nil {
		return ""
	}
	return r.Role
}

func (r *Record) SpineProvider() string {
	if r == nil {
		return ""
	}
	return r.Provider
}

func (r *Record) SetSpineProvider(p string) {
	if r == nil {
		return
	}
	r.Provider = p
}

func (r *Record) SpineAccountKey() string {
	if r == nil {
		return ""
	}
	return r.AccountKey
}

func (r *Record) SetSpineAccountKey(k string) {
	if r == nil {
		return
	}
	r.AccountKey = k
}

func (r *Record) SpineAccountType() string {
	if r == nil {
		return ""
	}
	return r.AccountType
}

func (r *Record) SetSpineAccountType(t string) {
	if r == nil {
		return
	}
	r.AccountType = t
}

func (r *Record) SpineSID() int64 {
	if r == nil {
		return 0
	}
	return r.SID
}

func (r *Record) SetSpineSID(v int64) {
	if r == nil {
		return
	}
	r.SID = v
}

func (r *Record) SpineCode() string {
	if r == nil {
		return ""
	}
	return r.Code
}

func (r *Record) SetSpineCode(v string) {
	if r == nil {
		return
	}
	r.Code = v
}

func (r *Record) SpineLastTool() string {
	if r == nil {
		return ""
	}
	return r.LastTool
}

func (r *Record) SetSpineLastTool(v string) {
	if r == nil {
		return
	}
	r.LastTool = v
}

// NowISO: the timestamp format of the persisted turn times.
func NowISO() string { return time.Now().UTC().Format("2006-01-02T15:04:05.000000Z") }
