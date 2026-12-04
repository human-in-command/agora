package connector

import (
	"testing"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
)

// fakeReader: a provider that counts its quota readings.
type fakeReader struct{ readings int }

func (*fakeReader) Name() string  { return "anthropic" }
func (*fakeReader) Label() string { return "Anthropic" }
func (*fakeReader) MachineAccounts() ([]contract.LocalAccount, error) {
	return []contract.LocalAccount{{Provider: "anthropic", Label: "Claude", Type: "subscription"}}, nil
}
func (*fakeReader) Identifier(contract.LocalAccount) string { return "anthropic:o:a" }
func (f *fakeReader) ReadQuotas(contract.LocalAccount) (*contract.Quotas, error) {
	f.readings++
	return &contract.Quotas{Windows: []contract.Window{{Window: "semaine", Utilization: 70}}}, nil
}
func (*fakeReader) ReadQuotasCondition(contract.LocalAccount) string { return "" }
func (*fakeReader) AllMeans() map[string]contract.Means {
	return map[string]contract.Means{CapQuota: {Via: "faux", Reliability: contract.Observed}}
}

// At startup, the machine does not yet know when Agora allows it to read
// again (shared back-off after a 429): the probe reads nothing and pushes
// `differe`; the reading only comes after Agora's response.
func TestProbeDoesNotRead(t *testing.T) {
	f := &fakeReader{}
	c := &Connector{QuotasS: 600, Providers: []contract.Provider{f}}
	items, _, n := c.itemsAndKeys(true, true)
	if f.readings != 0 || len(items) != 1 || items[0].Get("deferred") != true {
		t.Fatalf("sonde : %d lecture(s), %d item(s)", f.readings, len(items))
	}
	if n != 1 || items[0].Get("request") != true {
		t.Fatalf("heure passée, la sonde demande le créneau (%d)", n)
	}
	c.noteNext("anthropic:o:a", time.Now().Add(20*time.Minute).UTC().Format(time.RFC3339Nano))
	if _, _, n = c.itemsAndKeys(true, true); n != 0 {
		t.Fatal("heure à venir : rien à demander")
	}
	items, _, _ = c.itemsAndKeys(true, false)
	if f.readings != 0 || items[0].Get("deferred") != true {
		t.Fatalf("recul rendu par Agora : pas de lecture (%d)", f.readings)
	}
	c.noteNext("anthropic:o:a", nil)
	items, _, _ = c.itemsAndKeys(true, false)
	if f.readings != 1 || len(pyjson.List(items[0].Get("quotas"))) != 1 {
		t.Fatalf("permis : une lecture (%d)", f.readings)
	}
}

// At the first probe of a provider, a 401 is said "première sonde refusée,
// nouvel essai…" (the tool's token often renews on its own); from the second
// on, a lasting failure keeps the full message.
func TestAccountErrorText(t *testing.T) {
	const e401 = "credentials refused (401): token expired or revoked"
	for _, c := range []struct {
		errorValue string
		already    bool
		expected   string
	}{
		{e401, false, "anthropic: first probe refused (401), retrying…"},
		{e401, true, "anthropic unavailable (" + e401 + ")"},
		{"timeout", false, "anthropic unavailable (timeout)"},
		{"timeout", true, "anthropic unavailable (timeout)"},
	} {
		if got := accountErrorText("anthropic", c.errorValue, c.already); got != c.expected {
			t.Errorf("%q deja=%v : %q, attendu %q", c.errorValue, c.already, got, c.expected)
		}
	}
}

func TestProbeDoneOnce(t *testing.T) {
	c := &Connector{}
	if c.alreadyProbed("anthropic") {
		t.Error("première sonde déjà faite")
	}
	if !c.alreadyProbed("anthropic") || c.alreadyProbed("openai") {
		t.Error("la mémoire est par fournisseur, et se pose à la première sonde")
	}
}

// Agora returns the time from which an account can be read again; before it,
// the machine does not read (it pushes `differe`), and its loop wakes at
// that time if it falls before the normal pace.
func TestSharedReading(t *testing.T) {
	c := &Connector{QuotasS: 600}
	now := time.Date(2026, 10, 23, 14, 0, 0, 0, time.UTC)
	if c.postpone("anthropic:o:a", now) {
		t.Fatal("sans réponse d'Agora : on lit")
	}
	c.noteNext("anthropic:o:a", "2026-10-23T14:05:00.000000Z")
	if !c.postpone("anthropic:o:a", now) || c.postpone("anthropic:o:a", now.Add(6*time.Minute)) {
		t.Error("différé jusqu'à 14:05, pas après")
	}
	if c.postpone("zai:x", now) {
		t.Error("par compte")
	}
	if d := c.accountsWait(now); d != 5*time.Minute {
		t.Errorf("réveil à 14:05 : %v", d)
	}
	if d := c.accountsWait(now.Add(10 * time.Minute)); d != 10*time.Minute {
		t.Errorf("heure passée : rythme normal, %v", d)
	}
	c.noteNext("anthropic:o:a", nil)
	if c.postpone("anthropic:o:a", now) {
		t.Error("null d'Agora : plus rien ne retient")
	}
}
