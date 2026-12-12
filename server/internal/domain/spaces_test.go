package domain

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"agora/shared/apiv3"
)

func TestNormalizeSpaceKey(t *testing.T) {
	t.Parallel()

	valid := []struct {
		in   string
		want string
	}{
		{"work", "work"},
		{"  Personal  ", "personal"},
		{"default", "default"},
		{"client-a", "client-a"},
		{"lab-2026", "lab-2026"},
		{"a", "a"},
		{"12-34", "12-34"},
		{strings.Repeat("a", SpaceKeyMax), strings.Repeat("a", SpaceKeyMax)},
	}
	for _, tc := range valid {
		got, ok := NormalizeSpaceKey(tc.in)
		if !ok || got != tc.want {
			t.Errorf("NormalizeSpaceKey(%q) = (%q, %v), want (%q, true)", tc.in, got, ok, tc.want)
		}
	}

	invalid := []string{
		"",
		"   ",
		"all",
		"ALL",
		"  All ",
		"123",
		"0",
		"-leading",
		"trailing-",
		"double--hyphen",
		"under_score",
		"has space",
		"slash/key",
		"accenté",
		strings.Repeat("a", SpaceKeyMax+1),
	}
	for _, in := range invalid {
		if got, ok := NormalizeSpaceKey(in); ok || got != "" {
			t.Errorf("NormalizeSpaceKey(%q) = (%q, %v), want (\"\", false)", in, got, ok)
		}
	}
}

func TestDeriveSpaceKey(t *testing.T) {
	t.Parallel()

	cases := []struct {
		label string
		want  string
		ok    bool
	}{
		{"Défaut", "defaut", true},
		{"Pro", "pro", true},
		{"Perso", "perso", true},
		{"Projets clients (2026)", "projets-clients-2026", true},
		{"  R&D / Labo  ", "r-d-labo", true},
		{"Œuvre d'été", "oeuvre-d-ete", true},
		{"Æther Straße", "aether-strasse", true},
		{"All", "", false},
		{"  ALL  ", "", false},
		{"12345", "", false},
		{"!!!", "", false},
		{"", "", false},
		{strings.Repeat("alpha-", 10), strings.TrimRight(strings.Repeat("alpha-", 10)[:SpaceKeyMax], "-"), true},
	}
	for _, tc := range cases {
		got, ok := DeriveSpaceKey(tc.label)
		if ok != tc.ok || got != tc.want {
			t.Errorf("DeriveSpaceKey(%q) = (%q, %v), want (%q, %v)", tc.label, got, ok, tc.want, tc.ok)
		}
		if ok {
			if norm, normOK := NormalizeSpaceKey(got); !normOK || norm != got {
				t.Errorf("DeriveSpaceKey(%q) produced non-canonical key %q", tc.label, got)
			}
		}
	}
}

func TestCheckSpaceLabel(t *testing.T) {
	t.Parallel()

	if got, ref := CheckSpaceLabel("  Client Acme  "); ref != nil || got != "Client Acme" {
		t.Fatalf("CheckSpaceLabel valid = (%q, %v), want (\"Client Acme\", nil)", got, ref)
	}
	for _, bad := range []string{"", "   ", strings.Repeat("x", SpaceLabelMax+1), "line1\nline2"} {
		if _, ref := CheckSpaceLabel(bad); ref == nil || ref.HTTPStatus() != 422 || ref.Code != apiv3.CodeInvalidField {
			t.Errorf("CheckSpaceLabel(%q) = %v, want 422 invalid_field", bad, ref)
		}
	}
}

func TestParseSpaceMode(t *testing.T) {
	t.Parallel()

	valid := []struct {
		in   string
		want string
	}{
		{"", SpaceKeyAll},
		{"   ", SpaceKeyAll},
		{"all", SpaceKeyAll},
		{"  ALL ", SpaceKeyAll},
		{"work", "work"},
		{"  Client-A ", "client-a"},
		{"default", SpaceKeyDefault},
	}
	for _, tc := range valid {
		got, ok := ParseSpaceMode(tc.in)
		if !ok || got != tc.want {
			t.Errorf("ParseSpaceMode(%q) = (%q, %v), want (%q, true)", tc.in, got, ok, tc.want)
		}
	}

	for _, bad := range []string{"123", "bad/key", "-bad", "bad--key"} {
		if got, ok := ParseSpaceMode(bad); ok || got != "" {
			t.Errorf("ParseSpaceMode(%q) = (%q, %v), want (\"\", false)", bad, got, ok)
		}
	}
}

func TestNormalizeSpaceKeysAndUnion(t *testing.T) {
	t.Parallel()

	got, ok := NormalizeSpaceKeys([]string{"Work", "client-a", "work"})
	if !ok || !reflect.DeepEqual(got, []string{"client-a", "work"}) {
		t.Fatalf("NormalizeSpaceKeys = (%#v, %v), want ([client-a work], true)", got, ok)
	}
	empty, ok := NormalizeSpaceKeys(nil)
	if !ok || empty == nil || len(empty) != 0 {
		t.Fatalf("NormalizeSpaceKeys(nil) = (%#v, %v), want (non-nil empty, true)", empty, ok)
	}
	if _, ok := NormalizeSpaceKeys([]string{"work", "all"}); ok {
		t.Fatal("NormalizeSpaceKeys must reject reserved 'all'")
	}

	union := UnionSpaceKeys([][]string{{"work", "bad/key"}, {"personal", "work"}, {"all", "client-a"}})
	wantUnion := []string{"client-a", "personal", "work"}
	if !reflect.DeepEqual(union, wantUnion) {
		t.Fatalf("UnionSpaceKeys = %#v, want %#v", union, wantUnion)
	}
}

func TestSpaceSetDerivationAndMerge(t *testing.T) {
	t.Parallel()

	// Empty project list -> unclassified (empty keys, AllSpaces=false).
	if got := ThreadSpaceSet(nil); got.AllSpaces || len(got.Keys) != 0 {
		t.Fatalf("ThreadSpaceSet(nil) = %+v, want empty unclassified", got)
	}

	// Classified + unclassified project -> keeps classified spaces.
	got := ThreadSpaceSet([]SpaceSet{
		{Keys: []string{"work"}},
		{Keys: []string{}},
		{Keys: []string{"client-a", "work"}},
	})
	if got.AllSpaces || !reflect.DeepEqual(got.Keys, []string{"client-a", "work"}) {
		t.Fatalf("ThreadSpaceSet mixed = %+v, want keys=[client-a work] allSpaces=false", got)
	}

	// Any AllSpaces project makes the thread AllSpaces=true.
	gotAll := ThreadSpaceSet([]SpaceSet{
		{Keys: []string{"work"}},
		{AllSpaces: true},
	})
	if !gotAll.AllSpaces || !reflect.DeepEqual(gotAll.Keys, []string{"work"}) {
		t.Fatalf("ThreadSpaceSet with allSpaces = %+v, want keys=[work] allSpaces=true", gotAll)
	}

	// Merge unions keys and AllSpaces.
	merged := MergeSpaceSets(
		SpaceSet{Keys: []string{"work"}, AllSpaces: false},
		SpaceSet{Keys: []string{"personal"}, AllSpaces: true},
	)
	if !merged.AllSpaces || !reflect.DeepEqual(merged.Keys, []string{"personal", "work"}) {
		t.Fatalf("MergeSpaceSets = %+v, want keys=[personal work] allSpaces=true", merged)
	}
}

func TestSpaceVisibility(t *testing.T) {
	t.Parallel()

	// Unfiltered mode shows everything.
	if !SpaceVisible([]string{"work"}, false, "") || !SpaceVisible([]string{"work"}, false, SpaceKeyAll) {
		t.Fatal("unfiltered mode must show all items")
	}
	// AllSpaces is always visible.
	if !SpaceVisible([]string{"work"}, true, "personal") || !SpaceVisible(nil, true, "client-a") {
		t.Fatal("allSpaces item must stay visible under any space filter")
	}
	// Unclassified item (no valid space key) is never hidden.
	if !SpaceVisible(nil, false, "work") || !SpaceVisible([]string{"bad/key"}, false, "work") {
		t.Fatal("unclassified item must stay visible under any space filter")
	}
	// Classified item matches only its spaces.
	if !SpaceVisible([]string{"work", "client-a"}, false, "client-a") {
		t.Fatal("item carrying requested space must be visible")
	}
	if SpaceVisible([]string{"work", "client-a"}, false, "personal") {
		t.Fatal("item outside requested space must be hidden")
	}

	// TeamSpaceVisible: empty team stays visible; otherwise visible if any thread or availability is visible.
	if !TeamSpaceVisible(nil, nil, "work") {
		t.Fatal("team without threads or availabilities must stay visible")
	}
	if TeamSpaceVisible([]SpaceSet{{Keys: []string{"personal"}}}, []SpaceSet{{Keys: []string{"lab"}}}, "work") {
		t.Fatal("team with no work-visible thread or availability must be hidden")
	}
	if !TeamSpaceVisible([]SpaceSet{{Keys: []string{"personal"}}}, []SpaceSet{{AllSpaces: true}}, "work") {
		t.Fatal("team with an all_spaces availability must stay visible")
	}

	// ForeignSessionSpaceSet: any all_spaces or unclassified thread keeps the session visible everywhere.
	if got := ForeignSessionSpaceSet(nil); got.AllSpaces || len(got.Keys) != 0 {
		t.Fatalf("ForeignSessionSpaceSet(nil) = %+v, want unclassified", got)
	}
	if got := ForeignSessionSpaceSet([]SpaceSet{{Keys: []string{"work"}}, {AllSpaces: true}}); !got.AllSpaces {
		t.Fatalf("ForeignSessionSpaceSet with allSpaces thread = %+v, want AllSpaces=true", got)
	}
	if got := ForeignSessionSpaceSet([]SpaceSet{{Keys: []string{"work"}}, {Keys: []string{}}}); got.AllSpaces || len(got.Keys) != 0 {
		t.Fatalf("ForeignSessionSpaceSet with unclassified thread = %+v, want unclassified", got)
	}
	gotForeign := ForeignSessionSpaceSet([]SpaceSet{{Keys: []string{"work"}}, {Keys: []string{"client-a"}}})
	if gotForeign.AllSpaces || !reflect.DeepEqual(gotForeign.Keys, []string{"client-a", "work"}) {
		t.Fatalf("ForeignSessionSpaceSet classified = %+v, want [client-a work]", gotForeign)
	}
}

func TestCheckDeleteSpace(t *testing.T) {
	t.Parallel()

	t.Run("default space is refused even with confirm=true", func(t *testing.T) {
		t.Parallel()
		for _, sp := range []Space{
			{Key: SpaceKeyDefault, Label: "Défaut", IsDefault: true},
			{Key: SpaceKeyDefault, Label: "Défaut", IsDefault: false},
			{Key: "custom", Label: "Custom", IsDefault: true},
		} {
			ref := CheckDeleteSpace(sp, nil, true)
			if ref == nil {
				t.Fatalf("expected refusal for default space %+v", sp)
			}
			if ref.HTTPStatus() != 409 || ref.Code != apiv3.CodeSpaceIsDefault {
				t.Fatalf("status=%d code=%q, want 409 %q", ref.HTTPStatus(), ref.Code, apiv3.CodeSpaceIsDefault)
			}
			if !errors.Is(ref, ErrConflict) {
				t.Fatalf("expected ErrConflict, got %v", ref.Kind)
			}
			if ref.Why != "The default space cannot be deleted." {
				t.Fatalf("why = %q", ref.Why)
			}
			if ref.WhatToDo != "Rename it or delete another space." {
				t.Fatalf("what_to_do = %q", ref.WhatToDo)
			}
		}
	})

	t.Run("empty non-default space deletes without confirmation", func(t *testing.T) {
		t.Parallel()
		sp := Space{Key: "lab", Label: "Lab"}
		if ref := CheckDeleteSpace(sp, nil, false); ref != nil {
			t.Fatalf("unexpected refusal for empty space: %v", ref)
		}
	})

	t.Run("non-empty space without confirm returns 409 space_in_use sorted", func(t *testing.T) {
		t.Parallel()
		sp := Space{Key: "work", Label: "Pro"}
		affected := []ProjectSpaceRef{
			{ID: 3, DisplayName: "zeta"},
			{ID: 1, DisplayName: "alpha"},
			{ID: 2, DisplayName: "beta"},
		}
		ref := CheckDeleteSpace(sp, affected, false)
		if ref == nil {
			t.Fatal("expected space_in_use refusal")
		}
		if ref.HTTPStatus() != 409 || ref.Code != apiv3.CodeSpaceInUse {
			t.Fatalf("status=%d code=%q, want 409 %q", ref.HTTPStatus(), ref.Code, apiv3.CodeSpaceInUse)
		}
		if !errors.Is(ref, ErrPreFlightRequired) {
			t.Fatalf("expected ErrPreFlightRequired, got %v", ref.Kind)
		}
		wantWhy := `Space "Pro" still carries 3 project(s): alpha, beta, zeta.`
		if ref.Why != wantWhy {
			t.Fatalf("why = %q, want %q", ref.Why, wantWhy)
		}
		wantWhat := "Move them to other spaces, or retry with confirm=true: they will fall back to the default space."
		if ref.WhatToDo != wantWhat {
			t.Fatalf("what_to_do = %q, want %q", ref.WhatToDo, wantWhat)
		}
	})

	t.Run("non-empty space caps preview at 10 sorted projects with overflow count", func(t *testing.T) {
		t.Parallel()
		sp := Space{Key: "clients", Label: "Clients"}
		affected := make([]ProjectSpaceRef, 0, 13)
		for i := 13; i >= 1; i-- {
			affected = append(affected, ProjectSpaceRef{
				ID:          int64(i),
				DisplayName: fmt.Sprintf("proj-%02d", i),
			})
		}
		ref := CheckDeleteSpace(sp, affected, false)
		if ref == nil {
			t.Fatal("expected space_in_use refusal")
		}
		wantWhy := `Space "Clients" still carries 13 project(s): proj-01, proj-02, proj-03, proj-04, proj-05, proj-06, proj-07, proj-08, proj-09, proj-10 (+3 more).`
		if ref.Why != wantWhy {
			t.Fatalf("why = %q, want %q", ref.Why, wantWhy)
		}
		if gotCount := ref.Details["project_count"]; gotCount != 13 {
			t.Fatalf("details.project_count = %v, want 13", gotCount)
		}
		if gotMore := ref.Details["more"]; gotMore != 3 {
			t.Fatalf("details.more = %v, want 3", gotMore)
		}
	})

	t.Run("non-empty space with confirm=true succeeds", func(t *testing.T) {
		t.Parallel()
		sp := Space{Key: "work", Label: "Pro"}
		affected := []ProjectSpaceRef{{ID: 1, DisplayName: "alpha"}}
		if ref := CheckDeleteSpace(sp, affected, true); ref != nil {
			t.Fatalf("unexpected refusal with confirm=true: %v", ref)
		}
	})
}
