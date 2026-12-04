package zcode

// The exhausted GLM plan.
//
// The Z.ai provider answers HTTP 429 with a business error that the CLI and the
// engine print on their standard error (measured on the machine's `.err` files):
//
// 	ProviderBusinessError: [1308][Usage limit reached for 5 hour. Your limit
// 	will reset at 2026-10-06 02:34:28][<request id>]
// 	  providerCode: '1308', … 'retry-after': '1999', … responseStatus: 429
//
// (and `[1310][Weekly/Monthly Limit Exhausted. …]` for the weekly or monthly
// limit). The announced time is that of China (UTC+8).
//
// The plan is common to the account: a plan error SUSPENDS the wake-ups of all
// ZCode conversations until the resume time. It is not a holding failure; messages
// stay in the box.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata" // Paris time everywhere, Windows included

	"agora/connector/internal/machine"
	"agora/connector/internal/state"
)

// The business codes of the exhausted plan: 5 hours, week or month.
var (
	planRe   = regexp.MustCompile(`(?:\[|providerCode:\s*'|"code"\s*:\s*"?)(1308|1310)\b`)
	resumeRe = regexp.MustCompile(`reset at (\d{4}-\d{2}-\d{2}[ T]\d{2}:\d{2}:\d{2})`)
	reRetry  = regexp.MustCompile(`(?i)retry-after['"]?\s*[:=]\s*['"]?(\d+)`)
)

// defaultPlanPause: an exhausted plan that does not announce its resume.
const defaultPlanPause = 10 * time.Minute

var (
	chinaZone = time.FixedZone("UTC+8", 8*3600)
	parisZone = func() *time.Location {
		l, err := time.LoadLocation("Europe/Paris")
		if err != nil {
			return time.Local
		}
		return l
	}()
)

// PlanResume: does the standard error carry an exhausted plan, and until when?
// Priority to the announced time (absolute: an old error left in a buffer extends
// nothing); otherwise `retry-after`; otherwise defaultPlanPause. An announced
// time already passed: a stale error, not an exhausted plan.
func PlanResume(output string, now time.Time) (time.Time, bool) {
	ms := planRe.FindAllStringIndex(output, -1)
	if len(ms) == 0 {
		return time.Time{}, false
	}
	// the last plan error, and what follows it (its headers)
	queue := output[ms[len(ms)-1][0]:]
	if m := resumeRe.FindStringSubmatch(queue); m != nil {
		t, err := time.ParseInLocation("2006-01-02 15:04:05", strings.Replace(m[1], "T", " ", 1), chinaZone)
		if err == nil {
			if !t.After(now) {
				return time.Time{}, false
			}
			return t, true
		}
	}
	if m := reRetry.FindStringSubmatch(queue); m != nil {
		if s, err := strconv.Atoi(m[1]); err == nil && s > 0 {
			return now.Add(time.Duration(s) * time.Second), true
		}
	}
	return now.Add(defaultPlanPause), true
}

// newFrom: what the standard error (a bounded, sliding buffer) gained since
// `avant`. Without a mark found again: the whole output.
func newFrom(before, after string) string {
	if strings.HasPrefix(after, before) {
		return after[len(before):]
	}
	marker := before
	if len(marker) > 256 {
		marker = marker[len(marker)-256:]
	}
	if marker != "" {
		if i := strings.LastIndex(after, marker); i >= 0 {
			return after[i+len(marker):]
		}
	}
	return after
}

// planSuspended: are wake-ups suspended by an exhausted plan?
func (z *ZCode) planSuspended() bool {
	z.lmu.Lock()
	defer z.lmu.Unlock()
	return time.Now().Before(z.planUntil)
}

// OnPlanExhausted: plugs in the callback called on a Z.ai 429.
func (z *ZCode) OnPlanExhausted(fn func(provider, window string, resumed time.Time, detail string)) {
	z.lmu.Lock()
	z.onPlan = fn
	z.lmu.Unlock()
}

// observePlan: if `sortie` carries an exhausted plan, suspend the wake-ups of
// all conversations until the resume (logged once per exhaustion) and warn Agora
// immediately. Returns true if it is an exhausted plan.
func (z *ZCode) observePlan(output string) bool {
	now := time.Now()
	resumed, ok := PlanResume(output, now)
	if !ok {
		return false
	}
	z.lmu.Lock()
	already := now.Before(z.planUntil)
	if resumed.After(z.planUntil) {
		z.planUntil = resumed
		z.persistPlan()
	}
	cb := z.onPlan
	z.lmu.Unlock()
	if !already {
		when := resumed.In(parisZone)
		text := when.Format("15:04")
		if when.Format("2006-01-02") != now.In(parisZone).Format("2006-01-02") {
			text = when.Format("02/01 15:04")
		}
		z.journal("GLM plan exhausted, resuming at %s (Paris)", text)
		if cb != nil {
			fen := "5h"
			if strings.Contains(output, "1310") {
				fen = "semaine"
			}
			cb("zai", fen, resumed, "429 Z.ai")
		}
	}
	return true
}

// -- the persisted suspension ----------------------------------------------------
//
// Without it, a restart of the connector (update, crash) forgot the suspension and
// made a new attempt against the exhausted plan. It lives next to the conversation
// table (zcode-lancees.json), in the same state directory, but in its own file: the
// table stays a JSON array that the previous version (automatic rollback of the
// update) can still read — a wrapping object would make it lose it.

const planFile = "zcode-forfait.json"

type planState struct {
	Until time.Time `json:"until"`
}

func (z *ZCode) planPath() string { return filepath.Join(z.stateDir, planFile) }

// persistPlan: lmu held.
func (z *ZCode) persistPlan() {
	b, err := json.Marshal(planState{Until: z.planUntil.UTC()})
	if err != nil {
		return
	}
	if err := machine.WriteAtomic(z.planPath(), b, 0o600); err != nil {
		z.journal("plan pause not persisted (%v)", err)
	}
}

// loadPlan: the suspension from before the restart, if it is still running
// (an expired suspension is ignored).
func (z *ZCode) loadPlan() {
	b, err := os.ReadFile(z.planPath())
	if err != nil {
		return
	}
	var e planState
	if state.Unmarshal(b, &e) != nil || !time.Now().Before(e.Until) {
		return
	}
	z.lmu.Lock()
	z.planUntil = e.Until
	z.lmu.Unlock()
	z.journal("GLM plan exhausted (paused before restart), resuming at %s (Paris)",
		e.Until.In(parisZone).Format("02/01 15:04"))
}
