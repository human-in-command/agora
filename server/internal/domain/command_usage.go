package domain

import (
	"math"
	"regexp"
	"sort"
	"time"
)

// Outcomes of a command an agent ran. A refusal is Agora doing its work (a
// guardrail, a missing right) and is no failure.
const (
	CommandOutcomeOK      = "ok"
	CommandOutcomeRefused = "refused"
	CommandOutcomeError   = "error"

	// MaxCommandUsageBatch is the number of totals accepted in one request.
	MaxCommandUsageBatch = 500

	maxCommandUses      = 100_000
	maxCommandLeMS      = 600_000
	commandTopErrors    = 3
	commandErrorUnnamed = "other"
)

var commandSlugRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// CommandUsageTotal is a total reported by a connector. SessionID only serves
// to find the agent.
type CommandUsageTotal struct {
	SessionID int64
	Command   string
	Outcome   string
	Error     string
	LeMS      int
	Uses      int64
}

// NormalizeCommandUsage keeps the totals that can be stored: names that are
// plain slugs (never a free text), a known outcome, bounded numbers.
func NormalizeCommandUsage(in []CommandUsageTotal) []CommandUsageTotal {
	out := make([]CommandUsageTotal, 0, min(len(in), MaxCommandUsageBatch))
	for _, t := range in {
		if len(out) == MaxCommandUsageBatch {
			break
		}
		if !commandSlugRE.MatchString(t.Command) || t.Uses <= 0 || t.LeMS <= 0 {
			continue
		}
		switch t.Outcome {
		case CommandOutcomeOK:
			t.Error = ""
		case CommandOutcomeRefused, CommandOutcomeError:
			if !commandSlugRE.MatchString(t.Error) {
				t.Error = commandErrorUnnamed
			}
		default:
			continue
		}
		t.SessionID = maxInt64(0, t.SessionID)
		t.Uses = clampInt64(t.Uses, 1, maxCommandUses)
		t.LeMS = int(clampInt64(int64(t.LeMS), 1, maxCommandLeMS))
		out = append(out, t)
	}
	return out
}

// CommandUsageSince returns the first day of a window of `days` days that ends
// today (UTC).
func CommandUsageSince(now time.Time, days int) time.Time {
	y, m, d := now.UTC().Date()
	return time.Date(y, m, d-days+1, 0, 0, 0, 0, time.UTC)
}

// CommandUsageCount is a stored total of a window, for one command.
type CommandUsageCount struct {
	Command string
	Outcome string
	Error   string
	LeMS    int
	Uses    int64
}

// CommandAgentCount is a stored total of a window, for one agent.
type CommandAgentCount struct {
	AgentID     int64
	OwnerUserID int64
	AgentHandle string
	Outcome     string
	Uses        int64
}

// CommandUsageTotals counts uses by outcome. FailureRate is the share of
// errors (nil without any use); refusals do not raise it.
type CommandUsageTotals struct {
	Uses        int64    `json:"uses"`
	Refused     int64    `json:"refused"`
	Errors      int64    `json:"errors"`
	FailureRate *float64 `json:"failure_rate"`
}

func (t *CommandUsageTotals) add(outcome string, uses int64) {
	t.Uses += uses
	switch outcome {
	case CommandOutcomeRefused:
		t.Refused += uses
	case CommandOutcomeError:
		t.Errors += uses
	}
}

func (t *CommandUsageTotals) computeRate() {
	if t.Uses > 0 {
		r := math.Round(float64(t.Errors)/float64(t.Uses)*10000) / 10000
		t.FailureRate = &r
	}
}

// CommandError is an error of a command and how often it came.
type CommandError struct {
	Error string `json:"error"`
	Uses  int64  `json:"uses"`
}

// CommandStats is one command over a window. The durations are those of the
// runs that worked, as upper bounds of their class (nil without any).
type CommandStats struct {
	Command string `json:"command"`
	CommandUsageTotals
	TopErrors []CommandError `json:"top_errors"`
	P50MS     *int           `json:"p50_ms"`
	P95MS     *int           `json:"p95_ms"`
}

// CommandAgentStats is one agent over a window.
type CommandAgentStats struct {
	AgentID     int64  `json:"agent_id"`
	OwnerUserID int64  `json:"-"`
	AgentHandle string `json:"agent_handle"`
	CommandUsageTotals
}

// CommandUsageWindow is the use of the agora command over a window.
type CommandUsageWindow struct {
	Days      int                 `json:"days"`
	Totals    CommandUsageTotals  `json:"totals"`
	ByCommand []CommandStats      `json:"by_command"`
	ByAgent   []CommandAgentStats `json:"by_agent"`
}

// CommandUsageReport is the `commands` block of
// GET /api/v3/admin/telemetry/functional.
type CommandUsageReport struct {
	Window7d  CommandUsageWindow `json:"window_7d"`
	Window30d CommandUsageWindow `json:"window_30d"`
}

// durationQuantile returns the smallest class bound that covers the share q of
// the runs, or nil without any run.
func durationQuantile(byBound map[int]int64, q float64) *int {
	bounds := make([]int, 0, len(byBound))
	var total int64
	for b, n := range byBound {
		bounds = append(bounds, b)
		total += n
	}
	sort.Ints(bounds)
	var seen int64
	for _, b := range bounds {
		seen += byBound[b]
		if float64(seen) >= q*float64(total) {
			found := b
			return &found
		}
	}
	return nil
}

func topCommandErrors(byError map[string]int64) []CommandError {
	out := make([]CommandError, 0, len(byError))
	for e, n := range byError {
		out = append(out, CommandError{e, n})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Uses != out[j].Uses {
			return out[i].Uses > out[j].Uses
		}
		return out[i].Error < out[j].Error
	})
	return out[:min(len(out), commandTopErrors)]
}

// BuildCommandUsageWindow aggregates the stored totals of a window: commands
// and agents, the most used first.
func BuildCommandUsageWindow(days int, commands []CommandUsageCount, agents []CommandAgentCount) CommandUsageWindow {
	out := CommandUsageWindow{Days: days, ByCommand: []CommandStats{}, ByAgent: []CommandAgentStats{}}

	type tally struct {
		totals    CommandUsageTotals
		errors    map[string]int64
		durations map[int]int64
	}
	tallies := map[string]*tally{}
	for _, c := range commands {
		t := tallies[c.Command]
		if t == nil {
			t = &tally{errors: map[string]int64{}, durations: map[int]int64{}}
			tallies[c.Command] = t
		}
		t.totals.add(c.Outcome, c.Uses)
		out.Totals.add(c.Outcome, c.Uses)
		switch c.Outcome {
		case CommandOutcomeOK:
			t.durations[c.LeMS] += c.Uses
		case CommandOutcomeError:
			t.errors[c.Error] += c.Uses
		}
	}
	out.Totals.computeRate()
	for name, t := range tallies {
		t.totals.computeRate()
		out.ByCommand = append(out.ByCommand, CommandStats{
			Command:            name,
			CommandUsageTotals: t.totals,
			TopErrors:          topCommandErrors(t.errors),
			P50MS:              durationQuantile(t.durations, 0.50),
			P95MS:              durationQuantile(t.durations, 0.95),
		})
	}
	sort.Slice(out.ByCommand, func(i, j int) bool {
		a, b := out.ByCommand[i], out.ByCommand[j]
		if a.Uses != b.Uses {
			return a.Uses > b.Uses
		}
		return a.Command < b.Command
	})

	byAgent := map[int64]*CommandAgentStats{}
	for _, c := range agents {
		a := byAgent[c.AgentID]
		if a == nil {
			a = &CommandAgentStats{AgentID: c.AgentID, OwnerUserID: c.OwnerUserID, AgentHandle: c.AgentHandle}
			byAgent[c.AgentID] = a
		}
		a.add(c.Outcome, c.Uses)
	}
	for _, a := range byAgent {
		a.computeRate()
		out.ByAgent = append(out.ByAgent, *a)
	}
	sort.Slice(out.ByAgent, func(i, j int) bool {
		a, b := out.ByAgent[i], out.ByAgent[j]
		if a.Uses != b.Uses {
			return a.Uses > b.Uses
		}
		return a.AgentID < b.AgentID
	})
	return out
}
