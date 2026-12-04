package operations

import (
	"agora/connector/internal/v3fake"
	"testing"
	"time"

	"agora/connector/internal/pyjson"
)

// The human's reading state, as agents read it at the end of a line of
// `agora documents` (and of review decks).

func withState(currentState, comment string, opened, range_ any) *pyjson.Object {
	e := pyjson.O("humain", "Clara", "etat", currentState, "comment", nil, "ouvert_le", opened,
		"range_le", range_)
	if comment != "" {
		e.Set("comment", comment)
	}
	return pyjson.O("id", int64(495), "etat_humain", e)
}

func TestHumanState(t *testing.T) {
	before := Now
	Now = func() time.Time { return time.Date(2026, 10, 31, 9, 0, 0, 0, time.UTC) }
	defer func() { Now = before }()
	yesterday := "2026-10-30T13:12:00Z"
	morning := "2026-10-31T08:40:00Z"
	for _, c := range []struct {
		d        *pyjson.Object
		expected string
	}{
		{withState("nouveau", "", nil, nil), " · new"},
		{withState("ouvert", "", morning, nil), " · opened at 09:40"},
		{withState("modifie", "", yesterday, nil), " · modified since visit"},
		{withState("range", "lu", yesterday, yesterday), " · read on 30/10 14:12"},
		{withState("range", "sans_ouvrir", nil, yesterday), " · filed unopened on 30/10 14:12"},
		{withState("range", "tranche", yesterday, morning), " · decided at 09:40"},
		{withState("range", "office", nil, nil), " · auto-filed, unopened"},
		{withState("range", "office", yesterday, nil), " · auto-filed (opened on 30/10 14:12)"},
		{pyjson.O("id", int64(1), "etat_humain", nil), ""},
		{pyjson.O("id", int64(1)), ""},
	} {
		if got := humanStateMark(pyjson.Obj(v3fake.Fixture("GET /api/v3/threads/88/documents/1", c.d))); got != c.expected {
			t.Errorf("%v : %q, attendu %q", c.d, got, c.expected)
		}
	}
}
