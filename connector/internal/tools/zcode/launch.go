// Spawning a ZCode conversation on invitation, and waking it, like Claude; through
// a live engine.
//
//   - Start: the conversation is born HELD (hold.go) — a session of the
//     `zcode app-server` engine of its repository, its first turn (the welcome
//     instruction) through session/send.
//   - The wake-up (piloter, called by the delivery watch): the unread messages go
//     out in one turn through the engine; only one turn at a time, the messages
//     arriving during a turn are grouped for the next one.
//   - Holding only (a deliberate decision: no former mode kept "just in case"). A
//     failure — engine that does not start, send refused, engine dead in the middle
//     of a turn — is visible (log; for a spawn without a conversation: action
//     failed with its cause), keeps the messages in the box, and is retried on the
//     holding after the pause. Never a switch to another mode.
//   - Exhausted GLM plan (plan.go): the wake-ups of all conversations wait for
//     the resume time; neither failure nor loss.
//   - No guard against a second process on the conversation (desktop, TUI): a
//     deliberate decision, the simplest first, as close as possible to Claude;
//     guard rails will come if a problem is proven.
//   - Finish: the session closed in its engine, the conversation marked ended
//     (Agora closes it on the "fait" response).
//
// Conversations opened by the user in the desktop application do not change: they
// are not in the table of spawned ones.
//
// Split by responsibility: this file holds the settings and the launchedConversation
// type. See hold.go (the live engine), plan.go (the exhausted plan),
// commands.go (the engine environment and the resume text, pure),
// conversations.go (the persisted table of spawned conversations), link.go
// (recognizing a conversation the connector created), turns.go (Start, Finish)
// and wake.go (the wake-up through delivery).
package zcode

import (
	"fmt"
	"time"
)

// adoptionTimeout: when re-adopting a turn in flight, this delay without an end event
// calls the local database to the rescue: if it says "not in a turn" → the messages
// go back into the box (the former orphan path); if "in a turn" → the wait goes on
// like that of an ordinary turn, until the event or the death of the engine. Above
// update.MaxTurnsWait (60 s): an installation happening during the wait would only
// see a turn in flight like any other. A setting: tests shorten it.
var adoptionTimeout = setting(90 * time.Second)

// Settings of spawn and wake-up.
const (
	launchedFile        = "zcode-lancees.json"
	enginesFile         = "zcode-moteurs.json" // the surviving detached engines
	enginesFolder       = "zcode-moteurs"      // their sockets and files, under the state
	instructionsFolder  = "zcode-consignes"    // the welcome instruction of a first turn in flight
	inProgressFolder    = "zcode-encours"      // the messages handed to a turn in progress
	promptMax           = 100 * 1024           // a command line argument stays under 128 KiB
	failurePause        = 15 * time.Second     // a holding failure: new attempt after this pause
	forgetAfter         = 7 * 24 * time.Hour
	resumeHeader        = "Agora messages arrived while you were idle (reply in their thread):"
	engineSocketTimeout = 10 * time.Second // the relay socket appears within this delay

	// automatic resume — on a resumable failure (provider stream cut, engine gone in the
	// middle of a turn), the holding restarts the engine (session/resume) and replays
	// the undelivered messages. BOUNDED: maxResumeAttempts resumes, spaced by
	// resumePauses (capped exponential backoff, logged on each failure); beyond that,
	// the conversation is abandoned to the operator, its reason stated in the thread.
	maxResumeAttempts = 3

	// (observed): "A prompt is already running for this session" means "wait", not
	// "failure" — the engine itself restarts a "retryable" cut prompt, the resume fell
	// into its window and burned its three attempts. This refusal is therefore NOT
	// counted: the resume comes back every busyPause as long as the current turn
	// runs, bounded by maxBusyWait (a real turn lasts 10 to 40 min); beyond that,
	// abandonment with a reason like the others.
	busyPause   = 20 * time.Second
	maxBusyWait = 45 * time.Minute
)

// resumePauses: the backoff before each resume — 15 s, 1 min, 5 min.
var resumePauses = [maxResumeAttempts]time.Duration{failurePause, time.Minute, 5 * time.Minute}

// resumePause: the backoff of the n-th resume (1..maxResumeAttempts).
func resumePause(n int) time.Duration {
	if n < 1 {
		n = 1
	}
	if n > len(resumePauses) {
		n = len(resumePauses)
	}
	return resumePauses[n-1]
}

// ZCode permission modes.
var zcodeModes = []string{"build", "edit", "plan", "yolo"}

// discardedEnv: what must not leak from the connector into an engine.
var discardedEnv = []string{"CLAUDECODE", "CLAUDE_CODE_", "CLAUDE_ENV_FILE", "AGORA_SESSION_", "AGORA_OFF",
	"ZCODE_SESSION_ID", "ZCODE_PROJECT_DIR"}

// journal: the service log, injected (z.Journal; nil: nothing).
func (z *ZCode) journal(format string, a ...any) {
	if z.Journal != nil {
		z.Journal("zcode : " + fmt.Sprintf(format, a...))
	}
}

// launchedConversation: a conversation the connector spawned.
type launchedConversation struct {
	Job    string `json:"job"`
	Key    string `json:"key,omitempty"`
	Folder string `json:"folder"`
	Mode   string `json:"mode"`
	Model  string `json:"model,omitempty"` // requested at spawn ("providerId/modelId")
	// the reasoning level requested at spawn ("": the engine default for the model).
	Reasoning  string   `json:"reasoning,omitempty"`
	Role       string   `json:"role,omitempty"`
	Ongoing    []string `json:"ongoing,omitempty"` // the messages handed to the turn in progress
	Turns      int      `json:"turns"`
	Hold       bool     `json:"hold,omitempty"` // live engine
	Terminated bool     `json:"terminated,omitempty"`
	LaunchedAt float64  `json:"launched_at"`
	// the number of the spawn action, which the session carries in its declaration
	// (StartWelcome).
	Action int64 `json:"action,omitempty"`

	// automatic resume abandoned — the conversation is left to the operator, the reason
	// is given to the deliverer (the polling), which detaches the session with it: Agora
	// says so in the threads. Persisted: a restart must not resurrect an abandoned
	// conversation.
	Abandoned     bool   `json:"abandoned,omitempty"`
	AbandonReason string `json:"abandon_reason,omitempty"`

	nextTry        time.Time
	resumeAttempts int // consecutive failures of the auto resume (one episode, in memory)
	// busySince: the start of the wait for a turn in progress ("prompt already
	// running"), zero when not waiting; in memory.
	busySince time.Time
	// FirstInFlight: the first held turn is flying (awaited in the background).
	// Persisted — a connector resumed in the middle of the first turn knows it and
	// re-adopts the turn of the detached engine.
	FirstInFlight bool `json:"first_in_flight,omitempty"`
	// FirstPID/FirstStart: the identity (pid + start time) of the engine carrying
	// the first turn, noted when it starts. A FirstInFlight read from disk is only
	// lowered if THAT engine is dead: never on a mere absence of watcher.
	FirstPID   int    `json:"first_pid,omitempty"`
	FirstStart string `json:"first_start,omitempty"`
	// followedFirst: THIS process watches the first turn (started here, or re-adopted
	// in a detached engine). Never persisted: a FirstInFlight read from disk without it
	// dates from a vanished connector (observed: the conversation deaf forever, the flag
	// never came down). recoverLostFirst settles it.
	followedFirst bool
	// firstWarned: "engine still alive, not re-adopted" is said once.
	firstWarned bool
}
