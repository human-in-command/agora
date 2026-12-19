package httpapi

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"time"

	"odea/server/internal/domain"
	"odea/server/internal/ports"
	"odea/shared/apiv3"
)

var defaultSessionCapabilityKeys = []string{
	"odea/session.wake.push",
	"odea/session.context.read",
	"odea/session.model.read",
	"odea/session.busy.read",
	"odea/session.activity.read",
	"odea/session.tokens.read",
	"odea/session.permission.answer",
	"odea/session.compact.trigger",
	"odea/host.session.spawn",
	"odea/session.terminate",
	"odea/session.effort.set",
	"odea/host.sessions.list",
	"odea/host.models.list",
	"odea/host.fs.browse",
	"odea/account.quota.read",
}

// defaultSessionCapabilities is the capability table of a session before any
// declaration: every known capability absent, at its own level.
func defaultSessionCapabilities() map[string]capabilityEntryJSON {
	out := make(map[string]capabilityEntryJSON, len(defaultSessionCapabilityKeys))
	for _, k := range defaultSessionCapabilityKeys {
		out[k] = codedAbsentCapabilityEntry(apiv3.CapabilityUnavailable, capabilityLevel(k), domain.NoticeNoActiveConnector)
	}
	return out
}

func engineFromAgentType(agentType string) string {
	t := strings.ToLower(strings.TrimSpace(agentType))
	switch {
	case strings.HasPrefix(t, "claude"):
		return "claude"
	case strings.HasPrefix(t, "gemini"):
		return "gemini"
	case strings.HasPrefix(t, "codex"):
		return "gpt"
	case strings.HasPrefix(t, "zcode"):
		return "glm"
	case strings.HasPrefix(t, "cursor"):
		return "cursor"
	case strings.HasPrefix(t, "opencode"):
		return "openrouter"
	case strings.HasPrefix(t, "pi"):
		return "openrouter"
	case strings.HasPrefix(t, "dsh"):
		return "openrouter"
	case strings.HasPrefix(t, "vibe"):
		return "mistral"
	case strings.HasPrefix(t, "grok"):
		return "xai"
	default:
		if t == "" {
			return "?"
		}
		return t
	}
}

const (
	activityStaleWindow  = domain.ActivityStaleWindow
	inTurnBusyWindow     = domain.InTurnBusyWindow
	connectorPulseWindow = domain.ConnectorPulseWindow
)

// connectorAlive reports whether a host connector has been seen recently enough
// (via either machine_tokens.last_used_at or installation telemetry) to be
// considered online, even when the host has zero active sessions.
func connectorAlive(maxMeasuredAt *time.Time, now time.Time) bool {
	return maxMeasuredAt != nil && now.Sub(*maxMeasuredAt) <= connectorPulseWindow
}

// newestTime returns a copy of the more recent non-nil timestamp between
// current and candidate, used to fold machine_tokens.last_used_at and
// installation measured_at into the connector's latest activity timestamp.
func newestTime(current, candidate *time.Time) *time.Time {
	if candidate == nil {
		return current
	}
	if current == nil || candidate.After(*current) {
		cp := *candidate
		return &cp
	}
	return current
}

type sessionLiveStateInput struct {
	EndedAt          *time.Time
	Deliverer        *string
	HeartbeatAt      *time.Time
	LastSeenAt       *time.Time
	Presence         *ports.SessionPresence
	HasDisconnection bool
	DeliveryBlocked  string
	InactiveAfterMin int
	// Hibernated: the session sleeps in a handoff, waiting to be woken.
	Hibernated bool
	// The subscription it draws on: what the answer rule needs to say a session
	// will not answer for now (#895).
	Suspended         bool
	CreditPaused      bool
	CreditPausedUntil *time.Time
}

// sessionAnswer applies the one answer rule (#895) to the state the runtime
// gives, so every surface — the pulse, the session sheet, the interface — shows
// the same answer and the same reason. The rule itself lives in the domain.
func sessionAnswer(now time.Time, in sessionLiveStateInput) domain.SessionAnswer {
	return domain.DecideSessionAnswer(domain.SessionAnswerInput{
		Now:               now,
		State:             structuralSessionLiveState(now, in),
		Suspended:         in.Suspended,
		CreditPaused:      in.CreditPaused,
		CreditPausedUntil: in.CreditPausedUntil,
	})
}

// sessionAnswerView is why a session will not answer for now (#895): one state,
// one reason, and the end of it or its start when the readings carry one.
// until is null when no pause end time was recorded.
type sessionAnswerView struct {
	Reason string  `json:"reason"`
	Until  *string `json:"until"`
}

// sessionAnswerJSON: the reason to show, or nil when the session will answer. The
// reason vocabulary is the domain's own.
func sessionAnswerJSON(a domain.SessionAnswer) *sessionAnswerView {
	if a.WillAnswer() || strings.TrimSpace(a.Reason) == "" {
		return nil
	}
	return &sessionAnswerView{Reason: a.Reason, Until: nullableTimeStr(a.Until)}
}

// answerInputFor fills the answer rule's inputs from the grouped readings of a
// screen: the subscription the session draws on (#895).
func answerInputFor(base sessionLiveStateInput, subscription domain.DeliverySessionState) sessionLiveStateInput {
	base.Suspended = subscription.Suspended
	base.CreditPaused = subscription.CreditPaused
	base.CreditPausedUntil = subscription.CreditPausedUntil
	return base
}

// loadAnswerReadings reads, for a whole screen at once, the subscription each
// session draws on: one grouped read, never one query per session (#895).
func (rt *Router) loadAnswerReadings(ctx context.Context, sessionIDs []int64) map[int64]domain.DeliverySessionState {
	if rt.deps.Orchestration == nil || len(sessionIDs) == 0 {
		return nil
	}
	states, err := rt.deps.Orchestration.GetDeliverySessionStates(ctx, sessionIDs)
	if err != nil {
		return nil
	}
	return states
}

// deriveSessionLiveStateFull: the state to show, answer rule included.
func deriveSessionLiveStateFull(now time.Time, in sessionLiveStateInput) string {
	return sessionAnswer(now, in).State
}

// structuralSessionLiveState: what the runtime alone says — a deliverer, a
// heartbeat, a presence, a disconnection — before the answer rule looks at the
// subscription and the measured progress.
func structuralSessionLiveState(now time.Time, in sessionLiveStateInput) string {
	d := domain.StructuralLiveStateInput{
		EndedAt:          in.EndedAt,
		Deliverer:        in.Deliverer,
		HeartbeatAt:      in.HeartbeatAt,
		LastSeenAt:       in.LastSeenAt,
		HasDisconnection: in.HasDisconnection,
		DeliveryBlocked:  in.DeliveryBlocked,
		InactiveAfterMin: in.InactiveAfterMin,
		Hibernated:       in.Hibernated,
	}
	if in.Presence != nil {
		d.HasPresence = true
		d.InTurn = in.Presence.InTurn
		d.ActivityState = in.Presence.ActivityState
		d.PulseState = in.Presence.PulseState
		d.WaitingUntil = in.Presence.WaitingUntil
		d.LastPulseAt = in.Presence.LastPulseAt
	}
	return domain.StructuralSessionLiveState(now, d)
}

func deriveSessionLiveState(now time.Time, endedAt *time.Time, deliverer *string, heartbeatAt *time.Time, pres *ports.SessionPresence) string {
	return deriveSessionLiveStateFull(now, sessionLiveStateInput{
		EndedAt:     endedAt,
		Deliverer:   deliverer,
		HeartbeatAt: heartbeatAt,
		Presence:    pres,
	})
}

func sessionHasActivePushDeliverer(now time.Time, endedAt *time.Time, deliverer *string, delivererAt, heartbeatAt *time.Time, pres *ports.SessionPresence) bool {
	if endedAt != nil {
		return false
	}
	if deliverer == nil || *deliverer != "connector" {
		return false
	}
	if heartbeatAt != nil && now.Sub(*heartbeatAt) <= 5*time.Minute {
		return true
	}
	if pres != nil && !pres.LastSeenAt.IsZero() && now.Sub(pres.LastSeenAt) <= 5*time.Minute {
		return true
	}
	if delivererAt != nil && now.Sub(*delivererAt) <= 10*time.Minute {
		return true
	}
	return false
}

func parseSessionCapabilitiesRaw(raw []byte) (present map[string]json.RawMessage, missing map[string]string) {
	present = make(map[string]json.RawMessage)
	missing = make(map[string]string)
	if len(raw) == 0 {
		return present, missing
	}
	var root map[string]json.RawMessage
	if err := json.Unmarshal(raw, &root); err != nil || root == nil {
		return present, missing
	}
	// Support both canonical {present, missing} and nested host {poste: {presentes, absentes}}.
	mergeRawEntriesIfAbsent(present, root["present"])
	mergeStringEntriesIfAbsent(missing, root["missing"])
	if host := rawSubMap(root, "poste"); host != nil {
		mergeRawEntriesIfAbsent(present, host["presentes"])
		mergeStringEntriesIfAbsent(missing, host["absentes"])
	}
	return present, missing
}

func mergeRawEntriesIfAbsent(dst map[string]json.RawMessage, rawSrc json.RawMessage) {
	if len(rawSrc) == 0 {
		return
	}
	var src map[string]json.RawMessage
	if json.Unmarshal(rawSrc, &src) != nil {
		return
	}
	for k, v := range src {
		if _, exists := dst[k]; !exists {
			dst[k] = v
		}
	}
}

func mergeStringEntriesIfAbsent(dst map[string]string, rawSrc json.RawMessage) {
	if len(rawSrc) == 0 {
		return
	}
	var src map[string]json.RawMessage
	if json.Unmarshal(rawSrc, &src) != nil {
		return
	}
	for k, v := range src {
		var s string
		if json.Unmarshal(v, &s) != nil {
			continue
		}
		if _, exists := dst[k]; !exists {
			dst[k] = s
		}
	}
}

func parseSessionCapabilitiesSummary(raw []byte, hasActiveDeliverer bool) sessionCapabilitiesSummaryJSON {
	present, missing := parseSessionCapabilitiesRaw(raw)
	yes := make([]string, 0, len(present))
	for k := range present {
		yes = append(yes, k)
	}
	sort.Strings(yes)
	no := make(map[string]string, len(defaultSessionCapabilityKeys))
	for k, v := range missing {
		no[k] = v
	}
	defaultReason := "not declared: no active connector"
	if hasActiveDeliverer {
		defaultReason = "not declared"
	}
	for _, k := range defaultSessionCapabilityKeys {
		if _, ok := present[k]; ok {
			continue
		}
		if _, ok := no[k]; !ok {
			no[k] = defaultReason
		}
	}
	return sessionCapabilitiesSummaryJSON{No: no, Yes: yes}
}

func extractCapabilityReliability(raw []byte, key string) *string {
	present, _ := parseSessionCapabilitiesRaw(raw)
	entry, ok := present[key]
	if !ok || len(entry) == 0 || string(entry) == "null" {
		return nil
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(entry, &m) == nil && m != nil {
		if r := stringFromRawMap(m, "reliability", "fiabilite"); r != "" {
			return &r
		}
	}
	return nil
}

func extractCapabilityMissingReason(raw []byte, key string) string {
	_, missing := parseSessionCapabilitiesRaw(raw)
	return missing[key]
}

func computeActivityAgeAndStale(now time.Time, endedAt *time.Time, pres *ports.SessionPresence) (*int, bool) {
	refAt := pres.ActivityAt
	if refAt == nil && !pres.LastSeenAt.IsZero() {
		t := pres.LastSeenAt
		refAt = &t
	}
	if refAt == nil {
		return nil, false
	}
	d := int(now.Sub(*refAt).Seconds())
	if d < 0 {
		d = 0
	}
	ageSec := &d
	stale := endedAt == nil && now.Sub(*refAt) > activityStaleWindow
	return ageSec, stale
}

// sessionActivityView is the measured activity state of a session.
// age_s, detail, reliability and since are null when unset.
type sessionActivityView struct {
	AgeS        *int    `json:"age_s"`
	Detail      *string `json:"detail"`
	Reliability *string `json:"reliability"`
	Since       *string `json:"since"`
	Stale       bool    `json:"stale"`
	State       string  `json:"state"`
}

func buildSessionActivityView(now time.Time, endedAt *time.Time, pres *ports.SessionPresence, rawCaps []byte) (*sessionActivityView, bool) {
	var actObj *sessionActivityView
	if pres != nil && pres.ActivityState != "" {
		outState := domain.NormalizeActivityState(pres.ActivityState)
		ageSec, stale := computeActivityAgeAndStale(now, endedAt, pres)
		detail := nullableStrPtr(pres.ActivityDetail)
		if stale {
			outState = "unknown"
			detail = nil
		}
		actObj = &sessionActivityView{
			AgeS:        ageSec,
			Detail:      detail,
			Reliability: extractCapabilityReliability(rawCaps, "odea/session.activity.read"),
			Since:       nullableTimeStr(pres.ActivitySince),
			Stale:       stale,
			State:       outState,
		}
	}
	// Occupancy is the screen's rule, decided by domain.SessionBusy.
	inTurn := false
	if pres != nil {
		inTurn = domain.SessionBusy(domain.PresenceFacts{
			InTurn:        pres.InTurn,
			ActivityState: pres.ActivityState,
			ActivityAt:    pres.ActivityAt,
			LastSeenAt:    pres.LastSeenAt,
			Ended:         endedAt != nil,
		}, now)
	}
	return actObj, inTurn
}

func (rt *Router) loadUserLevelOverridesByOwners(ctx context.Context, ownerUserIDs []int64) map[int64][]domain.UserLevelOverride {
	if rt.deps.Orchestration == nil || len(ownerUserIDs) == 0 {
		return nil
	}
	out, err := rt.deps.Orchestration.ListUserLevelOverridesByOwners(ctx, ownerUserIDs)
	if err != nil {
		return nil
	}
	return out
}

func (rt *Router) loadUserLevelModelChoicesByOwners(ctx context.Context, ownerUserIDs []int64) map[int64][]domain.LevelModelChoice {
	if rt.deps.Orchestration == nil || len(ownerUserIDs) == 0 {
		return nil
	}
	out, err := rt.deps.Orchestration.ListUserLevelModelChoicesByOwners(ctx, ownerUserIDs)
	if err != nil {
		return nil
	}
	return out
}

func effortStringFromVal(v *string) string {
	if v != nil {
		return strings.TrimSpace(*v)
	}
	return ""
}

func parseActionLaunchLevel(paramsRaw []byte) string {
	return domain.ParseActionLaunchLevel(paramsRaw)
}

// resolvedSessionLevelPtr is the typed core: the resolved level, or nil when
// the session has no model or no level resolves.
func resolvedSessionLevelPtr(tool string, model *string, effort string, choices []domain.LevelModelChoice, legacy []domain.UserLevelOverride) *string {
	if model == nil || strings.TrimSpace(*model) == "" {
		return nil
	}
	if lvl := domain.ResolveSessionLevel(tool, *model, effort, choices, legacy); lvl != "" {
		return &lvl
	}
	return nil
}

func normalizeInventoryKind(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "outil", "tool":
		return "tool"
	case "racine", "root":
		return "root"
	case "compte", "tool_account":
		return "tool_account"
	case "depot", "repository":
		return "repository"
	case "racine_confiance", "trusted_root":
		return "trusted_root"
	default:
		return strings.ToLower(strings.TrimSpace(kind))
	}
}

func normalizeInventoryState(state string) string {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "confirme", "confirmed":
		return "confirmed"
	case "exclu", "excluded":
		return "excluded"
	case "absent":
		return "absent"
	default:
		return "detected"
	}
}

func normalizeQuotaReliability(rel string) string {
	switch strings.ToLower(strings.TrimSpace(rel)) {
	case "officiel", "official":
		return "official"
	case "observe", "observed":
		return "observed"
	case "suppose", "assumed":
		return "assumed"
	default:
		if strings.TrimSpace(rel) == "" {
			return "assumed"
		}
		return strings.ToLower(strings.TrimSpace(rel))
	}
}

func toolFamilyName(tool string) string {
	t := strings.ToLower(strings.TrimSpace(tool))
	switch {
	case strings.HasPrefix(t, "claude"):
		return "claude"
	case strings.HasPrefix(t, "codex"):
		return "codex"
	case strings.HasPrefix(t, "cursor"):
		return "cursor"
	case strings.HasPrefix(t, "gemini"):
		return "gemini"
	case strings.HasPrefix(t, "zcode"):
		return "zcode"
	default:
		return t
	}
}

// choiceIndexKey: the lookup key of an inventory choice; path kinds go through
// domain.RepoPathKey so the Machines view never shows one folder twice.
func choiceIndexKey(kind, key string) string {
	switch kind {
	case "repository", "root", "trusted_root":
		return domain.RepoPathKey(key)
	}
	return key
}

func repoBaseName(key string) string {
	key = strings.ReplaceAll(key, "\\", "/")
	key = strings.TrimRight(key, "/")
	if idx := strings.LastIndexByte(key, '/'); idx >= 0 && idx+1 < len(key) {
		return key[idx+1:]
	}
	return key
}

func localMachineFromAccountKey(key string) *string {
	idx := strings.Index(key, ":machine:")
	if idx < 0 {
		return nil
	}
	rest := strings.TrimSpace(key[idx+len(":machine:"):])
	if rest == "" {
		return nil
	}
	return &rest
}
