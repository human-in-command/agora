package main

import (
	"reflect"
	"strings"
	"testing"

	"agora/connector/internal/grammar"
)

// Every system subcommand answers under both names, and no English name takes
// the place of an agent command.
func TestSystemNamesBothWays(t *testing.T) {
	g, err := grammar.Embedded()
	if err != nil {
		t.Fatal(err)
	}
	for former, name := range formerSystemNames {
		if systemName(former) != name || systemName(name) != name {
			t.Errorf("%s → %s", former, systemName(former))
		}
		if name == "help" {
			continue
		}
		if g.Command(g.Resolve(name)) != nil || g.Command(g.Resolve(former)) != nil {
			t.Errorf("%s / %s: also a command of the grammar", former, name)
		}
		var typed, canonical strings.Builder
		if launch(nil, []string{"aide", former}, nil, &typed, &typed) != grammar.OK ||
			launch(nil, []string{"help", name}, nil, &canonical, &canonical) != grammar.OK ||
			typed.String() != canonical.String() {
			t.Errorf("help of %s / %s differ: %q %q", former, name, typed.String(), canonical.String())
		}
	}
}

func TestOnlyHandTypedFrenchSystemNamesAreCounted(t *testing.T) {
	for _, c := range []struct {
		argv []string
		want []string
	}{
		{[]string{"etat"}, []string{"etat"}},
		{[]string{"mettre-a-jour", "--verifier"}, []string{"mettre-a-jour"}},
		{[]string{"mettre-a-jour", "--apres-arret"}, nil},
		{[]string{"connecteur"}, nil},
		{[]string{"cale", "claude", "demarrer"}, nil},
		{[]string{"attendre", "--session", "sess_a"}, nil},
		{[]string{"state"}, nil},
		{nil, nil},
	} {
		if got := frenchSystemWords(c.argv); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%v: %v", c.argv, got)
		}
	}
}
