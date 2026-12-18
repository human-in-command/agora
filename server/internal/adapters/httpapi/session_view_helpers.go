package httpapi

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/shared/apiv3"
)

var defaultSessionCapabilityKeys = []string{
	"agora/session.wake.push",
	"agora/session.context.read",
	"agora/session.model.read",
	"agora/session.busy.read",
	"agora/session.activity.read",
	"agora/session.tokens.read",
	"agora/session.permission.answer",
	"agora/session.compact.trigger",
	"agora/host.session.spawn",
	"agora/session.terminate",
	"agora/session.effort.set",
	"agora/host.sessions.list",
	"agora/host.models.list",
	"agora/host.fs.browse",
	"agora/account.quota.read",
}

func defaultSessionCapabilitiesMap() map[string]any {
	out := make(map[string]any, len(defaultSessionCapabilityKeys))
	for _, k := range defaultSessionCapabilityKeys {
		lvl := "session"
		switch k {
		case "agora/host.session.spawn", "agora/session.terminate", "agora/session.effort.set", "agora/host.sessions.list", "agora/host.models.list":
			lvl = "installation"
		case "agora/host.fs.browse":
			lvl = "machine"
		case "agora/account.quota.read":
			lvl = "tool_account"
		}
		out[k] = map[string]any{
			"state":  "no",
			"kind":   string(apiv3.CapabilityUnavailable),
			"reason": "not declared: no active connector",
			"level":  lvl,
		}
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
	activityStaleWindow  = 600 * time.Second
	inTurnBusyWindow     = 180 * time.Second
	connectorPulseWindow = 90 * time.Second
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
type sessionAnswerView struct {
	Reason string `json:"reason"`
	Until  any    `json:"until"`
}

// sessionAnswerJSON: the reason to show, or nil when the session will answer. The
// reason vocabulary is the domain's own.
func sessionAnswerJSON(a domain.SessionAnswer) *sessionAnswerView {
	if a.WillAnswer() || strings.TrimSpace(a.Reason) == "" {
		return nil
	}
	return &sessionAnswerView{Reason: a.Reason, Until: nullableTime(a.Until)}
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
	if in.Hibernated {
		// A sleeping session has ended its process on purpose: that is the
		// hibernation, not a termination. Its host out of reach stays the fact
		// to show, as everywhere else.
		if in.HasDisconnection || strings.TrimSpace(in.DeliveryBlocked) != "" {
			return "unreachable"
		}
		return "hibernated"
	}
	if in.EndedAt != nil {
		return "ended"
	}
	if in.HasDisconnection {
		return "unreachable"
	}
	if strings.TrimSpace(in.DeliveryBlocked) != "" {
		return "unreachable"
	}
	if in.Presence != nil {
		if (in.Presence.InTurn != nil && *in.Presence.InTurn) ||
			strings.EqualFold(in.Presence.ActivityState, "working") ||
			in.Presence.PulseState == "alive_busy" {
			return "busy"
		}
		if (in.Presence.WaitingUntil != nil && in.Presence.WaitingUntil.After(now)) ||
			(in.Presence.LastPulseAt != nil && now.Sub(*in.Presence.LastPulseAt) <= connectorPulseWindow) {
			return "listening"
		}
	}
	if in.Deliverer != nil && *in.Deliverer == "connector" && in.HeartbeatAt != nil && now.Sub(*in.HeartbeatAt) <= connectorPulseWindow {
		return "listening"
	}
	if in.InactiveAfterMin > 0 {
		threshold := time.Duration(in.InactiveAfterMin) * time.Minute
		if in.LastSeenAt == nil || now.Sub(*in.LastSeenAt) > threshold {
			return "inactive"
		}
	}
	return "unreachable"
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

func parseSessionCapabilitiesRaw(raw []byte) (present map[string]any, missing map[string]string) {
	present = make(map[string]any)
	missing = make(map[string]string)
	if len(raw) == 0 {
		return present, missing
	}
	var root map[string]any
	if err := json.Unmarshal(raw, &root); err != nil || root == nil {
		return present, missing
	}
	// Support both canonical {present, missing} and nested host {poste: {presentes, absentes}}.
	mergeAnyEntriesIfAbsent(present, root["present"])
	mergeStringEntriesIfAbsent(missing, root["missing"])
	if host, ok := root["poste"].(map[string]any); ok {
		mergeAnyEntriesIfAbsent(present, host["presentes"])
		mergeStringEntriesIfAbsent(missing, host["absentes"])
	}
	return present, missing
}

func mergeAnyEntriesIfAbsent(dst map[string]any, rawSrc any) {
	src, ok := rawSrc.(map[string]any)
	if !ok {
		return
	}
	for k, v := range src {
		if _, exists := dst[k]; !exists {
			dst[k] = v
		}
	}
}

func mergeStringEntriesIfAbsent(dst map[string]string, rawSrc any) {
	src, ok := rawSrc.(map[string]any)
	if !ok {
		return
	}
	for k, v := range src {
		s, ok := v.(string)
		if !ok {
			continue
		}
		if _, exists := dst[k]; !exists {
			dst[k] = s
		}
	}
}

func parseSessionCapabilitiesSummary(raw []byte, hasActiveDeliverer bool) map[string]any {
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
	return map[string]any{
		"yes": yes,
		"no":  no,
	}
}

func extractCapabilityReliability(raw []byte, key string) any {
	present, _ := parseSessionCapabilitiesRaw(raw)
	entry, ok := present[key]
	if !ok || entry == nil {
		return nil
	}
	if m, ok := entry.(map[string]any); ok {
		if r, ok := m["reliability"].(string); ok && r != "" {
			return r
		}
		if r, ok := m["fiabilite"].(string); ok && r != "" {
			return r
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

func buildSessionActivityView(now time.Time, endedAt *time.Time, pres *ports.SessionPresence, rawCaps []byte) (any, bool) {
	var actObj any
	if pres != nil && pres.ActivityState != "" {
		outState := normalizeActivityState(pres.ActivityState)
		ageSec, stale := computeActivityAgeAndStale(now, endedAt, pres)
		detail := nullableString(pres.ActivityDetail)
		if stale {
			outState = "unknown"
			detail = nil
		}
		actObj = map[string]any{
			"state":       outState,
			"detail":      detail,
			"since":       nullableTime(pres.ActivitySince),
			"age_s":       ageSec,
			"stale":       stale,
			"reliability": extractCapabilityReliability(rawCaps, "agora/session.activity.read"),
		}
	}
	// Occupancy is decided by domain.SessionBusy, shared with the detector
	// and isSessionWorking, for a single rule that never diverges.
	inTurn := false
	if pres != nil {
		inTurn = domain.SessionBusy(domain.PresenceFacts{
			InTurn:        pres.InTurn,
			ActivityState: pres.ActivityState,
			ActivityAt:    pres.ActivityAt,
			LastSeenAt:    pres.LastSeenAt,
			LastPulseAt:   pres.LastPulseAt,
			PulseState:    pres.PulseState,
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

func effortStringFromVal(v any) string {
	switch x := v.(type) {
	case string:
		return strings.TrimSpace(x)
	case *string:
		if x != nil {
			return strings.TrimSpace(*x)
		}
	case map[string]any:
		if lvl, ok := x["level"].(string); ok {
			return strings.TrimSpace(lvl)
		}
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

func resolvedSessionLevelVal(tool string, model *string, effort string, choices []domain.LevelModelChoice, legacy []domain.UserLevelOverride) any {
	if lvl := resolvedSessionLevelPtr(tool, model, effort, choices, legacy); lvl != nil {
		return *lvl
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

func stringFromAnyMap(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k]; ok {
			if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
	}
	return ""
}
