package codex

// The model catalog, the current model and the spawn's reasoning effort:
//
//   - The catalog (`contract.ModelCatalog`): the daemon's `model/list` — the
//     models the tool accepts at spawn, with the default it announces — read
//     when the daemon is joined; otherwise the tool's own cache
//     (`<home>/models_cache.json`, the entries it marks `visibility ==
//     "list"`). The tool's section in the machine configuration can replace
//     everything ("modeles"). The read is kept six hours; a failure is not
//     retried before five minutes and keeps the last list read.
//   - The current model (`contract.ReadsModel`): the daemon's `thread/read`
//     (`model`), with the model asked at spawn (the launch record, launch.go)
//     when the daemon cannot answer.
//   - The effort: the reasoning level asked at spawn is set on the thread
//     (`reasoningEffort` at thread/start: the thread's default, served by
//     every turn) and repeated at the first turn (`effort` at turn/start) and
//     on the queued turns that follow (`effort` at thread/queue/add,
//     daemon.go), so it serves each turn, not the first alone. The model and
//     the effort asked at spawn ride in the launch record (spawnModelEffort).

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"agora/connector/internal/contract"
)

// ModelListMethod: the daemon method that lists the models.
const ModelListMethod = "model/list"

// Rates of the catalog cache (the other adapters'; the daemon list and the
// local cache both change slowly).
const (
	modelsFreshness = 6 * time.Hour
	modelsRetry     = 5 * time.Minute
)

// modelRe: a model identifier as the tool writes it and as Agora accepts it
// (the server's `RE_MODELE`); the slugs of the local cache (`gpt-6-luna`,
// `gpt-5.6-luna`…) match it.
var modelRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/@+\[\]-]{0,99}$`)

// modelEntry: one model of the daemon's `model/list` or of the local cache.
// The two sources spell the same facts differently across daemon versions, so
// every spelling the tool is known to write is read; unknown fields are
// ignored.
type modelEntry struct {
	Slug               string `json:"slug"`
	ID                 string `json:"id"`
	Model              string `json:"model"`
	Name               string `json:"name"`
	DisplayName        string `json:"displayName"`
	DisplayNameSnake   string `json:"display_name"`
	Label              string `json:"label"`
	Visibility         string `json:"visibility"`
	Default            *bool  `json:"default"`
	IsDefault          *bool  `json:"isDefault"`
	IsDefaultSnake     *bool  `json:"is_default"`
	ContextWindow      *int64 `json:"contextWindow"`
	MaxContextWindow   *int64 `json:"maxContextWindow"`
	ContextWindowSnake *int64 `json:"context_window"`
	MaxContextSnake    *int64 `json:"max_context_window"`
}

// catalog: the entry as a catalog model; ok is false for an unusable
// identifier, and for an entry the tool does not list (`visibility` said, and
// not "list" — the daemon's list and the local cache both carry hidden
// entries).
func (e modelEntry) catalog() (contract.CatalogModel, bool) {
	id := strings.TrimSpace(firstStr(e.Slug, e.ID, e.Model, e.Name))
	if !modelRe.MatchString(id) {
		return contract.CatalogModel{}, false
	}
	if v := strings.TrimSpace(e.Visibility); v != "" && v != "list" {
		return contract.CatalogModel{}, false
	}
	label := firstStr(e.DisplayName, e.DisplayNameSnake, e.Label)
	if label == "" && e.Name != "" && e.Name != id {
		label = e.Name
	}
	label = strings.TrimSpace(contract.Truncate(strings.Join(strings.Fields(label), " "), contract.MaxModelLabel))
	def := false
	for _, p := range []*bool{e.Default, e.IsDefault, e.IsDefaultSnake} {
		if p != nil && *p {
			def = true
		}
	}
	window := 0
	for _, p := range []*int64{e.ContextWindow, e.MaxContextWindow, e.ContextWindowSnake, e.MaxContextSnake} {
		if p != nil && *p >= 1 && *p <= contract.MaxModelWindow {
			window = int(*p)
			break
		}
	}
	return contract.CatalogModel{ID: id, Label: label, Default: def, Window: window}, true
}

func firstStr(ss ...string) string {
	for _, s := range ss {
		if strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}

// modelListEntries (pure): the entries of a `model/list` answer (or of the
// local cache): under `data` or `models`, a bare array stands too; a bare
// string entry is an identifier alone.
func modelListEntries(raw json.RawMessage) []modelEntry {
	var env struct {
		Data   []json.RawMessage `json:"data"`
		Models []json.RawMessage `json:"models"`
	}
	_ = json.Unmarshal(raw, &env)
	items := env.Data
	if len(items) == 0 {
		items = env.Models
	}
	if len(items) == 0 {
		var arr []json.RawMessage
		if json.Unmarshal(raw, &arr) == nil {
			items = arr
		}
	}
	out := make([]modelEntry, 0, len(items))
	for _, it := range items {
		var e modelEntry
		if json.Unmarshal(it, &e) == nil {
			out = append(out, e)
			continue
		}
		var s string
		if json.Unmarshal(it, &s) == nil {
			out = append(out, modelEntry{Slug: s})
		}
	}
	return out
}

// catalogFromEntries (pure): the catalog of the entries, in source order,
// without duplicates, contract.MaxModels at most; the default is the one the
// source announces, otherwise the first listed (the tool's own order).
func catalogFromEntries(entries []modelEntry) []contract.CatalogModel {
	var out []contract.CatalogModel
	seen := map[string]bool{}
	for _, e := range entries {
		m, ok := e.catalog()
		if !ok || seen[m.ID] {
			continue
		}
		seen[m.ID] = true
		out = append(out, m)
		if len(out) >= contract.MaxModels {
			break
		}
	}
	hasDef := false
	for _, m := range out {
		if m.Default {
			hasDef = true
			break
		}
	}
	if !hasDef && len(out) > 0 {
		out[0].Default = true
	}
	return out
}

// cacheModels (pure): the tool's local model cache (`models_cache.json`).
func cacheModels(data []byte) []contract.CatalogModel {
	return catalogFromEntries(modelListEntries(data))
}

// daemonModelsPage (pure): one `model/list` answer: its raw entries and the
// cursor of the next page ("" when there is none).
func daemonModelsPage(raw json.RawMessage) ([]modelEntry, string) {
	var env struct {
		NextCursor string `json:"nextCursor"`
	}
	_ = json.Unmarshal(raw, &env)
	return modelListEntries(raw), env.NextCursor
}

// CatalogModels: contract.ModelCatalog. The machine configuration first,
// then the daemon's list (cached), the local cache, nothing last.
func (c *Codex) CatalogModels() []contract.CatalogModel {
	if l := contract.ConfModels(c.conf); l != nil {
		return l
	}
	c.mmu.Lock()
	defer c.mmu.Unlock()
	fresh := len(c.modelsRead) > 0 && time.Since(c.modelsTriedAt) < modelsFreshness
	if !fresh && (c.modelsTriedAt.IsZero() || time.Since(c.modelsTriedAt) >= modelsRetry) {
		if l, err := c.readCatalog(); len(l) > 0 {
			c.modelsRead = l
		} else if err != nil {
			c.say("model catalog not re-read: " + contract.Truncate(err.Error(), 200))
		}
		c.modelsTriedAt = time.Now()
	}
	return append([]contract.CatalogModel(nil), c.modelsRead...)
}

// RefreshModels: contract.ModelsRefresher. The list is read again at the next
// declaration (the connection came back: a list read while it was cut is only
// the fallback).
func (c *Codex) RefreshModels() {
	c.mmu.Lock()
	defer c.mmu.Unlock()
	c.modelsRead, c.modelsTriedAt = nil, time.Time{}
}

// readCatalog: the daemon's `model/list`, else the tool's local cache.
func (c *Codex) readCatalog() ([]contract.CatalogModel, error) {
	l, daemonErr := c.readDaemonModels()
	if len(l) > 0 {
		return l, nil
	}
	b, err := os.ReadFile(filepath.Join(c.home, "models_cache.json"))
	if err != nil {
		switch {
		case daemonErr != nil:
			return nil, fmt.Errorf("%v; local cache: %v", daemonErr, err)
		default:
			return nil, err
		}
	}
	if l := cacheModels(b); len(l) > 0 {
		return l, nil
	}
	if daemonErr != nil {
		return nil, daemonErr
	}
	return nil, fmt.Errorf("no readable model in %s", filepath.Join(c.home, "models_cache.json"))
}

// readDaemonModels: `model/list` on the joined daemon, page after page when
// the daemon paginates (`nextCursor`), contract.MaxModels at most.
func (c *Codex) readDaemonModels() ([]contract.CatalogModel, error) {
	d := c.daemonIfStarted()
	if d == nil {
		return nil, fmt.Errorf("Codex daemon not joined")
	}
	if ready, _, _ := d.State(); !ready {
		return nil, ErrDaemonMissing
	}
	params := map[string]any{}
	var entries []modelEntry
	for page := 0; page < 32; page++ {
		raw, err := d.Do(ModelListMethod, params, requestTimeout)
		if err != nil {
			return nil, err
		}
		list, next := daemonModelsPage(raw)
		entries = append(entries, list...)
		if next == "" {
			break
		}
		params = map[string]any{"cursor": next}
	}
	return catalogFromEntries(entries), nil
}

// ReadModel: contract.ReadsModel — the model the thread serves, read from the
// daemon (`thread/read`); without a joined daemon, the model asked at spawn
// (the launch record); "": not known.
func (c *Codex) ReadModel(s *contract.LocalSession) (string, error) {
	if s == nil {
		return "", nil
	}
	if d := c.daemonIfStarted(); d != nil {
		if ready, _, _ := d.State(); ready {
			if th, err := d.ReadThread(s.Key); err == nil {
				if m := strings.TrimSpace(th.Model); m != "" {
					return m, nil
				}
			}
		}
	}
	if r, ok := readLaunchRecord(c.mailboxes, s.Key); ok {
		return strings.TrimSpace(r.Model), nil
	}
	return "", nil
}

// ReadModelCondition: contract.ReadsModel.
func (*Codex) ReadModelCondition(*contract.LocalSession) string { return "" }

// spawnModelEffort: the model and the reasoning effort asked at the spawn of
// `thread` (its launch record, launch.go); empty for a thread this connector
// did not spawn, or that asked for neither. Used to repeat them on each
// following turn (daemon.go, Deposit).
func (c *Codex) spawnModelEffort(thread string) (model, effort string) {
	if r, ok := readLaunchRecord(c.mailboxes, thread); ok {
		return strings.TrimSpace(r.Model), strings.TrimSpace(r.Effort)
	}
	return "", ""
}

var _ contract.ModelCatalog = (*Codex)(nil)
var _ contract.ModelsRefresher = (*Codex)(nil)
var _ contract.ReadsModel = (*Codex)(nil)
