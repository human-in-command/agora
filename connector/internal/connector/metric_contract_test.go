package connector

// The measurement contract goes through `mesurer` — the nature leaves with
// the value (fill, total), and the read failure becomes a sent measurement
// (etat echec + bounded reason) instead of silence: a session without a
// gauge finally gets an explanation.

import (
	"strings"
	"testing"

	"agora/connector/internal/contract"
	"agora/connector/internal/tools/zcode"
)

// metricTool: a real embedded adapter (the whole interface comes from it),
// of which only the context reading is replaced.
type metricTool struct {
	*zcode.ZCode
	cx *contract.Context
}

func (o *metricTool) ReadContext(*contract.LocalSession) (*contract.Context, error) {
	return o.cx, nil
}
func (*metricTool) ReadContextCondition(*contract.LocalSession) string { return "" }

func measureContext(t *testing.T, cx *contract.Context) *Metrics {
	t.Helper()
	m := &Metrics{}
	states := map[string]contract.State{CapContext: contract.Yes{}}
	if err := measure(&metricTool{ZCode: &zcode.ZCode{}, cx: cx}, &contract.LocalSession{}, states, m); err != nil {
		t.Fatalf("mesurer : %v", err)
	}
	return m
}

func TestMeasureCarriesNature(t *testing.T) {
	for _, cases := range []struct {
		name string
		cx   *contract.Context
		want string
	}{
		{"claude, zcode : remplissage", &contract.Context{Used: 1000, Nature: contract.NatureFill}, contract.NatureFill},
		{"cursor : cumul", &contract.Context{Used: 2253319, Nature: contract.NatureCumulative}, contract.NatureCumulative},
	} {
		m := measureContext(t, cases.cx)
		if m.Nature == nil || *m.Nature != cases.want {
			t.Errorf("%s : nature %v, veut %q", cases.name, m.Nature, cases.want)
		}
		if v := m.View().Get("nature"); v != cases.want {
			t.Errorf("%s : vue nature %v", cases.name, v)
		}
	}
}

func TestMeasureReportsAdapterFailure(t *testing.T) {
	m := measureContext(t, &contract.Context{Nature: contract.NatureFill,
		State: contract.FailureState, Reason: "lecture sqlite échouée : invalid uri authority"})
	if m.State == nil || *m.State != contract.FailureState || m.Reason == nil ||
		!strings.Contains(*m.Reason, "invalid uri authority") {
		t.Fatalf("échec non rendu : %+v", m)
	}
	if m.empty() {
		t.Fatal("une mesure d'échec n'est pas vide : elle part à Agora")
	}
	// It is sent again when the reason changes, even without a value.
	si := func(currentState, reason string) *Metrics {
		e, r := currentState, reason
		return &Metrics{State: &e, Reason: &r}
	}
	if !MetricToSend(si("echec", "a"), si("echec", "b"), 0) {
		t.Error("un changement de raison doit se renvoyer")
	}
	if MetricToSend(si("echec", "a"), si("echec", "a"), 0) {
		t.Error("sans changement, pas de renvoi")
	}
}

func TestBoundReason(t *testing.T) {
	long := strings.Repeat("é", 300) // 300 runes, 600 bytes: bound in runes
	b := BoundReason(long)
	if len([]rune(b)) != 201 || !strings.HasSuffix(b, "…") {
		t.Errorf("borne : %d runes", len([]rune(b)))
	}
	if BoundReason("courte") != "courte" {
		t.Error("une raison courte ne se coupe pas")
	}
}
