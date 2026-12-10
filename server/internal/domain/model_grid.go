package domain

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"path"
	"regexp"
	"strconv"
	"strings"

	"agora/server/models"
)

// versionMark stands for a version number in a model of the grid, and for nothing else:
// neither "-fast", nor "-thinking", nor an effort.
const versionMark = "{version}"

const versionPattern = `(\d+(?:-\d+)*)`

// modelLine is one line of the grid: a model and the level it serves.
type modelLine struct {
	model AvailableModel // Rank, Account, Tool, Effort, SettingsID; ID as written in the file
	// versioned says that ID holds {version}.
	versioned bool
	// full matches a whole normalized model ID, prefix one that starts with it.
	full, prefix *regexp.Regexp
}

// modelGrid holds the shipped lines, in the order of the files.
var modelGrid = mustLoadModelGrid(models.FS)

// ModelFile is the grid of one tool (server/models/<tool>.json).
type ModelFile struct {
	Provider string          `json:"provider"`
	Models   []ModelFileLine `json:"models"`
}

// ModelFileLine gives a model, started at an effort when there is one, its level.
type ModelFileLine struct {
	Model  string `json:"model"`
	Effort string `json:"effort,omitempty"`
	Level  string `json:"level"`
}

func mustLoadModelGrid(fsys fs.FS) []modelLine {
	names, err := fs.Glob(fsys, "*.json")
	if err != nil || len(names) == 0 {
		panic(fmt.Sprintf("model grid: no file: %v", err))
	}
	var out []modelLine
	for _, name := range names {
		raw, err := fs.ReadFile(fsys, name)
		if err != nil {
			panic(fmt.Sprintf("model grid: %v", err))
		}
		lines, err := parseModelFile(strings.TrimSuffix(path.Base(name), ".json"), raw)
		if err != nil {
			panic(fmt.Sprintf("model grid: %s: %v", name, err))
		}
		out = append(out, lines...)
	}
	return out
}

// parseModelFile reads the grid of one tool, and refuses what it does not understand.
func parseModelFile(tool string, raw []byte) ([]modelLine, error) {
	var file ModelFile
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&file); err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, fmt.Errorf("something follows the file's object")
	}
	if prov := ProviderOfTool(tool); prov == "" || NormalizeToolAlias(tool) != tool {
		return nil, fmt.Errorf("unknown tool %q", tool)
	} else if file.Provider != prov {
		return nil, fmt.Errorf("provider %q, want %q", file.Provider, prov)
	}
	seen := make(map[string]bool)
	first := make(map[string]bool)
	out := make([]modelLine, 0, len(file.Models))
	for i, l := range file.Models {
		rank, known := 0, false
		for r, level := range LevelRoles {
			if level == l.Level {
				rank, known = r, true
			}
		}
		id := normalizeModelID(l.Model)
		switch {
		case id == "" || id != strings.ReplaceAll(l.Model, ".", "-") || strings.Count(id, versionMark) > 1:
			return nil, fmt.Errorf("line %d: invalid model %q (lowercase, without a path)", i+1, l.Model)
		case !known:
			return nil, fmt.Errorf("line %d: unknown level %q", i+1, l.Level)
		case l.Effort != "" && effortOrder[l.Effort] == 0:
			return nil, fmt.Errorf("line %d: unknown effort %q", i+1, l.Effort)
		case seen[id+"|"+l.Effort]:
			return nil, fmt.Errorf("line %d: %s is listed twice", i+1, l.Model)
		}
		seen[id+"|"+l.Effort] = true
		expr := strings.Replace(regexp.QuoteMeta(id), regexp.QuoteMeta(versionMark), versionPattern, 1)
		line := modelLine{
			model:     AvailableModel{ID: l.Model, Rank: rank, Account: file.Provider, Tool: tool, Effort: l.Effort},
			versioned: strings.Contains(id, versionMark),
			full:      regexp.MustCompile(`^` + expr + `$`),
			prefix:    regexp.MustCompile(`^(` + expr + `)(?:-.*)?$`),
		}
		if first[id] {
			// The same model at another effort has settings of its own.
			line.model.SettingsID = l.Model + "-" + l.Effort
		}
		first[id] = true
		out = append(out, line)
	}
	return out, nil
}

// normalizeModelID is how models are compared: without path, vendor prefix nor case, and
// with dashes for dots.
func normalizeModelID(modelID string) string {
	return strings.ReplaceAll(CanonicalModelID(modelID), ".", "-")
}

// ShippedModels lists the models the grid names outright: a line with {version} names none
// before a machine declares it (ModelsFor).
func ShippedModels() []AvailableModel {
	out := make([]AvailableModel, 0, len(modelGrid))
	for _, l := range modelGrid {
		if !l.versioned {
			out = append(out, l.model)
		}
	}
	return out
}

// ModelsFor lists the models Agora may pick: those the grid names outright and, for a line
// with {version}, the newest one these installations declare. Such a line gives nothing
// when one named outright serves the same level and is declared too.
func ModelsFor(insts []Installation) []AvailableModel {
	declared := make(map[string]map[string]string)
	for _, inst := range insts {
		tool := strings.ToLower(NormalizeToolAlias(inst.Tool))
		for _, m := range declaredModels(inst.Capabilities) {
			if declared[tool] == nil {
				declared[tool] = make(map[string]string)
			}
			if id := normalizeModelID(m.id); declared[tool][id] == "" {
				declared[tool][id] = m.id
			}
		}
	}
	out := make([]AvailableModel, 0, len(modelGrid))
	for _, l := range modelGrid {
		if !l.versioned {
			out = append(out, l.model)
			continue
		}
		ids := declared[l.model.Tool]
		if l.namedOutright(ids) {
			continue
		}
		newest, best := "", []int(nil)
		for id, raw := range ids {
			m := l.full.FindStringSubmatch(id)
			if m == nil {
				continue
			}
			v := versionNumbers(m[1])
			if c := compareVersions(v, best); newest == "" || c > 0 || (c == 0 && raw < newest) {
				newest, best = raw, v
			}
		}
		if newest == "" {
			continue
		}
		m := l.model
		m.ID = newest
		if m.SettingsID != "" {
			m.SettingsID = newest + "-" + m.Effort
		}
		out = append(out, m)
	}
	return out
}

// namedOutright reports whether a line of the same tool, level and effort names a model of
// this family outright, among the declared ones (which may carry an effort).
func (l modelLine) namedOutright(declared map[string]string) bool {
	for _, o := range modelGrid {
		if o.versioned || o.model.Tool != l.model.Tool || o.model.Rank != l.model.Rank || o.model.Effort != l.model.Effort {
			continue
		}
		id := normalizeModelID(o.model.ID)
		if !l.full.MatchString(id) {
			continue
		}
		for _, suffix := range []string{"", "-medium", "-high", "-low"} {
			if declared[id+suffix] != "" {
				return true
			}
		}
	}
	return false
}

// versionNumbers splits a version; a date ("20261201") says nothing of it.
func versionNumbers(v string) []int {
	var out []int
	for _, part := range strings.Split(v, "-") {
		if n, err := strconv.Atoi(part); err == nil && n < 10000 {
			out = append(out, n)
		}
	}
	return out
}

func compareVersions(a, b []int) int {
	for i := 0; i < len(a) && i < len(b); i++ {
		if a[i] != b[i] {
			return a[i] - b[i]
		}
	}
	return len(a) - len(b)
}

// gridLine is the one rule that says which line of the grid a model falls under, whatever
// it is asked for: the tool's own lines first, else those of the other tools. A line named
// outright wins over one with {version}, a longer one over a shorter one. A model listed at
// several efforts follows the heaviest one its effort reaches; the effort may be the suffix
// of the model ID. A blank tool matches any.
func gridLine(tool, modelID, effort string) (AvailableModel, bool) {
	id := normalizeModelID(modelID)
	if id == "" {
		return AvailableModel{}, false
	}
	eff := strings.ToLower(strings.TrimSpace(effort))
	names := []string{id}
	if eff != "" && !strings.HasSuffix(id, "-"+eff) {
		names = []string{id + "-" + eff, id}
	}
	tools := []string{NormalizeToolAlias(tool)}
	if tools[0] != "" {
		tools = append(tools, "")
	}
	for _, name := range names {
		for _, n := range []string{name, name + "-medium"} {
			for _, t := range tools {
				if line, ok := bestGridLine(t, n, eff); ok {
					return line, true
				}
			}
		}
	}
	return AvailableModel{}, false
}

func bestGridLine(tool, name, effort string) (AvailableModel, bool) {
	var best *modelLine
	base := "" // what the line matched, without what follows it in name
	for i := range modelGrid {
		l := &modelGrid[i]
		if tool != "" && !strings.EqualFold(l.model.Tool, tool) {
			continue
		}
		m := l.prefix.FindStringSubmatch(name)
		if m == nil {
			continue
		}
		if best == nil || (best.versioned && !l.versioned) || (best.versioned == l.versioned && len(m[1]) > len(base)) {
			best, base = l, m[1]
		}
	}
	if best == nil {
		return AvailableModel{}, false
	}
	if effort == "" {
		effort = name[strings.LastIndexByte(name, '-')+1:]
	}
	out := best.model
	for _, l := range modelGrid {
		need := effortOrder[l.model.Effort]
		if l.model.Tool == out.Tool && l.model.ID == best.model.ID &&
			need <= effortOrder[effort] && need > effortOrder[out.Effort] {
			out = l.model
		}
	}
	if best.versioned {
		out.ID = base
		if out.SettingsID != "" {
			out.SettingsID = base + "-" + out.Effort
		}
	}
	return out, true
}

// ToolOfModel returns the tool the grid lists a model under, "" for none.
func ToolOfModel(modelID string) string {
	line, _ := gridLine("", modelID, "")
	return line.Tool
}
