package installation

import (
	"reflect"
	"strings"
	"testing"

	"agora/connector/internal/connector"
)

// One checkbox per repository at installation. A repository Claude Code
// already trusts starts ticked; the others wait for the box. With --revoir,
// Agora's box is authoritative.
func TestRepositoryItems(t *testing.T) {
	claude := func(p string) bool { return p == "/h/a" }
	els := RepositoryItems([]string{"/h/a", "/h/b", "/h/a"}, nil, claude)
	if len(els) != 2 {
		t.Fatalf("%+v", els)
	}
	a, b := els[0], els[1]
	if a.ID != "depot:0" || a.Kind != KindRepository || a.Key != "/h/a" || !a.Checked || !strings.Contains(a.Detail, "Claude Code") {
		t.Fatalf("%+v", a)
	}
	if b.Key != "/h/b" || b.Checked || b.Detail != "" {
		t.Fatalf("%+v", b)
	}
	// --revoir: Agora's choice prevails over Claude Code's trust
	choices := connector.Choices{"depots": {"/h/a": "exclu", `c:\src\w`: "confirme"}}
	els = RepositoryItems([]string{"/h/a", "/h/b", `C:\Src\W`}, choices, claude)
	var checkedList []bool
	for _, e := range els {
		checkedList = append(checkedList, e.Checked)
	}
	if !reflect.DeepEqual(checkedList, []bool{false, false, true}) || els[2].Key != `c:\src\w` || els[2].Label != `C:\Src\W` {
		t.Fatalf("%+v", els)
	}
}

func TestRepositoryChoicesBody(t *testing.T) {
	d := &Detection{Items: RepositoryItems([]string{"/h/a", "/h/b"}, nil, func(p string) bool { return p == "/h/a" })}
	body := ChoicesBody(d, DefaultDecisions(d))
	// B: a never ticked repository, left as is, stays without a box
	if !reflect.DeepEqual(body["depots"], map[string]string{"/h/a": "confirme"}) {
		t.Fatalf("%v", body)
	}
	// Not asked, but said: what Claude Code's trust approves.
	if d.Approved = newlyApproved(d.Items); !reflect.DeepEqual(d.Approved, []string{"/h/a"}) {
		t.Fatalf("%v", d.Approved)
	}
	l := List(d, DefaultDecisions(d))
	if !strings.Contains(l, "1 project(s) already approved in Claude Code") || strings.Contains(l, "/h/b") || strings.Contains(l, "[x]") {
		t.Fatalf("list:\n%s", l)
	}
	already := connector.Choices{"depots": {"/h/a": "confirme"}}
	if n := newlyApproved(RepositoryItems([]string{"/h/a"}, already, func(string) bool { return true })); n != nil {
		t.Fatalf("already approved in Agora, nothing new: %v", n)
	}
}

// B: the "trust new repositories" option of each root, unticked by default
// (unless Agora's choice says otherwise); a repository it approves without a
// box is shown ticked, and nothing is sent for it as long as it is not
// touched.
func TestRootTrustAtInstall(t *testing.T) {
	choices := connector.Choices{"racines": {"/h": "confirme"}, "racines_confiance": {"/h": "confirme"},
		"depots": {"/h/non": "exclu"}}
	opts := RootTrustItems([]string{"/h", "/x"}, choices)
	if len(opts) != 2 || opts[0].ID != "racine_confiance:0" || opts[0].Kind != KindTrustedRoot ||
		opts[0].Key != "/h" || !opts[0].Checked || opts[1].Checked {
		t.Fatalf("%+v", opts)
	}
	deps := RepositoryItems([]string{"/h/a", "/h/non", "/x/b"}, choices, nil)
	if !deps[0].Checked || !strings.Contains(deps[0].Detail, "/h") || deps[1].Checked || deps[2].Checked {
		t.Fatalf("%+v", deps)
	}
	d := &Detection{Items: append(opts, deps...)}
	dc := DefaultDecisions(d)
	body := ChoicesBody(d, dc)
	if !reflect.DeepEqual(body["racines_confiance"], map[string]string{"/h": "confirme", "/x": "exclu"}) {
		t.Fatalf("%v", body)
	}
	// nothing sent for the repositories left as they are: neither the one
	// approved by its root, nor the never ticked one (a trusted root will
	// approve it)
	if len(body["depots"]) != 0 {
		t.Fatalf("%v", body["depots"])
	}
	// unticking the one approved by its root: excluded; ticking the new one:
	// confirmed
	dc.Checked[deps[0].ID], dc.Checked[deps[2].ID] = false, true
	body = ChoicesBody(d, dc)
	if !reflect.DeepEqual(body["depots"], map[string]string{"/h/a": "exclu", "/x/b": "confirme"}) {
		t.Fatalf("%v", body["depots"])
	}
}
