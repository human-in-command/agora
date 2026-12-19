package connector

// The decision "how many 401s, when to read the manifest again" — pure, no
// network, no server.

import (
	"errors"
	"testing"
	"time"

	"agora/connector/internal/api"
)

var (
	t0       = time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	err401   = api.NewRefusal(401, map[string]any{"error": "unauthorized"})
	err403   = api.NewRefusal(403, map[string]any{"error": "forbidden"})
	errNet   = &api.Unreachable{Reason: "connection refused"}
	errOther = errors.New("boom")
)

func TestAuthRefusalsWakeOnThirdConsecutive401(t *testing.T) {
	var k authRefusals
	for i := 0; i < AuthRefusedBeforeCheck-1; i++ {
		if k.after(t0, err401) {
			t.Fatalf("refusal %d: too early", i+1)
		}
	}
	if !k.after(t0, err401) {
		t.Fatal("third consecutive 401: wake-up expected")
	}
}

func TestAuthRefusalsSeriesIsBrokenByAnAnswer(t *testing.T) {
	var k authRefusals
	k.after(t0, err401)
	k.after(t0, err401)
	k.after(t0, nil) // success: the series ends
	if k.after(t0, err401) {
		t.Fatal("the count restarts after a success")
	}
	k.after(t0, err401)
	k.after(t0, err403) // another refusal also ends it
	if k.after(t0, err401) {
		t.Fatal("the count restarts after a non-401 refusal")
	}
}

func TestAuthRefusalsNetworkErrorsDecideNothing(t *testing.T) {
	var k authRefusals
	k.after(t0, err401)
	k.after(t0, errNet)
	k.after(t0, errOther)
	k.after(t0, err401)
	if !k.after(t0, err401) {
		t.Fatal("network errors neither count nor break the series")
	}
	var fresh authRefusals
	for i := 0; i < 10; i++ {
		if fresh.after(t0, errNet) {
			t.Fatal("a network error alone never wakes")
		}
	}
}

func TestAuthRefusalsAtMostOnePerMinute(t *testing.T) {
	var k authRefusals
	for i := 0; i < AuthRefusedBeforeCheck; i++ {
		k.after(t0, err401)
	}
	// 401s keep coming right after the wake-up: no second one inside the minute.
	for i := 0; i < 20; i++ {
		if k.after(t0.Add(time.Duration(i)*time.Second), err401) {
			t.Fatalf("second wake-up %d s after the first", i)
		}
	}
	if k.after(t0.Add(59*time.Second), err401) {
		t.Fatal("59 s: still inside the minute")
	}
	// The series was kept: the first 401 after the delay wakes at once.
	if !k.after(t0.Add(AuthCheckEveryS*time.Second), err401) {
		t.Fatal("after one minute of continuous refusals: wake-up expected")
	}
	if k.after(t0.Add(AuthCheckEveryS*time.Second+time.Second), err401) {
		t.Fatal("the next one needs another series and another minute")
	}
}
