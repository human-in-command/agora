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
