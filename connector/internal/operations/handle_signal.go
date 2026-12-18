package operations

import (
	"errors"
	"fmt"
	"math"

	"agora/connector/internal/contract"
	"agora/connector/internal/grammar"
	"agora/connector/internal/local"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/words"
)

func (sv *Service) signal(name string, f Signal, sig any, pid int, aPID bool) (out *pyjson.Object) {
	defer func() {
		if r := recover(); r != nil {
			sv.journal(fmt.Sprintf("signal %s: error %T", name, r))
			out = sv.rep(grammar.REFUSAL, fmt.Sprintf("refusal connector_error: %T in the signal \"%s\"", r, name), nil)
		}
	}()
	r, err := f(sig, pid, aPID)
	if err != nil {
		sv.journal(fmt.Sprintf("signal %s: error %s", name, typeLabel(err)))
		return sv.rep(grammar.REFUSAL, "refusal connector_error: "+typeLabel(err)+" in the signal \""+name+"\"", nil)
	}
	if r == nil {
		r = pyjson.New()
	}
	code := grammar.REFUSAL
	if n, ok := pyjson.IntValue(r.Get("code")); ok && !isBool(r.Get("code")) {
		code = n
	}
	output := ""
	if r.Has("output") {
		output = pyjson.Str(r.Get("output"))
	}
	out = sv.rep(code, output, nil)
	for _, k := range r.Keys() {
		if k != "code" && k != "output" {
			out.Set(k, r.Get(k))
		}
	}
	return out
}

func isBool(v any) bool { _, ok := v.(bool); return ok }

func pidText(pid int, aPID bool) string {
	if !aPID {
		return "None"
	}
	return fmt.Sprint(pid)
}

func usageLine(err error) string {
	var had *grammar.UsageError
	if errors.As(err, &had) {
		return had.Line()
	}
	return "usage: " + err.Error() + " → odea help"
}

func sortedList(m map[string]Signal) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j] < out[j-1]; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

// localMetricOf: when the Odea server has not yet received the first
// periodic reading of a freshly started session, queries the machine's local
// adapter directly (`contract.ReadsContext`) to serve its share of context
// right away if it already exists, or to say that it is only waiting for the
// first step (`canMeasure = true`).
func (sv *Service) localMetricOf(ident *local.Identification) (bool, *pyjson.Object) {
	if ident == nil || ident.AgentType == "" {
		return false, nil
	}
	var tool contract.Tool
	for _, o := range sv.Tools {
		if o.Name() == ident.AgentType {
			tool = o
			break
		}
	}
	lc, ok := tool.(contract.ReadsContext)
	if !ok {
		return false, nil
	}
	line, err := sv.sessionLine(ident.SessionID)
	if err != nil {
		return true, nil
	}
	if line == nil {
		return true, nil
	}
	sl := localSessionOf(tool, ident, line)
	if sl == nil {
		return false, nil
	}
	if lc.ReadContextCondition(sl) != "" {
		return false, nil
	}
	cx, err := lc.ReadContext(sl)
	if err != nil {
		return true, pyjson.O("state", words.Wire(words.MetricState, contract.FailureState), "reason", err.Error())
	}
	if cx == nil {
		return true, nil
	}
	if cx.State == contract.FailureState {
		return true, pyjson.O("state", words.Wire(words.MetricState, contract.FailureState), "reason", cx.Reason)
	}
	if cx.Used <= 0 {
		return true, nil
	}
	return true, contextMetric(tool, cx, sl)
}

// sessionLine: the line of the session in the list served to this machine, re-read
// once if it is not in the cached list. Nil when the session is unknown.
func (sv *Service) sessionLine(sessionID int64) (*pyjson.Object, error) {
	sessions, err := sv.Sessions(FreshSessionsS)
	if err != nil {
		return nil, err
	}
	if line := lineOfSession(sessions, sessionID); line != nil {
		return line, nil
	}
	if sessions, err = sv.Sessions(SessionsRereadS); err == nil {
		return lineOfSession(sessions, sessionID), nil
	}
	return nil, nil
}

func lineOfSession(sessions []*pyjson.Object, sessionID int64) *pyjson.Object {
	for _, s := range sessions {
		if n, ok := pyjson.Int(s.Get("session_id")); ok && n == sessionID {
			return s
		}
	}
	return nil
}

// localSessionOf: the tool's local session for the line; nil when it knows none.
func localSessionOf(tool contract.Tool, ident *local.Identification, line *pyjson.Object) *contract.LocalSession {
	key, _ := line.Get("session_key").(string)
	sid := ident.SessionID
	ref := contract.SessionRef{SessionKey: key, AgentType: ident.AgentType, SessionID: &sid}
	if n, ok := pyjson.IntValue(line.Get("pid")); ok {
		p := n
		ref.PID = &p
	}
	var sl *contract.LocalSession
	var no *contract.No
	if ro, ok := tool.(contract.OpenableRegistry); ok {
		sl, no = ro.LocalSessionWithRegistry(ref, ro.OpenRegistry())
	} else {
		sl, no = tool.LocalSession(ref)
	}
	if no != nil || sl == nil {
		return nil
	}
	return sl
}

// contextMetric: the context reading served for a session whose context fill is known.
func contextMetric(tool contract.Tool, cx *contract.Context, sl *contract.LocalSession) *pyjson.Object {
	out := pyjson.O("context_used", cx.Used)
	if cx.Nature != "" {
		out.Set("nature", words.Wire(words.MetricNature, string(cx.Nature)))
	}
	var model string
	if lm, ok := tool.(contract.ReadsModel); ok && lm.ReadModelCondition(sl) == "" {
		model, _ = lm.ReadModel(sl)
		if model != "" {
			out.Set("model", model)
		}
	}
	window := cx.Max
	if window <= 0 && model != "" {
		if cm, ok := tool.(contract.ModelCatalog); ok {
			for _, mc := range cm.CatalogModels() {
				if mc.ID == model && mc.Window > 0 {
					window = int64(mc.Window)
					break
				}
			}
		}
	}
	if window > 0 {
		out.Set("context_max", window)
		if cx.Nature != contract.NatureCumulative {
			pct := int64(math.Round(float64(cx.Used) * 100.0 / float64(window)))
			out.Set("percent", pct)
		}
	}
	return out
}
