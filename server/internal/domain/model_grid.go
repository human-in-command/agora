package domain

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"regexp"
	"strconv"
	"strings"

	"odea/server/models"
)

// versionMark stands for a version number in a model of the grid, and for nothing else:
// neither "-fast", nor "-thinking", nor an effort.
const versionMark = "{version}"

const versionPattern = `(\d+(?:-\d+)*)`

// modelLine is one line of the grid: a model and the level it serves. Model ids are matched
// against data files (an id pattern per line), never by a rule written for one model name.
type modelLine struct {
	model AvailableModel // Rank, Account, Tool, Effort, SettingsID; ID as written in the file
	// versioned says that ID holds {version}.
	versioned bool
	// full matches a whole normalized model ID, prefix one that starts with it.
	full, prefix *regexp.Regexp
}

// shippedFiles are the files of the binary; modelGrid holds the lines in force, in the
// order of the files: the shipped ones, until LoadInstanceModels adds the instance's.
var (
	shippedFiles = mustReadModelFiles(models.FS)
	modelGrid    = gridOf(shippedFiles, nil)
)

// ModelFile is the grid of one (tool, provider) pair
// (server/models/<tool>.json or server/models/<tool>__<provider>.json).
type ModelFile struct {
	Provider string          `json:"provider"`
	Models   []ModelFileLine `json:"models"`
}

// ModelFileLine gives a model, started at an effort when there is one, its level
// and optional upper level bound (up_to).
type ModelFileLine struct {
	Model  string `json:"model"`
	Effort string `json:"effort,omitempty"`
	Level  string `json:"level"`
	UpTo   string `json:"up_to,omitempty"`
}

// toolModels is the file of one (tool, provider) pair.
type toolModels struct {
	tool string
	file ModelFile
}

func (f toolModels) gridKey() string {
	return f.tool + "|" + f.file.Provider
}

// splitModelFileStem parses a grid filename stem into (tool, providerSuffix, hasSuffix).
// Multi-provider grid files use the "<tool>__<provider>" convention.
func splitModelFileStem(stem string) (tool, providerSuffix string, hasSuffix bool) {
	if t, p, ok := strings.Cut(stem, "__"); ok {
		return t, p, true
	}
	return stem, "", false
}

func mustReadModelFiles(fsys fs.FS) []toolModels {
	files, problems := readModelFiles(fsys)
	if len(files) == 0 || len(problems) > 0 {
		panic(fmt.Sprintf("model grid: %d file(s), %v", len(files), problems))
	}
	return files
}

// readModelFiles reads the files of a directory; one that cannot be used is left out and
// said in the problems.
func readModelFiles(fsys fs.FS) (files []toolModels, problems []error) {
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, []error{err}
	}
	for _, e := range entries {
		stem, isModels := strings.CutSuffix(e.Name(), ".json")
		if !isModels {
			continue
		}
		raw, err := fs.ReadFile(fsys, e.Name())
		if err == nil {
			var file ModelFile
			if file, err = parseModelFile(stem, raw); err == nil {
				tool, _, _ := splitModelFileStem(stem)
				files = append(files, toolModels{tool: tool, file: file})
				continue
			}
		}
		problems = append(problems, fmt.Errorf("%s: %w", e.Name(), err))
	}
	return files, problems
}

// LoadInstanceModels puts the instance's own files over the shipped ones, line by line: a
// line for the same model and effort replaces the shipped one, any other comes before
// them. It returns the tools read and what was left out; a file that cannot be used changes
// nothing. Called at start-up, before anything reads the grid.
func LoadInstanceModels(fsys fs.FS) (tools []string, problems []error) {
	files, problems := readModelFiles(fsys)
	for _, f := range files {
		tools = append(tools, f.tool)
	}
	modelGrid = gridOf(shippedFiles, files)
	return tools, problems
}

func gridOf(shipped, instance []toolModels) []modelLine {
	own := make(map[string][]ModelFileLine)
	for _, f := range instance {
		own[f.gridKey()] = f.file.Models
	}
	var out []modelLine
	done := make(map[string]bool)
	for _, f := range append(append([]toolModels(nil), shipped...), instance...) {
		k := f.gridKey()
		if done[k] {
			continue
		}
		done[k] = true
		if lines := own[k]; len(lines) > 0 {
			f.file.Models = append([]ModelFileLine(nil), f.file.Models...)
			merged := len(f.file.Models)
			at := make(map[string]int)
			for i, l := range f.file.Models {
				at[l.key()] = i
			}
			for _, l := range lines {
				if i, ok := at[l.key()]; ok {
					f.file.Models[i] = l
				} else {
					f.file.Models = append(f.file.Models, l)
				}
			}
			// The instance's lines come after while the settings ids are given, so that
			// those of the shipped lines do not change; then they go first.
			all := f.lines()
			out = append(append(out, all[merged:]...), all[:merged]...)
			continue
		}
		out = append(out, f.lines()...)
	}
	return out
}

// key says what a line is about: two lines of a tool with the same one are the same line.
func (l ModelFileLine) key() string { return normalizeModelID(l.Model) + "|" + l.Effort }

// lines turns a file already checked into lines of the grid.
func (f toolModels) lines() []modelLine {
	first := make(map[string]bool)
	out := make([]modelLine, 0, len(f.file.Models))
	for _, l := range f.file.Models {
		id := normalizeModelID(l.Model)
		expr := strings.Replace(regexp.QuoteMeta(id), regexp.QuoteMeta(versionMark), versionPattern, 1)
		rank, _ := rankOfLevel(l.Level)
		upToRank := 0
		if l.UpTo != "" {
			upToRank, _ = rankOfLevel(l.UpTo)
		}
		line := modelLine{
			model:     AvailableModel{ID: l.Model, Rank: rank, UpToRank: upToRank, Account: f.file.Provider, Tool: f.tool, Effort: l.Effort},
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
	return out
}

func rankOfLevel(level string) (int, bool) {
	for rank, name := range LevelRoles {
		if name == level {
			return rank, true
		}
	}
	return 0, false
}

// extraGridProviders are providers that are valid in grid files even when not
// the sole default value in providerOfTool (e.g. multi-provider tools and local endpoints).
var extraGridProviders = map[string]bool{
	"opencode": true,
	"local":    true,
	"kilo":     true,
	"requesty": true,
}

// knownGridProvider reports whether prov is a provider a tool draws on
// — the providers a grid line's account may name.
func knownGridProvider(prov string) bool {
	if extraGridProviders[prov] {
		return true
	}
	for _, p := range providerOfTool {
		if p == prov {
			return true
		}
	}
	return false
}

// parseModelFile reads the grid of one (tool, provider) pair, and refuses what it does not understand.
// stem is either "<tool>" or "<tool>__<provider>" (in which case suffix must match file.Provider).
func parseModelFile(stem string, raw []byte) (ModelFile, error) {
	var file ModelFile
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&file); err != nil {
		return ModelFile{}, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return ModelFile{}, fmt.Errorf("something follows the file's object")
	}
	tool, suffix, hasSuffix := splitModelFileStem(stem)
	// A grid file names a (tool, provider) pair: the provider is the account the
	// lines draw on, which need not be the tool's native provider — a tool can
	// be served by another provider's account. Both sides must be known.
	if ProviderOfTool(tool) == "" || NormalizeToolAlias(tool) != tool {
		return ModelFile{}, fmt.Errorf("unknown tool %q", tool)
	}
	prov := strings.ToLower(strings.TrimSpace(file.Provider))
	if !knownGridProvider(prov) {
		return ModelFile{}, fmt.Errorf("unknown provider %q", file.Provider)
	}
	if hasSuffix && (suffix == "" || suffix != prov) {
		return ModelFile{}, fmt.Errorf("filename provider suffix %q does not match provider %q", suffix, prov)
	}
	file.Provider = prov
	seen := make(map[string]bool)
	for i, l := range file.Models {
		id := normalizeModelID(l.Model)
		rank, known := rankOfLevel(l.Level)
		switch {
		case id == "" || id != strings.ReplaceAll(l.Model, ".", "-") || strings.Count(id, versionMark) > 1:
			return ModelFile{}, fmt.Errorf("line %d: invalid model %q (lowercase, without a path)", i+1, l.Model)
		case !known:
			return ModelFile{}, fmt.Errorf("line %d: unknown level %q", i+1, l.Level)
		case l.Effort != "" && effortOrder[l.Effort] == 0:
			return ModelFile{}, fmt.Errorf("line %d: unknown effort %q", i+1, l.Effort)
		case seen[l.key()]:
			return ModelFile{}, fmt.Errorf("line %d: %s is listed twice", i+1, l.Model)
		}
		if l.UpTo != "" {
			upToRank, ok := rankOfLevel(l.UpTo)
			if !ok {
				return ModelFile{}, fmt.Errorf("line %d: unknown up_to level %q", i+1, l.UpTo)
			}
			if upToRank <= rank || upToRank >= MaxRank {
				return ModelFile{}, fmt.Errorf("line %d: invalid up_to %q for level %q (must be strictly above level and below max)", i+1, l.UpTo, l.Level)
			}
		}
		seen[l.key()] = true
	}
	return file, nil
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

// ModelsFor lists the models Odea may pick: those the grid names outright and, for a line
// with {version}, the newest one these installations declare. Such a line gives nothing
// when one named outright serves the same level and is declared too.
func ModelsFor(insts []Installation) []AvailableModel {
	declared := make(map[string]map[string]string)
	for _, inst := range insts {
		tool := strings.ToLower(NormalizeToolAlias(inst.Tool))
		addDeclared := func(list []declaredModel) {
			for _, m := range list {
				if declared[tool] == nil {
					declared[tool] = make(map[string]string)
				}
				if id := normalizeModelID(m.id); declared[tool][id] == "" {
					declared[tool][id] = m.id
				}
			}
		}
		addDeclared(declaredModels(inst.Capabilities))
		for _, ia := range inst.Accounts {
			if len(ia.Models) > 0 {
				addDeclared(declaredModelsFromArray(ia.Models))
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
		if o.versioned || o.model.Tool != l.model.Tool || o.model.Account != l.model.Account || o.model.Rank != l.model.Rank || o.model.Effort != l.model.Effort {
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
	return gridLineForAccount(tool, "", modelID, effort)
}

// gridLineForProvider resolves a named model of one (tool, provider) strictly
// within that provider's own lines of the tool: a name shared by two providers
// of the same tool ("free" on opencode) never leaks the other provider's line,
// and a name no line of this provider carries resolves to nothing.
func gridLineForProvider(tool, provider, modelID, effort string) (AvailableModel, bool) {
	provider = strings.ToLower(strings.TrimSpace(provider))
	if provider == "" {
		return gridLine(tool, modelID, effort)
	}
	return gridLineForAccount(tool, provider, modelID, effort)
}

func gridLineForAccount(tool, account, modelID, effort string) (AvailableModel, bool) {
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
				if line, ok := bestGridLineForAccount(t, account, n, eff); ok {
					return line, true
				}
			}
		}
	}
	return AvailableModel{}, false
}

func bestGridLine(tool, name, effort string) (AvailableModel, bool) {
	return bestGridLineForAccount(tool, "", name, effort)
}

func bestGridLineForAccount(tool, account, name, effort string) (AvailableModel, bool) {
	var best *modelLine
	base := "" // what the line matched, without what follows it in name
	for i := range modelGrid {
		l := &modelGrid[i]
		if tool != "" && !strings.EqualFold(l.model.Tool, tool) {
			continue
		}
		if account != "" && !strings.EqualFold(l.model.Account, account) {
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
		if l.model.Tool == out.Tool && l.model.Account == out.Account && l.model.ID == best.model.ID &&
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

// ExpandLocalGridModels duplicates every grid line whose Account is "local" onto
// each distinct provider in accounts whose effective billing tier is BillingTierLocal.
// When accounts is empty, catalog is returned unchanged; when accounts is non-empty
// and contains no local account, "local" lines are filtered out.
func ExpandLocalGridModels(catalog []AvailableModel, accounts []ToolAccount) []AvailableModel {
	if len(accounts) == 0 {
		return catalog
	}
	var localProviders []string
	seen := make(map[string]bool)
	for _, acc := range accounts {
		if EffectiveAccountBillingTier(acc) != BillingTierLocal {
			continue
		}
		prov := strings.ToLower(strings.TrimSpace(acc.Provider))
		if prov == "" || seen[prov] {
			continue
		}
		seen[prov] = true
		localProviders = append(localProviders, prov)
	}
	out := make([]AvailableModel, 0, len(catalog))
	for _, m := range catalog {
		if strings.EqualFold(strings.TrimSpace(m.Account), "local") {
			for _, prov := range localProviders {
				dup := m
				dup.Account = prov
				out = append(out, dup)
			}
			continue
		}
		out = append(out, m)
	}
	return out
}
