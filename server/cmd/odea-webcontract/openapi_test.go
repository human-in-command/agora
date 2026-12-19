package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckFrozenFailsOnANewEntryAndOnAFixedOne(t *testing.T) {
	path := filepath.Join(t.TempDir(), "frozen.txt")
	if err := os.WriteFile(path, []byte("# comment\n\nkept\nfixed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		now  []string
		want []string // fragments the error must contain; none means no error
	}{
		{"same list", []string{"kept", "fixed"}, nil},
		{"new entry", []string{"kept", "fixed", "fresh"}, []string{"1 new", "fresh"}},
		{"fixed entry", []string{"kept"}, []string{"1 fixed", "fixed"}},
		{"both", []string{"kept", "fresh"}, []string{"1 new", "1 fixed"}},
	}
	for _, c := range cases {
		err := checkFrozen("list", path, c.now)
		if len(c.want) == 0 {
			if err != nil {
				t.Errorf("%s: unexpected error %v", c.name, err)
			}
			continue
		}
		if err == nil {
			t.Errorf("%s: no error", c.name)
			continue
		}
		for _, frag := range c.want {
			if !strings.Contains(err.Error(), frag) {
				t.Errorf("%s: error %q lacks %q", c.name, err, frag)
			}
		}
	}
}

func TestDomainOfTakesTheFirstSegmentAfterTheAPIRootAndIgnoresUI(t *testing.T) {
	cases := map[string]string{
		"GET /api/v3/threads/{thread_id} $.id: field missing from spec":                  "threads",
		"GET /api/v3/ui/threads/{thread_id}/candidates $: nullable in code, not in spec": "threads",
		"route missing from spec: DELETE /api/v3/ui/spaces/{key}":                        "spaces",
		"route missing from code: GET /api/v3/sessions/candidates":                       "sessions",
		"response missing from spec: GET /api/v3/ui/events":                              "events",
		"GET /api/v3/ui $.x: field missing from spec":                                    "ui",
		"GET /api/v3/{x} $.x: field missing from spec":                                   "other",
		"something else": "other",
	}
	for line, want := range cases {
		if got := domainOf(line); got != want {
			t.Errorf("domainOf(%q) = %q, want %q", line, got, want)
		}
	}
}

func TestCheckDomainsFreezesOneFilePerDomainWithImposedPlacement(t *testing.T) {
	dir := t.TempDir()
	write := func(name, text string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	threads := "GET /api/v3/threads/{id} $.a: field missing from spec"
	sessions := "GET /api/v3/ui/sessions $.b: field missing from spec"
	write("threads.txt", "# header\n"+threads+"\n")
	write("sessions.txt", sessions+"\n")
	if err := checkDomains(dir, []string{threads, sessions}); err != nil {
		t.Fatalf("same lists: %v", err)
	}
	fresh := "GET /api/v3/machines $.c: field missing from spec"
	err := checkDomains(dir, []string{threads, sessions, fresh})
	if err == nil || !strings.Contains(err.Error(), "of machines") || !strings.Contains(err.Error(), "1 new") {
		t.Errorf("a difference of an unfrozen domain: %v", err)
	}
	err = checkDomains(dir, []string{threads})
	if err == nil || !strings.Contains(err.Error(), "sessions.txt") || !strings.Contains(err.Error(), "1 fixed") {
		t.Errorf("a fixed difference: %v", err)
	}
	write("sessions.txt", threads+"\n")
	err = checkDomains(dir, []string{threads})
	if err == nil || !strings.Contains(err.Error(), "belong to another domain file") {
		t.Errorf("a line in the wrong file: %v", err)
	}
}
