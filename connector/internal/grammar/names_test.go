package grammar

import (
	"encoding/json"
	"reflect"
	"testing"
)

// jsonShaped: the arguments as the service reads them off the socket.
func jsonShaped(t *testing.T, args map[string]any) any {
	t.Helper()
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	return decode(t, raw)
}

// sample is a valid value of an argument or option, in its English or French
// form.
func sample(typ string, choices []string) string {
	switch typ {
	case TypeInt:
		return "1"
	case TypeChoice:
		return choices[0]
	}
	return "x"
}

// call builds a complete call of a command, with every option, in English or in
// French.
func call(c *Command, french bool) []string {
	name := c.Name
	if french {
		name = c.French
	}
	argv := []string{name}
	for _, a := range c.Args {
		choices := a.Choices
		if french {
			choices = a.FrenchChoices
		}
		argv = append(argv, sample(a.Type, choices))
	}
	for _, o := range c.Opts {
		flags, choices := o.Flags, o.Choices
		if french {
			flags, choices = o.FrenchFlags, o.FrenchChoices
		}
		argv = append(argv, flags[len(flags)-1])
		if o.Type != TypeFlag {
			argv = append(argv, sample(o.Type, choices))
		}
	}
	return argv
}

// Every command and option works under its English name, its French name stays
// accepted with the same result, and only the French call is counted.
func TestEveryEnglishNameAndFrenchAlias(t *testing.T) {
	g := testGrammar(t)
	for i := range g.Commands {
		c := &g.Commands[i]
		if c.Name == "help" {
			continue
		}
		english, err := g.Parse(call(c, false))
		if err != nil {
			t.Errorf("%q: %v", call(c, false), err)
			continue
		}
		french, err := g.Parse(call(c, true))
		if err != nil {
			t.Errorf("%q: %v", call(c, true), err)
			continue
		}
		if english.Command != c.Name || french.Command != c.Name || !reflect.DeepEqual(english.Args, french.Args) {
			t.Errorf("%s: %s %v / %s %v", c.Name, english.Command, english.Args, french.Command, french.Args)
		}
		// A word is French only when its English form differs.
		differs := c.French != c.Name
		for _, a := range c.Args {
			differs = differs || (a.Type == TypeChoice && a.Choices[0] != a.FrenchChoices[0])
		}
		for _, o := range c.Opts {
			differs = differs || o.Flags[len(o.Flags)-1] != o.FrenchFlags[len(o.FrenchFlags)-1] ||
				(o.Type == TypeChoice && o.Choices[0] != o.FrenchChoices[0])
		}
		if c.French != c.Name && c.English == "" {
			t.Errorf("%s: English name lost", c.Name)
		}
		if len(english.French) != 0 {
			t.Errorf("%s: English call counted as French: %v", c.Name, english.French)
		}
		if differs != (len(french.French) > 0) {
			t.Errorf("%s: French words %v", c.Name, french.French)
		}
		// The service accepts what the command sends.
		if _, err := g.Validate(english.Command, jsonShaped(t, english.Args)); err != nil {
			t.Errorf("%s: refused by the service: %v", c.Name, err)
		}
	}
}

// No name or flag means two things.
func TestNoNameCollision(t *testing.T) {
	g := testGrammar(t)
	owner := map[string]string{}
	for i := range g.Commands {
		c := &g.Commands[i]
		for _, name := range []string{c.Name, c.French} {
			if other, taken := owner[name]; taken && other != c.Name {
				t.Errorf("%q names both %s and %s", name, other, c.Name)
			}
			owner[name] = c.Name
		}
		flags := map[string]string{}
		for _, o := range c.Opts {
			for _, f := range append(append([]string{}, o.Flags...), o.FrenchFlags...) {
				if other, taken := flags[f]; taken && other != o.Name {
					t.Errorf("%s: %s is both %s and %s", c.Name, f, other, o.Name)
				}
				flags[f] = o.Name
			}
		}
	}
	for synonym := range EnglishAliases {
		if _, taken := owner[synonym]; taken {
			t.Errorf("synonym %q is also a name", synonym)
		}
	}
}

func TestEnglishCommandNames(t *testing.T) {
	g := testGrammar(t)
	for french, english := range map[string]string{
		"fils": "threads", "lire": "read", "ecrire": "write", "lancer": "spawn", "relais": "handoff",
		"reveil": "wake", "assemblage": "deck", "moi": "whoami", "postes": "machines", "pouls": "pulse",
		"aide": "help", "documents": "documents",
	} {
		for _, name := range []string{french, english} {
			if c := g.Command(name); c == nil || c.Name != english {
				t.Errorf("%s: %+v", name, c)
			}
		}
	}
	r, err := g.Parse([]string{"wake", "88", "x", "--to", "09:00", "--each", "lun", "--times", "2"})
	if err != nil || r.Args["to"] != "09:00" || r.Args["each"] != "lun" || len(r.French) != 0 {
		t.Errorf("wake: %+v %v", r, err)
	}
	r, err = g.Parse([]string{"reveil", "88", "x", "--toutes", "20m", "--jusqu-a", "3h"})
	if err != nil || r.Args["every"] != "20m" || r.Args["until"] != "3h" ||
		!reflect.DeepEqual(r.French, []string{"reveil", "--toutes", "--jusqu-a"}) {
		t.Errorf("reveil: %+v %v", r, err)
	}
	r, err = g.Parse([]string{"requests", "--thread", "1", "--all"})
	if err != nil || r.Args["all"] != true {
		t.Errorf("requests: %+v %v", r, err)
	}
	// Old French values, including the ones that already had an alias.
	for _, value := range []string{"done", "fini", "fait"} {
		r, err = g.Parse([]string{"status", "12", value})
		if err != nil || r.Args["state"] != "done" || (len(r.French) == 0) != (value == "done") {
			t.Errorf("status %s: %+v %v", value, r, err)
		}
	}
}
