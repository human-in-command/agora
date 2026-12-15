package gemini

import (
	"os"
	"strconv"
	"time"

	"agora/connector/internal/incidents"
)

// defaultACPTurnIdleTimeout: an in-flight `session/prompt` that shows no ACP
// progress, no transcript advance, for this long is a zombie turn: the busy
// state is cleared so delivery resumes instead of freezing forever.
const defaultACPTurnIdleTimeout = 30 * time.Minute

// isACPTurnStalled is pure: it reports whether the newest proof of life among
// the turn start, the last ACP notification, and the transcript modification
// (only when the transcript actually advanced past the turn) is older than
// timeout.
func isACPTurnStalled(now, turnSince, lastProgress, transcriptMod time.Time, transcriptAdvanced bool, timeout time.Duration) bool {
	if timeout <= 0 {
		return false
	}
	latest := newest(turnSince, lastProgress)
	if transcriptAdvanced {
		latest = newest(latest, transcriptMod)
	}
	if latest.IsZero() {
		return false
	}
	return now.Sub(latest) > timeout
}

func newest(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// acpTurnSnapshot: the state of an in-flight ACP turn read under Agent.mu.
type acpTurnSnapshot struct {
	inTurn       bool
	conv         string
	code         string
	promptID     int64
	stepBefore   int
	turnSince    string
	lastProgress time.Time
}

// acpTurnSnapshotOf reads the turn state of c under the agent lock, including
// the engine's last usage_update as ACP progress proof (LastContext).
func (a *Agent) acpTurnSnapshotOf(c *conversation) acpTurnSnapshot {
	a.mu.Lock()
	defer a.mu.Unlock()
	s := acpTurnSnapshot{
		inTurn:     c.inACPTurn && !c.Terminated && !c.awaitsFirst,
		conv:       c.Conversation,
		code:       c.Code,
		promptID:   c.promptIDACP,
		stepBefore: c.acpStepBefore,
		turnSince:  c.TurnSince,
	}
	if s.inTurn && c.acp != nil {
		if used, at := c.acp.LastContext(); used > 0 {
			if t, err := time.Parse(time.RFC3339Nano, at); err == nil {
				s.lastProgress = t
			}
		}
	}
	return s
}

// transcriptProgressOf: the transcript modification time of conv and whether
// the transcript holds a step past stepBefore (the turn advanced it).
func (a *Agent) transcriptProgressOf(conv string, stepBefore int) (mod time.Time, advanced bool) {
	path := a.transcriptPath(conv)
	if path == "" {
		return time.Time{}, false
	}
	st, err := os.Stat(path)
	if err != nil {
		return time.Time{}, false
	}
	if _, _, lastStep, known := TranscriptActivityAndStep(readQueue(path, 128<<10)); known && lastStep > stepBefore {
		advanced = true
	}
	return st.ModTime(), advanced
}

// expireStalledACPTurn clears a zombie ACP turn of conversation c: a turn whose
// session/prompt never returned and whose transcript stopped advancing. It
// returns true when the turn was expired (the caller must then treat the
// conversation as not busy). The incident is reported at most once per prompt.
func (a *Agent) expireStalledACPTurn(c *conversation) bool {
	if c == nil {
		return false
	}
	s := a.acpTurnSnapshotOf(c)
	if !s.inTurn || s.conv == "" {
		return false
	}
	var turnSince time.Time
	if t, err := time.Parse(time.RFC3339Nano, s.turnSince); err == nil {
		turnSince = t
	}
	transcriptMod, transcriptAdvanced := a.transcriptProgressOf(s.conv, s.stepBefore)
	timeout := a.acpTurnIdleTimeout
	if timeout <= 0 {
		timeout = defaultACPTurnIdleTimeout
	}
	if !isACPTurnStalled(a.now(), turnSince, s.lastProgress, transcriptMod, transcriptAdvanced, timeout) {
		return false
	}

	now := a.now()
	a.mu.Lock()
	// A new prompt may have replaced the stalled one while the transcript was
	// read unlocked: only expire the turn we measured.
	if !c.inACPTurn || c.Terminated || c.promptIDACP != s.promptID {
		a.mu.Unlock()
		return false
	}
	c.inACPTurn = false
	c.TurnEnd = now.UTC().Format(time.RFC3339Nano)
	if c.ACPRelay != nil {
		c.ACPRelay.InFlightTurn = false
	}
	alreadyReported := c.stalledPromptID == s.promptID
	c.stalledPromptID = s.promptID
	a.mu.Unlock()
	if alreadyReported {
		return true
	}
	stalledSince := newest(turnSince, s.lastProgress)
	if transcriptAdvanced {
		stalledSince = newest(stalledSince, transcriptMod)
	}
	mins := int(now.Sub(stalledSince) / time.Minute)
	incidents.Report(incidents.Incident{
		Kind:        incidents.KindSessionStuck,
		Severity:    incidents.SeverityError,
		SessionCode: s.code,
		Tool:        "gemini",
		Message:     "gemini ACP turn stalled with no progress for " + strconv.Itoa(mins) + "m",
		Details: map[string]any{
			"reason":          "acp_turn_timeout",
			"stalled_minutes": mins,
			"prompt_id":       s.promptID,
			"timeout_minutes": int(timeout / time.Minute),
		},
		OccurredAt: now.UTC().Format(time.RFC3339Nano),
	})
	return true
}
