package operations

// `agora contexte` also says the effort, the tokens and the quota.

import (
	"agora/connector/internal/v3fake"
	"strings"
	"testing"
	"time"

	"agora/connector/internal/pyjson"
)

func object(t *testing.T, j string) *pyjson.Object {
	t.Helper()
	v, err := pyjson.Load([]byte(j))
	if err != nil {
		t.Fatal(err)
	}
	return pyjson.Obj(v)
}

// sheet: the route that serves the fixtures of these formatting tests.
const sheet = "GET /api/v3/sessions/61/capabilities"

func TestEffortMetricLine(t *testing.T) {
	m := object(t, `{"modele": "claude-opus-5-5", "en_tour": true}`)
	cases := []struct {
		effort string
		said   bool
		want   string
	}{
		{`{"niveau": "medium", "source": "lancement"}`, true,
			"claude-opus-5-5 · effort medium (asked at spawn) · in a turn"},
		{`{"niveau": "max", "source": "mesure"}`, true, "claude-opus-5-5 · effort max · in a turn"},
		{`null`, true, "claude-opus-5-5 · effort: the tool's default · in a turn"},
		{`null`, false, "claude-opus-5-5 · in a turn"},
	}
	for _, c := range cases {
		e := pyjson.Obj(object(t, `{"e": `+c.effort+`}`).Get("e"))
		v := pyjson.Obj(v3fake.Fixture(sheet, pyjson.O("mesures", m, "effort", e)))
		if got := metricLine(pyjson.Obj(v.Get("metrics")), pyjson.Obj(v.Get("effort")), c.said); got != c.want {
			t.Errorf("%s : %q, veut %q", c.effort, got, c.want)
		}
	}
}

func TestTokensLine(t *testing.T) {
	if tokensLine(nil) != "" {
		t.Fatal("sans consommation : rien")
	}
	l := tokensLine(served(t, "consommation", `{"entree": 264, "sortie": 48915, "cache_lu": 18988304,
		"cache_ecrit": 278025, "requetes": 123, "le": "2026-10-01T09:30:00Z"}`))
	for _, chunk := range []string{"264 input", "48,915 output", "18,988,304 cache read",
		"278,025 cache write", "123 requests"} {
		if !strings.Contains(l, chunk) {
			t.Errorf("%q n'a pas %q", l, chunk)
		}
	}
}

func TestQuotaLine(t *testing.T) {
	before := Now
	Now = func() time.Time { return time.Date(2026, 10, 1, 10, 0, 0, 0, time.UTC) }
	defer func() { Now = before }()
	if quotaLine(nil) != "" {
		t.Fatal("sans compte : rien")
	}
	l := quotaLine(served(t, "quota", `{"compte": "Claude", "fenetres": [
		{"fenetre": "5h", "utilisation": 7.0, "unite": "pourcent", "remise_le": "2026-10-01T12:50:00Z"},
		{"fenetre": "semaine", "utilisation": 43.4, "unite": "pourcent", "remise_le": null},
		{"fenetre": "solde EUR", "utilisation": 12.5, "unite": "montant"}]}`))
	want := "quota Claude: 5h 7% (reset 14:50) · week 43% · solde EUR 12.5"
	if l != want {
		t.Errorf("%q, veut %q", l, want)
	}
	if l := quotaLine(served(t, "quota", `{"compte": "GLM", "fenetres": []}`)); l != "quota GLM: no measurement" {
		t.Errorf("sans fenêtre : %q", l)
	}
}

// served: one block of the capability sheet, as the server sends it.
func served(t *testing.T, key, j string) *pyjson.Object {
	t.Helper()
	v := pyjson.Obj(v3fake.Fixture(sheet, pyjson.O(key, object(t, j))))
	return pyjson.Obj(v.Get(v.Keys()[0]))
}
