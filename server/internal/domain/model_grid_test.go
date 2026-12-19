package domain

import (
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"odea/server/models"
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
		"unknown provider": `{"provider":"nowhere","models":[]}`,
		"unknown level":    `{"provider":"cursor","models":[{"model":"a","level":"huge"}]}`,
		"unknown effort":   `{"provider":"cursor","models":[{"model":"a","effort":"huge","level":"basic"}]}`,
		"blank model":      `{"provider":"cursor","models":[{"model":"","level":"basic"}]}`,
		"model with path":  `{"provider":"cursor","models":[{"model":"x/a","level":"basic"}]}`,
		"uppercase":        `{"provider":"cursor","models":[{"model":"A","level":"basic"}]}`,
		"two versions":     `{"provider":"cursor","models":[{"model":"a-{version}-{version}","level":"basic"}]}`,
		"duplicate":        `{"provider":"cursor","models":[{"model":"a","level":"basic"},{"model":"a","level":"max"}]}`,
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

func TestParseModelFileAcceptsToolAccountPair(t *testing.T) {
	// A grid file may name a (tool, provider) pair out of the tool's native
	// provider: the provider is the account the lines draw on.
	file, err := parseModelFile("claude-code", []byte(`{"provider":"openrouter","models":[{"model":"claude-opus-5-5","level":"advanced"}]}`))
	if err != nil {
		t.Fatalf("cross-pair grid refused: %v", err)
	}
	if file.Provider != "openrouter" {
		t.Fatalf("provider = %q, want openrouter", file.Provider)
	}
	if _, err := parseModelFile("claude-code", []byte(`{"provider":"nowhere","models":[]}`)); err == nil {
		t.Fatal("unknown provider accepted")
	}
	if _, err := parseModelFile("cursor-agent", []byte(`{"provider":"","models":[]}`)); err == nil {
		t.Fatal("blank provider accepted")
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
	if ids := modelsAt(got, "claude-code", AdvancedRank); ids != "claude-sonnet-5-5 claude-opus-5-5 claude-opus-4-8" {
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
		{"zcode", "account:some-plan/GLM-9.4-Flash", "", "basic"},
		{"zcode", "account:some-plan/GLM-5.3", "", "standard"},
		{"zcode", "account:some-plan/GLM-5.3-Flash", "", "basic"},
		{"zcode", "account:some-plan/GLM-5.4", "", ""},
		{"zcode", "account:some-plan/GLM-9.4", "", ""},
		{"claude-code", "claude-opus-9", "", "advanced"},
		{"claude-code", "claude-opus-9", "high", "expert"},
		{"claude-code", "claude-fable-9", "", "max"},
		{"cursor-agent", "claude-opus-9-high", "", "expert"},
		{"cursor-agent", "claude-fable-9-low", "", "max"}, // ranked by the tool that lists it
		{"claude-code", "claude-mystery-1", "", ""},
		{"cursor-agent", "auto", "", ""},
	} {
		if got := ResolveSessionLevel(c.tool, c.model, c.effort, nil, nil); got != c.want {
			t.Errorf("%s %s at %q = %q, want %q", c.tool, c.model, c.effort, got, c.want)
		}
	}
	if r := GuardModelRank("claude-code", "claude-mystery-1", "", MaxRank, nil, nil); r != MaxRank {
		t.Errorf("an unknown Claude model must still count as max, got %d", r)
	}
}

// Cursor is picked like any other subscription.
func TestCursorIsPickedByItself(t *testing.T) {
	list := ModelsFor([]Installation{declaring("cursor-agent",
		"claude-haiku-5-5-medium", "claude-sonnet-5-5-medium", "claude-opus-5-5-medium", "claude-opus-5-5-high", "claude-fable-5-2-high")})
	accounts := map[string]QuotaAccount{"cursor": filled(10), "anthropic": filled(50), "google": filled(50)}
	if c := NewDefaultArbiter().Choose(list, accounts, AdvancedRank, nil); c == nil || c.Model.ID != "claude-sonnet-5-5-medium" || c.Model.Tool != "cursor-agent" {
		t.Errorf("advanced picked %+v, want the Cursor model of that level", c)
	}
}

// instanceModels loads instance files for the time of a test.
func instanceModels(t *testing.T, files map[string]string) ([]string, []error) {
	t.Helper()
	dir := fstest.MapFS{}
	for name, body := range files {
		dir[name] = &fstest.MapFile{Data: []byte(body)}
	}
	t.Cleanup(func() { modelGrid = gridOf(shippedFiles, nil) })
	return LoadInstanceModels(dir)
}

func TestInstanceModelsWinLineByLine(t *testing.T) {
	tools, problems := instanceModels(t, map[string]string{
		"claude-code.json": `{"provider":"anthropic","models":[
			{"model":"claude-opus-5-5","effort":"high","level":"advanced"},
			{"model":"claude-sonnet-9","level":"advanced"}]}`,
		"README.md": "not a file of models",
	})
	if len(problems) != 0 || strings.Join(tools, " ") != "claude-code" {
		t.Fatalf("tools %v, problems %v", tools, problems)
	}
	for _, c := range []struct{ model, effort, level string }{
		{"claude-opus-5-5", "high", "advanced"},   // replaced
		{"claude-opus-5-5", "medium", "advanced"}, // shipped
		{"claude-sonnet-9", "", "advanced"},       // added, over the shipped {version} line
		{"claude-sonnet-5-5", "", "advanced"},     // shipped
	} {
		if got := ResolveSessionLevel("claude-code", c.model, c.effort, nil, nil); got != c.level {
			t.Errorf("%s at %q = %q, want %q", c.model, c.effort, got, c.level)
		}
	}
	// What the instance adds is picked first; the settings ids do not move.
	if ids := modelsAt(ShippedModels(), "claude-code", AdvancedRank); ids != "claude-sonnet-9 claude-sonnet-5-5 claude-opus-5-5 claude-opus-5-5" {
		t.Errorf("advanced = %q", ids)
	}
	for _, m := range ShippedModels() {
		if m.ID == "claude-opus-5-5" && m.Effort == "high" && m.LevelID() != "claude-opus-5-5-high" {
			t.Errorf("settings id = %q", m.LevelID())
		}
	}
	if got := ResolveSessionLevel("codex", "gpt-6-luna", "", nil, nil); got != "basic" {
		t.Errorf("another tool changed: %q", got)
	}
}

// A file that cannot be used is said, changes nothing, and does not prevent the others.
func TestUnreadableInstanceModels(t *testing.T) {
	tools, problems := instanceModels(t, map[string]string{
		"claude-code.json":  `{"provider":"anthropic","models":[{"model":"claude-sonnet-5-5","level":"huge"}]}`,
		"cursor-agent.json": `{"provider":"cursor","models":[{"model":"claude-sonnet-5-5-medium","level":"advanced"}]}`,
		"nobody.json":       `{"provider":"nobody","models":[]}`,
	})
	if strings.Join(tools, " ") != "cursor-agent" || len(problems) != 2 {
		t.Fatalf("tools %v, problems %v", tools, problems)
	}
	if got := ResolveSessionLevel("claude-code", "claude-sonnet-5-5", "", nil, nil); got != "advanced" {
		t.Errorf("sonnet = %q, want the shipped level", got)
	}
	if got := ResolveSessionLevel("cursor-agent", "claude-sonnet-5-5-medium", "", nil, nil); got != "advanced" {
		t.Errorf("cursor's sonnet = %q, want the instance's level", got)
	}
	if _, problems := LoadInstanceModels(os.DirFS(t.TempDir() + "/absent")); len(problems) != 1 {
		t.Errorf("a missing directory must be said: %v", problems)
	}
}

// zcodeKnownEfforts pins the reasoning effort levels ZCode is known to offer
// for each GLM model family. Asking an effort outside this set (or omitting it)
// makes ZCode fall back silently to its engine default (max).
var zcodeKnownEfforts = map[string][]string{
	"glm-5.4":             {"low", "high", "max"},
	"glm-5.3":             {"low", "high", "max"},
	"glm-5.3-flash":       {"low", "high", "max"},
	"glm-5.2":             {"disabled", "high", "max"},
	"glm-5":               {"disabled", "enabled"},
	"glm-5-turbo":         {"disabled", "enabled"},
	"glm-{version}":       {"low", "high", "max"},
	"glm-{version}-flash": {"low", "high", "max"},
}

func checkZCodeGridEfforts(file ModelFile) error {
	for i, l := range file.Models {
		allowed, ok := zcodeKnownEfforts[l.Model]
		if !ok {
			return fmt.Errorf("line %d: %q is not in zcodeKnownEfforts", i+1, l.Model)
		}
		if l.Effort == "" {
			return fmt.Errorf("line %d: %q omits effort (allowed: %v)", i+1, l.Model, allowed)
		}
		if !slices.Contains(allowed, l.Effort) {
			return fmt.Errorf("line %d: %q asks effort %q, not offered by ZCode (allowed: %v)", i+1, l.Model, l.Effort, allowed)
		}
	}
	return nil
}

func TestZCodeGridEffortsMatchToolCatalog(t *testing.T) {
	raw, err := fs.ReadFile(models.FS, "zcode.json")
	if err != nil {
		t.Fatal(err)
	}
	file, err := parseModelFile("zcode", raw)
	if err != nil {
		t.Fatalf("parse zcode.json: %v", err)
	}
	if err := checkZCodeGridEfforts(file); err != nil {
		t.Fatalf("shipped zcode.json rejected: %v", err)
	}

	wantLines := map[string]ModelFileLine{
		"glm-5.3-flash":       {Model: "glm-5.3-flash", Effort: "low", Level: "basic"},
		"glm-{version}-flash": {Model: "glm-{version}-flash", Effort: "low", Level: "basic"},
		"glm-5.3":             {Model: "glm-5.3", Effort: "low", Level: "standard"},
	}
	if len(file.Models) != len(wantLines) {
		t.Fatalf("zcode.json has %d lines, want %d", len(file.Models), len(wantLines))
	}
	for _, l := range file.Models {
		want, ok := wantLines[l.Model]
		if !ok {
			t.Errorf("zcode.json unexpected line %q", l.Model)
			continue
		}
		if l.Level != want.Level {
			t.Errorf("zcode.json %s level = %q, want %q", l.Model, l.Level, want.Level)
		}
		if l.Effort != want.Effort {
			t.Errorf("zcode.json %s effort = %q, want %q", l.Model, l.Effort, want.Effort)
		}
	}

	// Guard against regressions: unsupported or omitted efforts must be refused.
	for name, line := range map[string]ModelFileLine{
		"glm-5.4 disabled":    {Model: "glm-5.4", Effort: "disabled", Level: "standard"},
		"glm-5.3 medium":      {Model: "glm-5.3", Effort: "medium", Level: "standard"},
		"glm-{version} xhigh": {Model: "glm-{version}", Effort: "xhigh", Level: "standard"},
		"glm-5.3 omitted":     {Model: "glm-5.3", Effort: "", Level: "basic"},
		"glm-5.2 low":         {Model: "glm-5.2", Effort: "low", Level: "basic"},
		"glm-5 high":          {Model: "glm-5", Effort: "high", Level: "basic"},
		"glm-5-turbo low":     {Model: "glm-5-turbo", Effort: "low", Level: "basic"},
		"unknown glm model":   {Model: "glm-9.9", Effort: "high", Level: "standard"},
	} {
		if err := checkZCodeGridEfforts(ModelFile{Provider: "zai", Models: []ModelFileLine{line}}); err == nil {
			t.Errorf("%s: accepted, want rejection", name)
		}
	}
}

func TestZCodeRetiresGLM54FromDefaultGrid(t *testing.T) {
	for _, c := range []struct{ model, effort string }{
		{"glm-5.4", ""},
		{"glm-5.4", "high"},
		{"account:some-plan/GLM-5.4", ""},
	} {
		if got := ResolveSessionLevel("zcode", c.model, c.effort, nil, nil); got != "" {
			t.Errorf("ResolveSessionLevel(zcode, %q, %q) = %q, want empty", c.model, c.effort, got)
		}
	}

	got := ModelsFor([]Installation{declaring("zcode", "GLM-5.4", "GLM-5.3-Flash")})
	for _, m := range got {
		if m.Tool == "zcode" && strings.EqualFold(m.ID, "GLM-5.4") {
			t.Errorf("GLM-5.4 must not be ranked at any level, got %+v", m)
		}
	}
	if ids := modelsAt(got, "zcode", BasicRank); ids != "glm-5.3-flash" {
		t.Errorf("zcode basic = %q, want glm-5.3-flash", ids)
	}
	if ids := modelsAt(got, "zcode", StandardRank); ids != "glm-5.3" {
		t.Errorf("zcode standard = %q, want glm-5.3", ids)
	}
}

// claudeCodeKnownEfforts is the set of reasoning efforts Claude Code is known
// to offer. Asking an effort outside this set (or omitting it on a line that
// must state one) makes Claude Code fall back to its own default.
var claudeCodeKnownEfforts = []string{"low", "medium", "high", "xhigh", "max"}

// claudeCodeEffortLines are the claude-code.json lines that must state an effort.
var claudeCodeEffortLines = map[string]bool{
	"claude-haiku-5-5":        true,
	"claude-haiku-{version}":  true,
	"claude-sonnet-5-5":       true,
	"claude-sonnet-{version}": true,
}

func checkClaudeCodeGridEfforts(file ModelFile) error {
	for i, l := range file.Models {
		if !claudeCodeEffortLines[l.Model] {
			continue // Only the modified lines are checked here.
		}
		if l.Effort == "" {
			return fmt.Errorf("line %d: %q omits effort (allowed: %v)", i+1, l.Model, claudeCodeKnownEfforts)
		}
		if !slices.Contains(claudeCodeKnownEfforts, l.Effort) {
			return fmt.Errorf("line %d: %q asks effort %q, not offered by Claude Code (allowed: %v)", i+1, l.Model, l.Effort, claudeCodeKnownEfforts)
		}
	}
	return nil
}

func TestClaudeCodeGridEffortsMatchToolCatalog(t *testing.T) {
	raw, err := fs.ReadFile(models.FS, "claude-code.json")
	if err != nil {
		t.Fatal(err)
	}
	file, err := parseModelFile("claude-code", raw)
	if err != nil {
		t.Fatalf("parse claude-code.json: %v", err)
	}
	if err := checkClaudeCodeGridEfforts(file); err != nil {
		t.Fatalf("shipped claude-code.json rejected: %v", err)
	}

	type modelLevel struct{ model, level string }
	wantEfforts := map[modelLevel]string{
		{"claude-haiku-5-5", "basic"}:           "low",
		{"claude-haiku-5-5", "standard"}:        "high",
		{"claude-haiku-{version}", "basic"}:     "low",
		{"claude-haiku-{version}", "standard"}:  "high",
		{"claude-sonnet-5-5", "advanced"}:       "medium",
		{"claude-sonnet-{version}", "advanced"}: "medium",
	}
	seen := map[modelLevel]bool{}
	for _, l := range file.Models {
		key := modelLevel{l.Model, l.Level}
		if want, ok := wantEfforts[key]; ok {
			seen[key] = true
			if l.Effort != want {
				t.Errorf("claude-code.json %s (%s) effort = %q, want %q", l.Model, l.Level, l.Effort, want)
			}
		}
	}
	for key := range wantEfforts {
		if !seen[key] {
			t.Errorf("claude-code.json has no line for %q at %s", key.model, key.level)
		}
	}
	// The Fable lines state no effort and must stay that way.
	for _, l := range file.Models {
		if (l.Model == "claude-fable-5-2" || l.Model == "claude-fable-{version}") && l.Effort != "" {
			t.Errorf("claude-code.json %s effort = %q, want empty", l.Model, l.Effort)
		}
	}

	// Guard against regressions: an effort Claude Code does not offer (or an omitted one) must be refused.
	for name, line := range map[string]ModelFileLine{
		"claude-haiku-5-5 disabled":       {Model: "claude-haiku-5-5", Effort: "disabled", Level: "basic"},
		"claude-haiku-5-5 enabled":        {Model: "claude-haiku-5-5", Effort: "enabled", Level: "basic"},
		"claude-haiku-5-5 omitted":        {Model: "claude-haiku-5-5", Effort: "", Level: "basic"},
		"claude-haiku-{version} disabled": {Model: "claude-haiku-{version}", Effort: "disabled", Level: "basic"},
		"claude-sonnet-5-5 enabled":       {Model: "claude-sonnet-5-5", Effort: "enabled", Level: "standard"},
		"claude-sonnet-5-5 omitted":       {Model: "claude-sonnet-5-5", Effort: "", Level: "standard"},
		"claude-sonnet-{version} huge":    {Model: "claude-sonnet-{version}", Effort: "huge", Level: "standard"},
	} {
		if err := checkClaudeCodeGridEfforts(ModelFile{Provider: "anthropic", Models: []ModelFileLine{line}}); err == nil {
			t.Errorf("%s: accepted, want rejection", name)
		}
	}
}

func TestGrokGridLines(t *testing.T) {
	raw, err := fs.ReadFile(models.FS, "grok.json")
	if err != nil {
		t.Fatal(err)
	}
	file, err := parseModelFile("grok", raw)
	if err != nil {
		t.Fatalf("parse grok.json: %v", err)
	}
	if file.Provider != "xai" {
		t.Errorf("grok.json provider = %q, want xai", file.Provider)
	}
	wantLines := map[string]ModelFileLine{
		"grok-4.7":       {Model: "grok-4.7", Level: "basic", UpTo: "standard"},
		"grok-{version}": {Model: "grok-{version}", Level: "basic", UpTo: "standard"},
	}
	if len(file.Models) != len(wantLines) {
		t.Fatalf("grok.json has %d lines, want %d", len(file.Models), len(wantLines))
	}
	for _, l := range file.Models {
		want, ok := wantLines[l.Model]
		if !ok {
			t.Errorf("grok.json unexpected line %q", l.Model)
			continue
		}
		if l.Level != want.Level {
			t.Errorf("grok.json %s level = %q, want %q", l.Model, l.Level, want.Level)
		}
		if l.UpTo != want.UpTo {
			t.Errorf("grok.json %s up_to = %q, want %q", l.Model, l.UpTo, want.UpTo)
		}
		if l.Effort != "" {
			t.Errorf("grok.json %s effort = %q, want empty", l.Model, l.Effort)
		}
	}
}

func TestVibeGridLines(t *testing.T) {
	raw, err := fs.ReadFile(models.FS, "vibe.json")
	if err != nil {
		t.Fatal(err)
	}
	file, err := parseModelFile("vibe", raw)
	if err != nil {
		t.Fatalf("parse vibe.json: %v", err)
	}
	if file.Provider != "mistral" {
		t.Errorf("vibe.json provider = %q, want mistral", file.Provider)
	}
	wantLines := map[string]ModelFileLine{
		"glm-5.3":                  {Model: "glm-5.3", Level: "standard"},
		"mistral-5-0-flash":        {Model: "mistral-5-0-flash", Level: "standard", UpTo: "advanced", Effort: "high"},
		"mistral-5-0-nano":         {Model: "mistral-5-0-nano", Level: "basic", UpTo: "standard"},
		"deepseek-v4-1-flash-1017": {Model: "deepseek-v4-1-flash-1017", Level: "basic", UpTo: "standard"},
	}
	if len(file.Models) != len(wantLines) {
		t.Fatalf("vibe.json has %d lines, want %d", len(file.Models), len(wantLines))
	}
	for i, want := range []string{"mistral-5-0-flash", "mistral-5-0-nano", "deepseek-v4-1-flash-1017"} {
		if file.Models[i].Model != want {
			t.Errorf("vibe.json line %d = %q, want %q", i, file.Models[i].Model, want)
		}
	}
	for _, l := range file.Models {
		want, ok := wantLines[l.Model]
		if !ok {
			t.Errorf("vibe.json unexpected line %q", l.Model)
			continue
		}
		if l.Level != want.Level {
			t.Errorf("vibe.json %s level = %q, want %q", l.Model, l.Level, want.Level)
		}
		if l.UpTo != want.UpTo {
			t.Errorf("vibe.json %s up_to = %q, want %q", l.Model, l.UpTo, want.UpTo)
		}
		if l.Effort != want.Effort {
			t.Errorf("vibe.json %s effort = %q, want %q", l.Model, l.Effort, want.Effort)
		}
	}
}

// At equal quota the file order settles the choice: Flash wins advanced and
// standard, and Nano wins basic, ahead of DeepSeek.
func TestVibeOrderPrefersFlashThenNano(t *testing.T) {
	var vibe []AvailableModel
	for _, m := range ShippedModels() {
		if m.Tool == "vibe" {
			vibe = append(vibe, m)
		}
	}
	a := NewDefaultArbiter()
	for rank, want := range map[int]string{
		AdvancedRank: "mistral-5-0-flash",
		StandardRank: "mistral-5-0-flash",
		BasicRank:    "mistral-5-0-nano",
	} {
		got := a.Choose(vibe, nil, rank, nil)
		if got == nil || got.Model.ID != want {
			t.Errorf("rank %d chose %+v, want %s", rank, got, want)
		}
	}
}

// TestVibeAdvancedOffersFlash checks that Vibe serves the advanced level with
// Mistral 5 Flash at high effort, and drops Mistral Large 4 from automatic picks.
func TestVibeAdvancedOffersFlash(t *testing.T) {
	var vibe []AvailableModel
	for _, m := range ShippedModels() {
		if m.Tool == "vibe" {
			if strings.HasPrefix(m.ID, "mistral-large-") {
				t.Errorf("unexpected automatic pick %q in vibe shipped models", m.ID)
			}
			vibe = append(vibe, m)
		}
	}
	got := NewDefaultArbiter().Choose(vibe, nil, AdvancedRank, nil)
	if got == nil || got.Model.ID != "mistral-5-0-flash" || got.Model.Effort != "high" {
		t.Fatalf("advanced chose %+v, want mistral-5-0-flash at high effort", got)
	}
}

// Vibe names its GLM "zai-glm-5-3": the line "glm-5.3" must reach it, and nothing else.
func TestResolveOfferModelReadsAVendorInTheName(t *testing.T) {
	offered := []string{"mistral-large-4-0", "deepseek-v4-1-flash-1017", "zai-glm-5-3"}
	if got := ResolveOfferModel("glm-5.3", offered); got != "zai-glm-5-3" {
		t.Errorf("glm-5.3 = %q, want zai-glm-5-3", got)
	}
	if got := ResolveOfferModel("glm-5.3", []string{"zai-glm-5-4", "glm-5.3-flash"}); got == "zai-glm-5-4" {
		t.Errorf("glm-5.3 = %q: another version is another model", got)
	}
}

func TestOpenCodeZenGridBasicSelection(t *testing.T) {
	raw, err := fs.ReadFile(models.FS, "opencode__opencode.json")
	if err != nil {
		t.Fatal(err)
	}
	file, err := parseModelFile("opencode__opencode", raw)
	if err != nil {
		t.Fatalf("parse opencode__opencode.json: %v", err)
	}
	if file.Provider != "opencode" {
		t.Errorf("opencode__opencode.json provider = %q, want opencode", file.Provider)
	}
	wantModels := []ModelFileLine{
		{Model: "muse-ember-1.1-free", Level: "basic", UpTo: "standard"},
		{Model: "deepseek-v4.1-flash-free", Level: "basic", UpTo: "standard"},
	}
	if !slices.Equal(file.Models, wantModels) {
		t.Fatalf("opencode__opencode.json models = %+v, want %+v", file.Models, wantModels)
	}

	// Validated OpenCode Zen models resolve to basic; retired slow/broken models are unranked.
	for _, id := range []string{
		"opencode/muse-ember-1.1-free",
		"opencode/deepseek-v4.1-flash-free",
	} {
		if got := ResolveSessionLevel("opencode", id, "", nil, nil); got != "basic" {
			t.Errorf("ResolveSessionLevel(opencode, %q) = %q, want basic", id, got)
		}
	}
	for _, retired := range []string{
		"opencode/big-pickle",
		"opencode/hy4-flash-free",
		"opencode/mimo-v2.6-flash-free",
		"opencode/nemotron-3.5-super-vl-free",
		"opencode/nemotron-3.5-lightning-free",
	} {
		if got := ResolveSessionLevel("opencode", retired, "", nil, nil); got != "" {
			t.Errorf("ResolveSessionLevel(opencode, %q) = %q, want empty (retired)", retired, got)
		}
	}

	// OfferModelAllowed requires the connector's opencode/<model> identifier, never a bare grid name.
	if !OfferModelAllowed("opencode", "opencode/muse-ember-1.1-free") {
		t.Error("OfferModelAllowed must accept opencode/muse-ember-1.1-free")
	}
	if OfferModelAllowed("opencode", "muse-ember-1.1-free") {
		t.Error("OfferModelAllowed must reject bare muse-ember-1.1-free without opencode/ prefix")
	}

	// The free OpenCode Zen models win over paid accounts across basic..standard,
	// and never take advanced from paid models.
	inst := declaring("opencode", "opencode/muse-ember-1.1-free", "opencode/hy4-flash-free", "opencode/deepseek-v4.1-flash-free")
	list := ModelsFor([]Installation{inst, declaring("claude-code", "claude-haiku-5-5", "claude-sonnet-5-5")})
	var candidates []AvailableModel
	for _, m := range list {
		if (m.Tool == "opencode" && m.Account == "opencode") || m.Tool == "claude-code" {
			candidates = append(candidates, m)
		}
	}
	arb := NewDefaultArbiter()
	arb.AccountTiers = map[string]BillingTier{
		"opencode":  BillingTierFree,
		"anthropic": BillingTierPaid,
	}
	accounts := map[string]QuotaAccount{
		"anthropic": filled(10),
	}
	for _, rank := range []int{BasicRank, StandardRank} {
		choice := arb.Choose(candidates, accounts, rank, nil)
		if choice == nil || choice.Model.Tool != "opencode" || choice.Model.Account != "opencode" || choice.Model.ID != "muse-ember-1.1-free" {
			t.Fatalf("rank %d choice = %+v, want opencode/muse-ember-1.1-free from opencode account", rank, choice)
		}
	}
	advChoice := arb.Choose(candidates, accounts, AdvancedRank, nil)
	if advChoice == nil || advChoice.Model.Tool != "claude-code" || advChoice.Model.ID != "claude-sonnet-5-5" {
		t.Fatalf("advanced choice = %+v, want paid claude-sonnet-5-5 (free opencode models must stay capped at standard)", advChoice)
	}
}

func TestRecalibratedProviderGrids(t *testing.T) {
	shipped := ShippedModels()

	// gemini.json: basic -> hydrogen-low; standard -> hydrogen-medium;
	// advanced -> hydrogen-high, then opus and sonnet served by Google;
	// expert -> neon-high first, then neon-medium, hydrogen-xhigh, carbon-high, neon-xhigh.
	if got := modelsAt(shipped, "gemini", BasicRank); got != "gemini-4-hydrogen-low" {
		t.Errorf("gemini basic = %q", got)
	}
	if got := modelsAt(shipped, "gemini", StandardRank); got != "gemini-4-hydrogen-medium" {
		t.Errorf("gemini standard = %q", got)
	}
	if got := modelsAt(shipped, "gemini", AdvancedRank); got != "gemini-4-hydrogen-high claude-opus-5-5 claude-sonnet-5-5" {
		t.Errorf("gemini advanced = %q", got)
	}
	if got := modelsAt(shipped, "gemini", ExpertRank); got != "gemini-4-neon-high gemini-4-neon-medium gemini-4-hydrogen-xhigh gemini-4-carbon-high gemini-4-neon-xhigh" {
		t.Errorf("gemini expert = %q", got)
	}

	// claude-code.json: all 5 tiers covered, sonnet-5-5 medium before opus-5-5 medium at advanced.
	if got := modelsAt(shipped, "claude-code", BasicRank); got != "claude-haiku-5-5" {
		t.Errorf("claude-code basic = %q", got)
	}
	if got := modelsAt(shipped, "claude-code", StandardRank); got != "claude-haiku-5-5" {
		t.Errorf("claude-code standard = %q", got)
	}
	if got := modelsAt(shipped, "claude-code", AdvancedRank); got != "claude-sonnet-5-5 claude-opus-5-5" {
		t.Errorf("claude-code advanced = %q", got)
	}
	if got := modelsAt(shipped, "claude-code", ExpertRank); got != "claude-opus-5-5" {
		t.Errorf("claude-code expert = %q", got)
	}
	if got := modelsAt(shipped, "claude-code", MaxRank); got != "claude-fable-5-2" {
		t.Errorf("claude-code max = %q", got)
	}

	// codex.json: gpt-6.1-terra (standard) BEFORE gpt-6-luna (basic only);
	// gpt-6.3-astra before gpt-6.2-astra at expert; gpt-6.3-astra-max at max.
	var codexModels []AvailableModel
	for _, m := range shipped {
		if m.Tool == "codex" {
			codexModels = append(codexModels, m)
		}
	}
	arb := NewDefaultArbiter()
	if c := arb.Choose(codexModels, nil, StandardRank, nil); c == nil || c.Model.ID != "gpt-6.1-terra" {
		t.Errorf("codex paid standard = %+v, want gpt-6.1-terra", c)
	}
	// ChatGPT Free declares only gpt-6-luna: basic only, standard falls back to it.
	var freeCodex []AvailableModel
	for _, m := range codexModels {
		if m.ID == "gpt-6-luna" {
			freeCodex = append(freeCodex, m)
		}
	}
	if c := arb.Choose(freeCodex, nil, BasicRank, nil); c == nil || c.Model.ID != "gpt-6-luna" {
		t.Errorf("codex free basic = %+v, want gpt-6-luna", c)
	}
	if c := arb.Choose(freeCodex, nil, StandardRank, nil); c != nil {
		t.Errorf("codex free standard = %+v, want none", c)
	}
	if f := NewLevelFallback(StandardRank, "codex", "gpt-6-luna", "", nil, nil, ""); f == nil || f.Obtained != "basic" {
		t.Errorf("codex free standard fallback = %+v, want basic obtained", f)
	}
	if got := modelsAt(shipped, "codex", AdvancedRank); got != "gpt-6.2-sol" {
		t.Errorf("codex advanced = %q", got)
	}
	if got := modelsAt(shipped, "codex", ExpertRank); got != "gpt-6.3-astra gpt-6.2-astra" {
		t.Errorf("codex expert = %q", got)
	}
	if got := modelsAt(shipped, "codex", MaxRank); got != "gpt-6.3-astra-max" {
		t.Errorf("codex max = %q", got)
	}

	// cursor-agent.json: haiku high at standard; composer-2.5 first in advanced, then sonnet and opus.
	cursorList := ModelsFor([]Installation{declaring("cursor-agent",
		"claude-haiku-5-5-low", "claude-haiku-5-5-high", "claude-sonnet-5-5-medium", "composer-2.5",
		"claude-opus-5-5-medium", "claude-opus-5-5-high", "claude-fable-5-2-high")})
	for rank, wantFirst := range map[int]string{
		BasicRank:    "claude-haiku-5-5-low",
		StandardRank: "claude-haiku-5-5-high",
		AdvancedRank: "composer-2.5",
		ExpertRank:   "claude-opus-5-5-high",
		MaxRank:      "claude-fable-5-2-high",
	} {
		var cursorOnly []AvailableModel
		for _, m := range cursorList {
			if m.Tool == "cursor-agent" {
				cursorOnly = append(cursorOnly, m)
			}
		}
		if c := arb.Choose(cursorOnly, nil, rank, nil); c == nil || c.Model.ID != wantFirst {
			t.Errorf("cursor-agent rank %d = %+v, want %s", rank, c, wantFirst)
		}
	}
}

func TestParseModelFileUpToRanges(t *testing.T) {
	// Valid ranges: rank < upToRank < MaxRank.
	for _, tc := range []struct {
		level, upTo string
		wantRank    int
		wantUpTo    int
	}{
		{"basic", "standard", BasicRank, StandardRank},
		{"basic", "advanced", BasicRank, AdvancedRank},
		{"basic", "expert", BasicRank, ExpertRank},
		{"standard", "expert", StandardRank, ExpertRank},
		{"advanced", "expert", AdvancedRank, ExpertRank},
	} {
		raw := fmt.Sprintf(`{"provider":"cursor","models":[{"model":"range-model","level":%q,"up_to":%q}]}`, tc.level, tc.upTo)
		file, err := parseModelFile("cursor-agent", []byte(raw))
		if err != nil {
			t.Fatalf("valid range %s..%s rejected: %v", tc.level, tc.upTo, err)
		}
		lines := (toolModels{tool: "cursor-agent", file: file}).lines()
		if len(lines) != 1 || lines[0].model.Rank != tc.wantRank || lines[0].model.UpToRank != tc.wantUpTo {
			t.Fatalf("range %s..%s lines = %+v, want rank=%d upTo=%d", tc.level, tc.upTo, lines, tc.wantRank, tc.wantUpTo)
		}
	}

	// Invalid ranges: unknown, equal, lower, or reaching/starting at max.
	for name, raw := range map[string]string{
		"up_to unknown":     `{"provider":"cursor","models":[{"model":"a","level":"basic","up_to":"huge"}]}`,
		"up_to max":         `{"provider":"cursor","models":[{"model":"a","level":"basic","up_to":"max"}]}`,
		"expert up_to max":  `{"provider":"cursor","models":[{"model":"a","level":"expert","up_to":"max"}]}`,
		"up_to equal level": `{"provider":"cursor","models":[{"model":"a","level":"standard","up_to":"standard"}]}`,
		"up_to below level": `{"provider":"cursor","models":[{"model":"a","level":"advanced","up_to":"standard"}]}`,
		"max with up_to":    `{"provider":"cursor","models":[{"model":"a","level":"max","up_to":"expert"}]}`,
	} {
		if _, err := parseModelFile("cursor-agent", []byte(raw)); err == nil {
			t.Errorf("%s: accepted, want rejection", name)
		}
	}
}

func TestOpenCodeLocalGridAndExpansion(t *testing.T) {
	raw, err := fs.ReadFile(models.FS, "opencode__local.json")
	if err != nil {
		t.Fatal(err)
	}
	file, err := parseModelFile("opencode__local", raw)
	if err != nil {
		t.Fatalf("parse opencode__local.json: %v", err)
	}
	if file.Provider != "local" {
		t.Errorf("opencode__local.json provider = %q, want local", file.Provider)
	}
	if len(file.Models) != 1 || file.Models[0].Model != "qwen4-35b-a3b" || file.Models[0].Level != "basic" {
		t.Fatalf("opencode__local.json models = %+v, want single qwen4-35b-a3b at basic", file.Models)
	}
	if got := ResolveSessionLevel("opencode", "local-llm/qwen4-35b-a3b", "", nil, nil); got != "basic" {
		t.Errorf("ResolveSessionLevel(opencode, local-llm/qwen4-35b-a3b) = %q, want basic", got)
	}

	// OfferModelAllowed("local", ...) requires a provider/model prefix and refuses bare IDs.
	for _, okID := range []string{"local/qwen4-35b-a3b", "local-llm/qwen4-35b-a3b"} {
		if !OfferModelAllowed("local", okID) {
			t.Errorf("OfferModelAllowed(local, %q) = false, want true", okID)
		}
	}
	for _, badID := range []string{"qwen4-35b-a3b", "/qwen4-35b-a3b", "local/", ""} {
		if OfferModelAllowed("local", badID) {
			t.Errorf("OfferModelAllowed(local, %q) = true, want false", badID)
		}
	}

	base := []AvailableModel{
		{ID: "qwen4-35b-a3b", Rank: BasicRank, Account: "local", Tool: "opencode"},
		{ID: "big-pickle", Rank: BasicRank, Account: "opencode", Tool: "opencode"},
	}

	// With empty accounts, catalog is unchanged.
	unchanged := ExpandLocalGridModels(base, nil)
	if len(unchanged) != 2 || unchanged[0].Account != "local" || unchanged[1].Account != "opencode" {
		t.Fatalf("with nil accounts: got %+v", unchanged)
	}

	// With non-empty accounts and zero local accounts, "local" lines are filtered out.
	noLocal := ExpandLocalGridModels(base, []ToolAccount{
		{ID: 1, Provider: "opencode", Type: AccountTypeSubscription, BillingTier: BillingTierFree},
		{ID: 2, Provider: "anthropic", Type: AccountTypeSubscription, BillingTier: BillingTierPaid},
	})
	if len(noLocal) != 1 || noLocal[0].Account != "opencode" || noLocal[0].ID != "big-pickle" {
		t.Fatalf("with non-empty accounts and no local account: got %+v, want only opencode/big-pickle", noLocal)
	}

	// With two distinct local accounts (and one duplicate provider), local lines duplicate onto each.
	expanded := ExpandLocalGridModels(base, []ToolAccount{
		{ID: 1, Provider: "local-gpu", Type: AccountTypeLocal, BillingTier: BillingTierLocal},
		{ID: 2, Provider: "local-cpu", Type: AccountTypeLocal},
		{ID: 3, Provider: "LOCAL-GPU", Type: AccountTypeLocal, BillingTier: BillingTierLocal},
		{ID: 4, Provider: "opencode", Type: AccountTypeSubscription, BillingTier: BillingTierFree},
	})
	if len(expanded) != 3 {
		t.Fatalf("expanded len = %d, want 3: %+v", len(expanded), expanded)
	}
	if expanded[0].Account != "local-gpu" || expanded[0].ID != "qwen4-35b-a3b" ||
		expanded[1].Account != "local-cpu" || expanded[1].ID != "qwen4-35b-a3b" ||
		expanded[2].Account != "opencode" || expanded[2].ID != "big-pickle" {
		t.Fatalf("expanded = %+v", expanded)
	}
}
