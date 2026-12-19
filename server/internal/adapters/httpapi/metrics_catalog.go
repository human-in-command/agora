package httpapi

import (
	"context"
	"encoding/json"
	"math"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	contextWindow1M      = 1_000_000
	contextWindowGemini1 = 1_048_576
	metricStaleReception = 600 * time.Second
	metricStaleValue     = 3600 * time.Second
)

var (
	// Identifier formats (date suffix, level suffix), not rules by model name.
	reModelDateSuffix  = regexp.MustCompile(`^(.+)-\d{8}$`)
	reModelLevelSuffix = regexp.MustCompile(`-(low|medium|high|xhigh|max)$`)
)

// DeclaredModelWindow is a model context window entry reported by a host connector
// inside installations.capabilities->'models'.
type DeclaredModelWindow struct {
	ID     string
	Window int
}

// ResolvedWindow describes a resolved context window along with its provenance.
type ResolvedWindow struct {
	Value       *int
	Source      string
	Reliability string
	Note        string
}

type catalogModelEntry struct {
	Window      int
	Reliability string
	Source      string
}

var builtinModelCatalog = map[string]catalogModelEntry{
	"claude-opus-5-5":   {Window: 1_000_000, Reliability: "official", Source: "Anthropic API documentation (Current Models)"},
	"claude-opus-5":     {Window: 1_000_000, Reliability: "official", Source: "Anthropic API documentation (Current Models)"},
	"claude-opus-4-8":   {Window: 1_000_000, Reliability: "official", Source: "Anthropic API documentation (Current Models)"},
	"claude-opus-4-7":   {Window: 1_000_000, Reliability: "official", Source: "Anthropic API documentation (Current Models)"},
	"claude-opus-4-6":   {Window: 1_000_000, Reliability: "official", Source: "Anthropic API documentation (Current Models)"},
	"claude-opus-4-5":   {Window: 200_000, Reliability: "official", Source: "Anthropic API documentation (Current Models)"},
	"claude-opus-4":     {Window: 200_000, Reliability: "official", Source: "Anthropic API documentation (Current Models)"},
	"claude-sonnet-5-5": {Window: 1_000_000, Reliability: "observed", Source: "Claude Code real session modelUsage.contextWindow"},
	"claude-sonnet-5":   {Window: 1_000_000, Reliability: "official", Source: "Anthropic API documentation (Current Models)"},
	"claude-sonnet-4-6": {Window: 1_000_000, Reliability: "official", Source: "Anthropic API documentation (Current Models)"},
	"claude-sonnet-4-5": {Window: 200_000, Reliability: "official", Source: "Anthropic API documentation (Current Models)"},
	"claude-sonnet-4":   {Window: 200_000, Reliability: "official", Source: "Anthropic API documentation (Current Models)"},
	"claude-haiku-4-5":  {Window: 200_000, Reliability: "official", Source: "Anthropic API documentation (Current Models)"},
	"claude-fable-5-1":  {Window: 1_000_000, Reliability: "official", Source: "Anthropic API documentation (Current Models)"},
	"claude-fable-5":    {Window: 1_000_000, Reliability: "official", Source: "Anthropic API documentation (Current Models)"},
	"glm-5.3":           {Window: 1_000_000, Reliability: "observed", Source: "ZCode builtin provider configuration"},
	"glm-5.3-flash":     {Window: 1_000_000, Reliability: "observed", Source: "ZCode builtin provider configuration"},
}

type windowFamilyRule struct {
	pattern     *regexp.Regexp
	window      int
	reliability string
	source      string
}

var builtinWindowFamilies = []windowFamilyRule{
	{
		pattern:     regexp.MustCompile(`^claude-(sonnet|opus|fable)-5`),
		window:      1_000_000,
		reliability: "official",
		source:      "Anthropic API documentation (Current Models)",
	},
	{
		pattern:     regexp.MustCompile(`^claude-haiku-5`),
		window:      1_000_000,
		reliability: "official",
		source:      "Anthropic API documentation (Current Models)",
	},
	{
		pattern:     regexp.MustCompile(`^glm-5`),
		window:      1_000_000,
		reliability: "observed",
		source:      "ZCode builtin provider configuration",
	},
	{
		pattern:     regexp.MustCompile(`^gemini-(4-|3|2\.5|pro-orchestrator)`),
		window:      contextWindowGemini1,
		reliability: "observed",
		source:      "Gemini 1M context window family",
	},
}

func modelLookupShapes(m string) []string {
	out := []string{m}
	if idx := strings.LastIndexByte(m, '/'); idx >= 0 && idx+1 < len(m) {
		out = append(out, m[idx+1:])
	}
	baseLen := len(out)
	for i := 0; i < baseLen; i++ {
		if sub := reModelDateSuffix.FindStringSubmatch(out[i]); len(sub) == 2 {
			out = append(out, sub[1])
		}
	}
	return out
}

func normalizeModelKey(model string) string {
	m := strings.ToLower(strings.TrimSpace(model))
	m = strings.TrimSuffix(m, "[1m]")
	return m
}

func lookupDeclaredWindow(model string, declared []DeclaredModelWindow) (int, bool) {
	if model == "" || len(declared) == 0 {
		return 0, false
	}
	m := normalizeModelKey(model)
	shapes := make(map[string]struct{}, 4)
	for _, s := range modelLookupShapes(m) {
		shapes[s] = struct{}{}
	}
	for _, d := range declared {
		if d.Window < 1 || d.ID == "" {
			continue
		}
		for _, ds := range modelLookupShapes(normalizeModelKey(d.ID)) {
			if _, ok := shapes[ds]; ok {
				return d.Window, true
			}
		}
	}
	return 0, false
}

func lookupCatalogModel(model string) (catalogModelEntry, bool) {
	if model == "" {
		return catalogModelEntry{}, false
	}
	m := normalizeModelKey(model)
	for _, shape := range modelLookupShapes(m) {
		if entry, ok := builtinModelCatalog[shape]; ok {
			return entry, true
		}
	}
	return catalogModelEntry{}, false
}

func lookupFamilyWindow(model string) (ResolvedWindow, bool) {
	if model == "" {
		return ResolvedWindow{}, false
	}
	m := normalizeModelKey(model)
	rawShapes := modelLookupShapes(m)
	shapes := make([]string, 0, len(rawShapes))
	for _, s := range rawShapes {
		shapes = append(shapes, reModelLevelSuffix.ReplaceAllString(s, ""))
	}
	for _, rule := range builtinWindowFamilies {
		for _, s := range shapes {
			if rule.pattern.MatchString(s) {
				v := rule.window
				return ResolvedWindow{
					Value:       &v,
					Source:      "family",
					Reliability: rule.reliability,
					Note:        rule.source,
				}, true
			}
		}
	}
	return ResolvedWindow{}, false
}

// resolveContextWindow applies the ordered provenance chain:
// 1. Explicit adapter-reported context_max ("adapter" / "observed")
// 2. Host-declared model window from installation capabilities ("connector" / nil)
// 3. Claude Code "[1m]" suffix ("modele" / "official")
// 4. Built-in exact model catalog ("catalogue" / entry reliability)
// 5. Built-in model family pattern ("family" / rule reliability)
// 6. Unknown (nil window).
func resolveContextWindow(model string, explicitMax *int, declared []DeclaredModelWindow) ResolvedWindow {
	if explicitMax != nil && *explicitMax > 0 {
		v := *explicitMax
		return ResolvedWindow{
			Value:       &v,
			Source:      "adapter",
			Reliability: "observed",
		}
	}
	trimmed := strings.TrimSpace(model)
	if w, ok := lookupDeclaredWindow(trimmed, declared); ok {
		v := w
		return ResolvedWindow{
			Value:  &v,
			Source: "connector",
		}
	}
	if trimmed != "" && strings.HasSuffix(strings.ToLower(trimmed), "[1m]") {
		v := contextWindow1M
		return ResolvedWindow{
			Value:       &v,
			Source:      "modele",
			Reliability: "official",
			Note:        "Claude Code [1m] suffix: 1M context window",
		}
	}
	if entry, ok := lookupCatalogModel(trimmed); ok {
		v := entry.Window
		return ResolvedWindow{
			Value:       &v,
			Source:      "catalogue",
			Reliability: entry.Reliability,
			Note:        entry.Source,
		}
	}
	if fam, ok := lookupFamilyWindow(trimmed); ok {
		return fam
	}
	note := ""
	if trimmed != "" {
		note = "unknown window (neither measured, catalogued, nor matched by a known family)"
	}
	return ResolvedWindow{Note: note}
}

func normalizeMetricNature(raw string, agentType string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "fill", "remplissage":
		return "fill"
	case "cumulative", "cumul":
		return "cumulative"
	}
	switch strings.ToLower(strings.TrimSpace(agentType)) {
	case "cursor", "cursor-agent", "codex":
		return "cumulative"
	default:
		return "fill"
	}
}

func normalizeMetricState(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "failed", "echec":
		return "failed"
	case "ok":
		return "ok"
	default:
		return "ok"
	}
}

// SessionMetricsInput holds all inputs needed to build the enriched UI metrics object.
type SessionMetricsInput struct {
	Model          *string
	AgentType      string
	ContextUsed    *int
	ContextMax     *int
	Nature         *string
	State          *string
	Reason         *string
	MeasuredAt     *time.Time
	MeasuredFor    *time.Time
	EndedAt        *time.Time
	InTurn         *bool
	LastSeenAt     *time.Time
	DeclaredModels []DeclaredModelWindow
}

func derefString(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// sessionMetricsView is the `metrics` object of a session line. The measured
// shape carries all seventeen keys; the failed shape only the eight shared
// ones, so the two wire shapes are two structs behind one interface. A nil
// interface encodes to null, exactly like the former nil map value.
type sessionMetricsView interface {
	isSessionMetricsView()
	metricsPercent() *int
}

// sessionMetricsMeasured is the measured shape: every key is always present,
// the nullable ones as null.
type sessionMetricsMeasured struct {
	Model                 *string `json:"model"`
	Nature                string  `json:"nature"`
	State                 string  `json:"state"`
	Reason                *string `json:"reason"`
	ContextUsed           *int    `json:"context_used"`
	ContextMax            *int    `json:"context_max"`
	ContextMaxSource      *string `json:"context_max_source"`
	ContextMaxReliability *string `json:"context_max_reliability"`
	ContextMaxNote        *string `json:"context_max_note"`
	Percent               *int    `json:"percent"`
	InTurnMeasured        *bool   `json:"in_turn_measured"`
	InTurn                *bool   `json:"in_turn"`
	MeasuredAt            *string `json:"measured_at"`
	MeasuredFor           *string `json:"measured_for"`
	AgeS                  *int    `json:"age_s"`
	Stale                 bool    `json:"stale"`
	ValueStale            bool    `json:"value_stale"`
}

func (sessionMetricsMeasured) isSessionMetricsView()  {}
func (m sessionMetricsMeasured) metricsPercent() *int { return m.Percent }

// sessionMetricsFailed is the failed shape: only the eight shared keys appear.
type sessionMetricsFailed struct {
	Model       *string `json:"model"`
	Nature      string  `json:"nature"`
	State       string  `json:"state"`
	Reason      *string `json:"reason"`
	MeasuredAt  *string `json:"measured_at"`
	ContextUsed *int    `json:"context_used"`
	ContextMax  *int    `json:"context_max"`
	Percent     *int    `json:"percent"`
}

func (sessionMetricsFailed) isSessionMetricsView()  {}
func (m sessionMetricsFailed) metricsPercent() *int { return m.Percent }

// buildSessionMetricsView returns the enriched metrics JSON object matching the UI contract,
// or nil when no measurement or failure has been recorded.
func buildSessionMetricsView(now time.Time, in SessionMetricsInput) sessionMetricsView {
	state := normalizeMetricState(derefString(in.State))
	nature := normalizeMetricNature(derefString(in.Nature), in.AgentType)
	if state == "failed" {
		return sessionMetricsFailed{
			Model:      in.Model,
			Nature:     nature,
			State:      "failed",
			Reason:     in.Reason,
			MeasuredAt: nullableTimeStr(in.MeasuredAt),
		}
	}
	if in.MeasuredAt == nil && in.ContextUsed == nil && in.ContextMax == nil &&
		in.Nature == nil && in.State == nil && in.Reason == nil && in.InTurn == nil {
		return nil
	}

	win := resolveContextWindow(derefString(in.Model), in.ContextMax, in.DeclaredModels)

	var pct *int
	if nature != "cumulative" && in.ContextUsed != nil && win.Value != nil && *win.Value > 0 {
		p := int(math.Round(100.0 * float64(*in.ContextUsed) / float64(*win.Value)))
		if p <= 100 {
			pct = &p
		}
	}

	var freshInTurn *bool
	if in.InTurn != nil {
		fresh := false
		if *in.InTurn {
			ref := in.MeasuredAt
			if ref == nil {
				ref = in.LastSeenAt
			}
			if ref != nil && now.Sub(*ref) <= inTurnBusyWindow {
				fresh = true
			}
		}
		freshInTurn = &fresh
	}

	stale := false
	var ageS *int
	if in.MeasuredAt != nil {
		secs := int(math.Round(now.Sub(*in.MeasuredAt).Seconds()))
		if secs < 0 {
			secs = 0
		}
		ageS = &secs
		if in.EndedAt == nil && now.Sub(*in.MeasuredAt) > metricStaleReception {
			stale = true
		}
	}

	valueRef := in.MeasuredFor
	if valueRef == nil {
		valueRef = in.MeasuredAt
	}
	valueStale := valueRef != nil && now.Sub(*valueRef) > metricStaleValue

	return sessionMetricsMeasured{
		Model:                 in.Model,
		Nature:                nature,
		State:                 state,
		Reason:                in.Reason,
		ContextUsed:           in.ContextUsed,
		ContextMax:            win.Value,
		ContextMaxSource:      nullableStrPtr(win.Source),
		ContextMaxReliability: nullableStrPtr(win.Reliability),
		ContextMaxNote:        nullableStrPtr(win.Note),
		Percent:               pct,
		InTurnMeasured:        in.InTurn,
		InTurn:                freshInTurn,
		MeasuredAt:            nullableTimeStr(in.MeasuredAt),
		MeasuredFor:           nullableTimeStr(in.MeasuredFor),
		AgeS:                  ageS,
		Stale:                 stale,
		ValueStale:            valueStale,
	}
}

type machineToolKey struct {
	machineID int64
	tool      string
}

func parseDeclaredModelsJSON(raw []byte) []DeclaredModelWindow {
	if len(raw) == 0 {
		return nil
	}
	var items []struct {
		ID      string `json:"id"`
		Window  int    `json:"window"`
		Fenetre int    `json:"fenetre"`
	}
	if err := json.Unmarshal(raw, &items); err != nil || len(items) == 0 {
		return nil
	}
	out := make([]DeclaredModelWindow, 0, len(items))
	for _, it := range items {
		w := it.Window
		if w <= 0 {
			w = it.Fenetre
		}
		if it.ID != "" && w > 0 {
			out = append(out, DeclaredModelWindow{ID: it.ID, Window: w})
		}
	}
	return out
}

func parseInstallationModelsFromCaps(capsRaw []byte) []DeclaredModelWindow {
	if len(capsRaw) == 0 {
		return nil
	}
	var root map[string]json.RawMessage
	if err := json.Unmarshal(capsRaw, &root); err != nil || root == nil {
		return nil
	}
	if raw, ok := root["models"]; ok {
		return parseDeclaredModelsJSON(raw)
	}
	if raw, ok := root["modeles"]; ok {
		return parseDeclaredModelsJSON(raw)
	}
	return nil
}

func loadInstallationDeclaredModels(ctx context.Context, db *pgxpool.Pool, machineIDs []int64) map[machineToolKey][]DeclaredModelWindow {
	out := make(map[machineToolKey][]DeclaredModelWindow)
	if db == nil || len(machineIDs) == 0 {
		return out
	}
	rows, err := db.Query(ctx, `
		SELECT machine_id, LOWER(tool), COALESCE(capabilities->'models', capabilities->'modeles')
		FROM installations
		WHERE machine_id = ANY($1::bigint[])
		  AND (capabilities->'models' IS NOT NULL OR capabilities->'modeles' IS NOT NULL)
	`, machineIDs)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var mid int64
		var tool string
		var raw []byte
		if rows.Scan(&mid, &tool, &raw) == nil {
			if parsed := parseDeclaredModelsJSON(raw); len(parsed) > 0 {
				out[machineToolKey{machineID: mid, tool: tool}] = parsed
			}
		}
	}
	return out
}

func lookupDeclaredModelsForSession(m map[machineToolKey][]DeclaredModelWindow, machineID int64, agentType string) []DeclaredModelWindow {
	if len(m) == 0 || machineID <= 0 {
		return nil
	}
	t := strings.ToLower(strings.TrimSpace(agentType))
	if list, ok := m[machineToolKey{machineID: machineID, tool: t}]; ok {
		return list
	}
	// Handle legacy/canonical aliases such as cursor-agent <-> cursor or claude <-> claude-code.
	switch t {
	case "cursor-agent":
		return m[machineToolKey{machineID: machineID, tool: "cursor"}]
	case "cursor":
		return m[machineToolKey{machineID: machineID, tool: "cursor-agent"}]
	case "claude":
		return m[machineToolKey{machineID: machineID, tool: "claude-code"}]
	case "claude-code":
		return m[machineToolKey{machineID: machineID, tool: "claude"}]
	}
	return nil
}
