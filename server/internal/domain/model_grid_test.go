package domain

import (
	"io/fs"
	"strings"
	"testing"

	"agora/server/models"
)

func declaring(tool string, ids ...string) Installation {
	return Installation{Tool: tool, Capabilities: []byte(`{"models":["` + strings.Join(ids, `","`) + `"]}`)}
}

// modelsAt lists the models of a tool at a rank, in order.
func modelsAt(list []AvailableModel, tool string, rank int) string {
	var ids []string
	for _, m := range list {
		if m.Tool == tool && m.Rank == rank {
			ids = append(ids, m.ID)
		}
	}
	return strings.Join(ids, " ")
}

// Every shipped file must load: the server panics at start-up on one it cannot read.
func TestShippedModelFiles(t *testing.T) {
	names, err := fs.Glob(models.FS, "*.json")
	if err != nil || len(names) == 0 {
		t.Fatalf("no shipped file: %v", err)
	}
	for _, name := range names {
		raw, err := fs.ReadFile(models.FS, name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := parseModelFile(strings.TrimSuffix(name, ".json"), raw); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestParseModelFileRefusesWhatItDoesNotUnderstand(t *testing.T) {
	for name, raw := range map[string]string{
		"unknown field":    `{"provider":"cursor","use":"backup","models":[]}`,
		"wrong provider":   `{"provider":"google","models":[]}`,
		"unknown level":    `{"provider":"cursor","models":[{"model":"a","level":"huge"}]}`,
		"unknown effort":   `{"provider":"cursor","models":[{"model":"a","effort":"huge","level":"fast"}]}`,
		"blank model":      `{"provider":"cursor","models":[{"model":"","level":"fast"}]}`,
		"model with path":  `{"provider":"cursor","models":[{"model":"x/a","level":"fast"}]}`,
		"uppercase":        `{"provider":"cursor","models":[{"model":"A","level":"fast"}]}`,
		"two versions":     `{"provider":"cursor","models":[{"model":"a-{version}-{version}","level":"fast"}]}`,
		"duplicate":        `{"provider":"cursor","models":[{"model":"a","level":"fast"},{"model":"a","level":"max"}]}`,
		"something after":  `{"provider":"cursor","models":[]} {}`,
		"not even an JSON": `models`,
	} {
		if _, err := parseModelFile("cursor-agent", []byte(raw)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := parseModelFile("nobody-knows", []byte(`{"provider":"","models":[]}`)); err == nil {
		t.Error("unknown tool accepted")
	}
}

func TestVersionLineTakesTheNewestDeclaredVersion(t *testing.T) {
	got := ModelsFor([]Installation{declaring("cursor-agent",
		"auto", "claude-opus-4-8-medium", "claude-opus-5-5-medium", "claude-opus-5-medium",
		"claude-opus-9-medium-fast", "claude-opus-9-thinking-medium", "claude-opus-9-max", "grok-9-medium")})
	if ids := modelsAt(got, "cursor-agent", AdvancedRank); ids != "claude-opus-5-5-medium" {
		t.Fatalf("advanced = %q, want the newest plain version", ids)
	}
	// A date is not a version.
	got = ModelsFor([]Installation{declaring("claude-code", "claude-opus-4-20250514", "claude-opus-4-8")})
	if ids := modelsAt(got, "claude-code", AdvancedRank); ids != "claude-opus-5-5 claude-opus-4-8" {
		t.Fatalf("advanced = %q", ids)
	}
}

func TestLineNamedOutrightWinsOverAVersionLine(t *testing.T) {
	got := ModelsFor([]Installation{declaring("claude-code", "claude-opus-5-5", "claude-opus-7")})
	if ids := modelsAt(got, "claude-code", ExpertRank); ids != "claude-opus-5-5" {
		t.Fatalf("expert = %q, want only the model named outright", ids)
	}
	// Not declared any more: the newest version takes over, at its effort.
	got = ModelsFor([]Installation{declaring("claude-code", "claude-opus-7")})
	found := false
	for _, m := range got {
		if m.ID == "claude-opus-7" && m.Rank == ExpertRank {
			found = m.Effort == "high" && m.LevelID() == "claude-opus-7-high"
		}
	}
	if !found {
		t.Fatalf("no expert entry for the new version in %+v", got)
	}
}

func TestNewVersionInheritsTheLevelOfItsFamily(t *testing.T) {
	for _, c := range []struct{ tool, model, effort, want string }{
		{"zcode", "account:some-plan/GLM-9.4", "", "fast"},
		{"claude-code", "claude-opus-9", "", "advanced"},
		{"claude-code", "claude-opus-9", "high", "expert"},
		{"claude-code", "claude-fable-9", "", "max"},
		{"cursor-agent", "claude-opus-9-high", "", "expert"},
		{"cursor-agent", "claude-fable-9-low", "", "max"}, // ranked by the tool that lists it
		{"claude-code", "claude-mystery-1", "", ""},
		{"cursor-agent", "auto", "", ""},
	} {
		if got := ResolveSessionLevel(c.tool, c.model, c.effort, nil); got != c.want {
			t.Errorf("%s %s at %q = %q, want %q", c.tool, c.model, c.effort, got, c.want)
		}
	}
	if r := GuardModelRank("claude-code", "claude-mystery-1", nil); r != MaxRank {
		t.Errorf("an unknown Claude model must still count as max, got %d", r)
	}
}

// A subscription used only when named is never picked by itself, at any level.
func TestCursorIsNotPickedByItself(t *testing.T) {
	list := ModelsFor([]Installation{declaring("cursor-agent",
		"claude-haiku-5-5-medium", "claude-sonnet-5-5-medium", "claude-opus-5-5-medium", "claude-opus-5-5-high", "claude-fable-5-2-high")})
	arb := NewDefaultArbiter()
	arb.Positions = map[string]AccountPosition{"cursor": PositionNamed}
	for _, rank := range AllLevelRanks {
		if c := arb.Choose(list, nil, rank, nil, nil); c != nil && c.Model.Tool == "cursor-agent" {
			t.Errorf("rank %d picked %s", rank, c.Model.ID)
		}
	}
	if c := arb.AnyPosition().Choose(ModelsOffered(list, []Installation{{Tool: "cursor-agent"}}, true), nil, StandardRank, nil, nil); c == nil || c.Model.ID != "claude-sonnet-5-5-medium" {
		t.Errorf("a client project must still get its model, got %+v", c)
	}
}
