package operations

import (
	"agora/connector/internal/v3fake"
	"errors"
	"strings"
	"testing"

	"agora/connector/internal/api"
	"agora/connector/internal/local"
	"agora/connector/internal/pyjson"
)

// `agora reveil`, `agora reveils`, `agora reveil-retirer`. Neither server
// nor socket: the call to Agora is an injected function that records what
// leaves and returns a response written here.

type recordedCall struct {
	method, path string
	body         any
}

func fakeOperations(rep any, err error) (*Operations, *[]recordedCall) {
	seenSet := &[]recordedCall{}
	g := &Operations{call: v3fake.Call(nil, func(m, c string, body any) (any, error) {
		*seenSet = append(*seenSet, recordedCall{m, c, body})
		return rep, err
	})}
	return g, seenSet
}

func jsonBody(v any) string { return pyjson.Dumps(v, -1) }

func TestPeriodicWake(t *testing.T) {
	g, seenSet := fakeOperations(pyjson.O("ligne", "réveil 1 posé dans le fil 88 : toutes les 20 min"), nil)
	output, err := g.wakeup(A{"thread": int64(88), "text": "regarder le run", "in": "20m",
		"every": "20m", "until": "3h"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if output.Text != "ok réveil 1 posé dans le fil 88 : toutes les 20 min" {
		t.Errorf("sortie : %q", output.Text)
	}
	if len(*seenSet) != 1 || (*seenSet)[0].method != "POST" || (*seenSet)[0].path != "/v2/threads/88/reveils" {
		t.Fatalf("appels : %+v", *seenSet)
	}
	want := `{"texte": "regarder le run", "dans": "20m", "toutes": "20m", "jusqu_a": "3h"}`
	if got := jsonBody((*seenSet)[0].body); got != want {
		t.Errorf("corps\n got %s\nwant %s", got, want)
	}
}

func TestSingleWake(t *testing.T) {
	g, seenSet := fakeOperations(pyjson.O("ligne", "x"), nil)
	if _, err := g.wakeup(A{"thread": int64(88), "text": "t", "at": "09/10 14:00"}, nil); err != nil {
		t.Fatal(err)
	}
	if got := jsonBody((*seenSet)[0].body); got != `{"texte": "t", "le": "09/10 14:00"}` {
		t.Errorf("corps : %s", got)
	}
}

// "every Monday at 9", ending after a number of occurrences.
func TestWakeEveryWeekday(t *testing.T) {
	g, seenSet := fakeOperations(pyjson.O("ligne", "x"), nil)
	if _, err := g.wakeup(A{"thread": int64(88), "text": "point hebdo", "to": "09:00",
		"each": "lun,jeu", "times": int64(8)}, nil); err != nil {
		t.Fatal(err)
	}
	want := `{"texte": "point hebdo", "a": "09:00", "chaque": "lun,jeu", "fois": 8}`
	if got := jsonBody((*seenSet)[0].body); got != want {
		t.Errorf("corps\n got %s\nwant %s", got, want)
	}
}

func TestWakeEveryWithTimes(t *testing.T) {
	g, seenSet := fakeOperations(pyjson.O("ligne", "x"), nil)
	if _, err := g.wakeup(A{"thread": int64(88), "text": "t", "in": "5m", "every": "5m",
		"times": int64(3)}, nil); err != nil {
		t.Fatal(err)
	}
	want := `{"texte": "t", "dans": "5m", "toutes": "5m", "fois": 3}`
	if got := jsonBody((*seenSet)[0].body); got != want {
		t.Errorf("corps\n got %s\nwant %s", got, want)
	}
}

// Refused before sending: nothing leaves.
func TestWakeLocalRefusals(t *testing.T) {
	for _, c := range []struct {
		name string
		args A
		said string
	}{
		{"sans echeance", A{"thread": int64(88), "text": "t"}, "first due time"},
		{"deux echeances", A{"thread": int64(88), "text": "t", "in": "5m", "to": "14:00"}, "first due time"},
		{"periodique sans fin", A{"thread": int64(88), "text": "t", "in": "5m", "every": "5m"}, "has an end"},
		{"chaque sans fin", A{"thread": int64(88), "text": "t", "to": "09:00", "each": "lun"}, "has an end"},
		{"chaque sans heure", A{"thread": int64(88), "text": "t", "each": "lun", "times": int64(2)}, "--to"},
		{"chaque avec dans", A{"thread": int64(88), "text": "t", "in": "5m", "each": "lun", "times": int64(2)}, "--to"},
		{"chaque et toutes", A{"thread": int64(88), "text": "t", "to": "09:00", "each": "lun", "every": "5m", "times": int64(2)}, "exclude each other"},
		{"deux fins", A{"thread": int64(88), "text": "t", "in": "5m", "every": "5m", "times": int64(2), "until": "3h"}, "one end, not two"},
		{"fois sans repetition", A{"thread": int64(88), "text": "t", "in": "5m", "times": int64(2)}, "repetition"},
	} {
		t.Run(c.name, func(t *testing.T) {
			g, seenSet := fakeOperations(nil, nil)
			_, err := g.wakeup(c.args, nil)
			var rl *local.LocalRefusal
			if !errors.As(err, &rl) || rl.Code != "usage" || !strings.Contains(rl.Why, c.said) {
				t.Errorf("%v", err)
			}
			if len(*seenSet) != 0 {
				t.Errorf("parti quand même : %+v", *seenSet)
			}
		})
	}
}

func TestWakeAgoraRefusal(t *testing.T) {
	refusal := api.NewRefusal(422, map[string]any{"error": "champ_invalide", "why": "le : échéance déjà passée"})
	g, _ := fakeOperations(nil, refusal)
	_, err := g.wakeup(A{"thread": int64(88), "text": "t", "at": "01/10/2026 10:00"}, nil)
	var r *api.Refusal
	if !errors.As(err, &r) || r.ErrorName != "invalid_field" {
		t.Errorf("%v", err)
	}
}

func TestWakesList(t *testing.T) {
	active := pyjson.O("numero", int64(1), "etat", "actif", "prochain", "20:40",
		"cadence", "toutes les 20 min, de 20:20 à 23:00 (9 occurrences au plus)",
		"fois", int64(2), "fois_max", int64(9), "pose_par", "forge@sentinel", "texte", "regarder le run")
	done := pyjson.O("numero", int64(2), "etat", "retire", "fin_raison", "retire",
		"cadence", "une fois, à 21:00", "fois", int64(0), "fois_max", int64(1), "pose_par", nil, "texte", "t")
	g, seenSet := fakeOperations(pyjson.O("items", []any{active, done}), nil)
	output, err := g.wakes(A{"thread": int64(88), "all": true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if (*seenSet)[0].path != "/v2/threads/88/reveils?tous=true" || (*seenSet)[0].method != "GET" {
		t.Errorf("appel : %+v", (*seenSet)[0])
	}
	want := "#1 · next 20:40 · toutes les 20 min, de 20:20 à 23:00 (9 occurrences au plus) · 2/9 done · set by forge@sentinel : regarder le run\n" +
		"#2 withdrawn (retire) · une fois, à 21:00 · 0/1 done : t"
	if output.Text != want {
		t.Errorf("sortie\n got %q\nwant %q", output.Text, want)
	}
	g, _ = fakeOperations(pyjson.O("items", []any{}), nil)
	output, _ = g.wakes(A{"thread": int64(88)}, nil)
	if output.Text != "no active wake-up in thread 88" {
		t.Errorf("vide : %q", output.Text)
	}
}

func TestWakeRemove(t *testing.T) {
	g, seenSet := fakeOperations(pyjson.O("retire", true), nil)
	output, err := g.removeWake(A{"thread": int64(88), "n": int64(3)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if (*seenSet)[0].method != "DELETE" || (*seenSet)[0].path != "/v2/threads/88/reveils/3" {
		t.Errorf("appel : %+v", (*seenSet)[0])
	}
	if output.Text != "ok wake-up 3 of thread 88 removed" {
		t.Errorf("sortie : %q", output.Text)
	}
}
