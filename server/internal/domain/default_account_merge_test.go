package domain

import "testing"

func TestPlanDefaultAccountMerge(t *testing.T) {
	ghost := AccountMergeFacts{ID: 7, Key: "openai:default"}
	real1 := AccountMergeFacts{ID: 47, Key: "openai:account:abc", Carried: true}
	real2 := AccountMergeFacts{ID: 48, Key: "openai:account:def"}
	cases := []struct {
		name string
		in   []AccountMergeFacts
		ok   bool
		want AccountMergePlan
	}{
		{"unused default and one identified", []AccountMergeFacts{ghost, real1}, true, AccountMergePlan{7, 47}},
		{"carried default stays", []AccountMergeFacts{{ID: 8, Key: "openai:default", Carried: true}, real1}, false, AccountMergePlan{}},
		{"two identified: no guess", []AccountMergeFacts{ghost, real1, real2}, false, AccountMergePlan{}},
		{"no identified", []AccountMergeFacts{ghost}, false, AccountMergePlan{}},
		{"no default", []AccountMergeFacts{real1}, false, AccountMergePlan{}},
		{"other provider default key is not the ghost", []AccountMergeFacts{{ID: 9, Key: "xai:default"}, real1}, false, AccountMergePlan{}},
	}
	for _, c := range cases {
		got, ok := PlanDefaultAccountMerge("openai", c.in)
		if ok != c.ok || got != c.want {
			t.Errorf("%s: got %+v %v, want %+v %v", c.name, got, ok, c.want, c.ok)
		}
	}
}

func TestSoleAccountID(t *testing.T) {
	if id, ok := SoleAccountID([]AccountMergeFacts{{ID: 5}}); !ok || id != 5 {
		t.Fatalf("one account: %d %v", id, ok)
	}
	if _, ok := SoleAccountID([]AccountMergeFacts{{ID: 5}, {ID: 6}}); ok {
		t.Fatal("two accounts must not be guessed")
	}
	if _, ok := SoleAccountID(nil); ok {
		t.Fatal("no account")
	}
}

func TestMergeAccountChoices(t *testing.T) {
	ghost := []AccountChoice{{"zdr", "confirmed"}, {"suspended", "confirmed"}, {"manual_only", "excluded"}}
	target := []AccountChoice{{"zdr", "excluded"}, {"suspended", "confirmed"}}
	copied, discarded := MergeAccountChoices(ghost, target)
	if len(copied) != 1 || copied[0].Kind != "manual_only" {
		t.Errorf("copied = %+v, want only manual_only", copied)
	}
	if len(discarded) != 1 || discarded[0].Kind != "zdr" || discarded[0].State != "confirmed" {
		t.Errorf("discarded = %+v, want the ghost zdr mark", discarded)
	}
	if c, d := MergeAccountChoices(nil, target); len(c) != 0 || len(d) != 0 {
		t.Errorf("no ghost mark: %+v %+v", c, d)
	}
}

func TestAliasApplies(t *testing.T) {
	if !AliasApplies(AliasOriginUser, 3) {
		t.Error("a user alias holds whatever the number of accounts")
	}
	if !AliasApplies(AliasOriginAuto, 1) {
		t.Error("an automatic alias holds with one identified account")
	}
	if AliasApplies(AliasOriginAuto, 2) {
		t.Error("an automatic alias must stop once a second identified account exists")
	}
	if AliasApplies(AliasOriginAuto, 0) {
		t.Error("an automatic alias without identified account does not hold")
	}
}
