package delivery

// The suspension of delivery (the drain of a redeployment) — suspended, the
// stream asks for nothing and drops off nothing, even a page returned by a
// long poll that landed mid-flight; lifted, everything starts again, and
// nothing is lost (the cursor only advances by dropping off).

import (
	"agora/connector/internal/v3fake"
	"strings"
	"sync"
	"testing"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
)

// TestSuspensionStopsStream: suspended, delivery asks Agora for nothing any
// more; lifted, it asks again.
func TestSuspensionStopsStream(t *testing.T) {
	calls := 0
	call := v3fake.TimedCall(t, func(m, ch string, body any, _ time.Duration, _ int64) (any, error) {
		if ch == "/v2/poste/attendre" {
			calls++
		}
		return pyjson.New(), nil
	})
	o := &fakeTool{name: "claude-code"}
	l := NewDeliverer(call, []contract.Tool{o}, fakeMachine{parents: map[int]int{999: 4242}})
	l.Serve(map[string]any{"outil": "claude-code", "session_id": int64(61), "cle": "k1", "pid": 4242}, 999, true)
	l.Suspend("mise à jour 0.1.91")
	if l.OneTurn() {
		t.Fatal("suspendue : le flux ne demande rien")
	}
	if calls != 0 {
		t.Fatalf("suspendue : %d appel(s) à /v2/poste/attendre", calls)
	}
	l.Lift()
	ok := l.OneTurn()
	if !ok || calls != 1 {
		t.Fatalf("levée : UnTour=%v appels=%d", ok, calls)
	}
}

// TestSuspensionDuringTurn: the suspension fell during the long poll —
// the returned page is not dropped off (no new turn starts) and nothing is
// lost: the cursor does not advance, the page comes back at resumption.
func TestSuspensionDuringTurn(t *testing.T) {
	pages := []any{pyjson.O("session_id", 61, "items", []any{item(10, 35, "S")})}
	var l *Deliverer
	first := true
	call := v3fake.TimedCall(t, func(m, ch string, body any, _ time.Duration, _ int64) (any, error) {
		if ch == "/v2/poste/attendre" {
			if first { // the suspension falls in the middle of a long poll, once
				first = false
				l.Suspend("mise à jour pendant le long-poll")
			}
			return pyjson.O("sessions", pages), nil
		}
		return pyjson.New(), nil
	})
	o := &fakeTool{name: "claude-code"}
	l = NewDeliverer(call, []contract.Tool{o}, fakeMachine{parents: map[int]int{999: 4242}})
	l.Serve(map[string]any{"outil": "claude-code", "session_id": int64(61), "cle": "k1", "pid": 4242}, 999, true)
	if !l.OneTurn() {
		t.Fatal("le long-poll a eu lieu")
	}
	if dep := o.opened[0].depositedList; len(dep) != 0 {
		t.Fatalf("suspendue en plein vol : la page ne doit pas partir : %q", dep)
	}
	s := l.ServedOf(61)
	l.mu.Lock()
	after := s.After
	l.mu.Unlock()
	if after != "" {
		t.Fatalf("le curseur a avancé sans déposer : %q", after)
	}
	l.Lift()
	if !l.OneTurn() || len(o.opened[0].depositedList) != 1 {
		t.Fatalf("levée : la page doit revenir : %q", o.opened[0].depositedList)
	}
	l.mu.Lock()
	after = s.After
	l.mu.Unlock()
	if after != "10.0" {
		t.Fatalf("déposée : curseur attendu 10.0, lu %q", after)
	}
}

// TestSuspensionLogAndIdempotence: the setting is said once (not twice),
// the lifting too, and lifting sets the wake-up (the stream starts again at
// once).
func TestSuspensionLogAndIdempotence(t *testing.T) {
	var mu sync.Mutex
	var lines []string
	call := v3fake.TimedCall(t, func(string, string, any, time.Duration, int64) (any, error) {
		return pyjson.New(), nil
	})
	l := NewDeliverer(call, nil, fakeMachine{})
	l.Journal = func(s string) {
		mu.Lock()
		defer mu.Unlock()
		lines = append(lines, s)
	}
	l.Suspend("mise à jour 0.1.91")
	l.Suspend("encore")
	if !l.Suspended() {
		t.Fatal("suspendue")
	}
	l.Lift()
	l.Lift()
	if l.Suspended() {
		t.Fatal("levée")
	}
	if !l.Wakeup.Is() {
		t.Fatal("la levée doit poser le réveil")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(lines) != 2 || !strings.Contains(lines[0], "suspended (mise à jour 0.1.91)") ||
		!strings.Contains(lines[1], "resumed") {
		t.Fatalf("journal : %q", lines)
	}
}
