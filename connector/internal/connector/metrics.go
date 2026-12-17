// The sobriety of session sends: the measurement of a session (context,
// model, turn), and the pure rules that decide whether it is worth sending
// again to Odea.
package connector

import (
	"math"

	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
)

// Metrics: the measurement of a session (absent fields: nil).
type Metrics struct {
	Model       *string
	ContextUsed *int64
	ContextMax  *int64
	InTurn      *bool
	MeasuredAt  *string // when the value was taken (ISO)
	// Reasoning: the served reasoning level (ZCode), which the successor
	// of a session takes up.
	Reasoning *string
	// the nature of the value (fill, total — a total is not compared to a
	// window) and the said failure (state failed + reason): a failing
	// measurement shows instead of disappearing.
	Nature *string
	State  *string
	Reason *string
}

func (m *Metrics) empty() bool {
	return m == nil || (m.Model == nil && m.ContextUsed == nil && m.ContextMax == nil &&
		m.InTurn == nil && m.MeasuredAt == nil && m.Reasoning == nil &&
		m.Nature == nil && m.State == nil && m.Reason == nil)
}

// BoundReason: the failure sentence, kept short.
func BoundReason(r string) string {
	if len([]rune(r)) <= 200 {
		return r
	}
	return string([]rune(r)[:200]) + "…"
}

// View: the sent form, in the order of the Python.
func (m *Metrics) View() *pyjson.Object {
	o := pyjson.New()
	if m == nil {
		return o
	}
	if m.ContextUsed != nil {
		o.Set("context_used", *m.ContextUsed)
	}
	if m.ContextMax != nil {
		o.Set("context_max", *m.ContextMax)
	}
	if m.Model != nil {
		o.Set("model", *m.Model)
	}
	if m.InTurn != nil {
		o.Set("in_turn", *m.InTurn)
	}
	if m.MeasuredAt != nil {
		o.Set("measured_for", *m.MeasuredAt)
	}
	if m.Reasoning != nil {
		o.Set("reasoning", *m.Reasoning)
	}
	if m.Nature != nil {
		o.Set("nature", *m.Nature)
	}
	if m.State != nil {
		o.Set("state", *m.State)
	}
	if m.Reason != nil {
		o.Set("reason", *m.Reason)
	}
	return o
}

func egS(a, b *string) bool { return (a == nil) == (b == nil) && (a == nil || *a == *b) }

func egI(a, b *int64) bool { return (a == nil) == (b == nil) && (a == nil || *a == *b) }

func egB(a, b *bool) bool { return (a == nil) == (b == nil) && (a == nil || *a == *b) }

// MetricToSend follows `mesure_a_envoyer` (pure).
func MetricToSend(lastOne, fresh *Metrics, sinceS float64) bool {
	if fresh.empty() {
		return false
	}
	if lastOne.empty() {
		return true
	}
	if !egS(fresh.Model, lastOne.Model) || !egS(fresh.Reasoning, lastOne.Reasoning) || !egB(fresh.InTurn, lastOne.InTurn) ||
		!egI(fresh.ContextMax, lastOne.ContextMax) ||
		!egS(fresh.Nature, lastOne.Nature) || !egS(fresh.State, lastOne.State) ||
		!egS(fresh.Reason, lastOne.Reason) {
		return true
	}
	a, b := lastOne.ContextUsed, fresh.ContextUsed
	if (a == nil) != (b == nil) {
		return true
	}
	if a != nil {
		threshold := MetricAbsThreshold
		if fresh.ContextMax != nil && *fresh.ContextMax != 0 {
			threshold = MetricShareThreshold * float64(*fresh.ContextMax)
		}
		if math.Abs(float64(*b-*a)) >= threshold {
			return true
		}
	}
	return fresh.InTurn != nil && *fresh.InTurn && sinceS >= MetricReminderS
}

// Item: the element of an open session (`element`).
type Item struct {
	SessionID    any
	Tool         string
	Version      string
	Present      *pyjson.Object
	Missing      *pyjson.Object
	MissingKinds *pyjson.Object
	Metrics      *Metrics
	// Activity: sent apart, by PUT /api/v3/connector/activity.
	Activity *SessionActivity
}

// View: the sent form.
func (e *Item) View() *pyjson.Object {
	var v any
	if e.Version != "" {
		v = e.Version
	}
	o := pyjson.O("session_id", e.SessionID, "tool", e.Tool, "contract", contract.CONTRACT, "version", v,
		"present", e.Present, "missing", e.Missing)
	if e.MissingKinds != nil && len(e.MissingKinds.Keys()) > 0 {
		o.Set("missing_kinds", e.MissingKinds)
	}
	o.Set("metrics", e.Metrics.View())
	return o
}

// ToRepeat follows `a_redire` (pure).
func ToRepeat(lastOne *Item, fresh *Item, sinceS float64) bool {
	if lastOne == nil || sinceS >= RepeatS {
		return true
	}
	if pyjson.Dumps(lastOne.Present, -1) != pyjson.Dumps(fresh.Present, -1) ||
		pyjson.Dumps(lastOne.Missing, -1) != pyjson.Dumps(fresh.Missing, -1) ||
		pyjson.Dumps(lastOne.MissingKinds, -1) != pyjson.Dumps(fresh.MissingKinds, -1) ||
		lastOne.Version != fresh.Version {
		return true
	}
	if fresh.Metrics.empty() {
		return false
	}
	var before *Metrics
	if !lastOne.Metrics.empty() {
		before = lastOne.Metrics
	}
	return MetricToSend(before, fresh.Metrics, sinceS)
}
