package app

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/shared/apiv3"
)

func isSpawnActionType(actionType string) bool {
	return actionType == domain.ActionTypeSessionSpawn || actionType == "launch"
}

func isSyntheticInstallation(inst domain.Installation) bool {
	if len(inst.Capabilities) == 0 {
		return false
	}
	var caps map[string]any
	if json.Unmarshal(inst.Capabilities, &caps) != nil {
		return false
	}
	syn, _ := caps["synthetic"].(bool)
	return syn
}

func choiceStateExcludes(state string) bool {
	return state == "excluded" || state == "detected"
}

func capabilityStateExcludes(rawCaps []byte) bool {
	if len(rawCaps) == 0 {
		return false
	}
	var caps map[string]any
	if json.Unmarshal(rawCaps, &caps) != nil {
		return false
	}
	for _, key := range []string{"state", "etat"} {
		if v, ok := caps[key].(string); ok && choiceStateExcludes(normalizeChoiceState(v)) {
			return true
		}
	}
	return false
}

func isInstallationNotSpawnable(inst domain.Installation, decisions domain.ToolDecisions) bool {
	if st := decisions.StateOf(inst.Tool); st != "" {
		return choiceStateExcludes(st)
	}
	return capabilityStateExcludes(inst.Capabilities)
}

// ownerKeptOutState: the owner's decision that keeps an installed tool out of
// the launchable set — "detected" (not accepted yet) or "excluded" — or "" when
// the tool is launchable by the same rule as isInstallationNotSpawnable.
func ownerKeptOutState(inst domain.Installation, choices []domain.InventoryChoice) string {
	if st := domain.ToolDecisionsOf(choices).StateOf(inst.Tool); st != "" {
		if n := normalizeChoiceState(st); choiceStateExcludes(n) {
			return n
		}
		return ""
	}
	var caps map[string]any
	if len(inst.Capabilities) == 0 || json.Unmarshal(inst.Capabilities, &caps) != nil {
		return ""
	}
	for _, key := range []string{"state", "etat"} {
		if v, ok := caps[key].(string); ok {
			if n := normalizeChoiceState(v); choiceStateExcludes(n) {
				return n
			}
		}
	}
	return ""
}

// ownerKeptOutRefusal: the launch names a tool installed on the machine that
// the owner's decision keeps out (#971). The refusal says which tool, on which
// machine, why, the gesture that unblocks it and who can do it: only the human
// owner. Details carry the decision code; the interface writes its sentence.
func ownerKeptOutRefusal(actor domain.Actor, machineName string, inst domain.Installation, state string) *domain.Refusal {
	code := apiv3.CodeToolToConfirm
	why := fmt.Sprintf("Tool %q on machine %q is installed and detected, but its owner has not accepted it yet.", inst.Tool, machineName)
	whatToDo := "Only the human owner can accept it on the Machines page (Use), then launch again."
	if actor.Kind != domain.ActorSession {
		whatToDo = "Accept it on the Machines page (Use), then launch again."
	}
	if state == "excluded" {
		code = apiv3.CodeToolExcluded
		why = fmt.Sprintf("Tool %q on machine %q is excluded by its owner.", inst.Tool, machineName)
		whatToDo = "Only the human owner can include it again on the Machines page (Use), then launch again."
		if actor.Kind != domain.ActorSession {
			whatToDo = "Include it again on the Machines page (Use), then launch again."
		}
	}
	var ref *domain.Refusal
	if actor.Kind == domain.ActorSession {
		ref = domain.Forbidden(code, why, whatToDo)
	} else {
		ref = domain.Conflict(code, why, whatToDo)
	}
	ref.Details = map[string]any{
		"reason_code": string(code),
		"tool":        inst.Tool,
		"machine":     machineName,
	}
	return ref
}

// refusalReasonCode: the machine-readable launch reason code of a refusal, if
// it carries one: its own code, else the reason_code of its details.
func refusalReasonCode(ref *domain.Refusal) string {
	if ref == nil {
		return ""
	}
	if code := apiv3.NormalizeLaunchReasonCode(string(ref.Code)); code != "" {
		return string(code)
	}
	if v, ok := ref.Details["reason_code"].(string); ok {
		if code := apiv3.NormalizeLaunchReasonCode(v); code != "" {
			return string(code)
		}
	}
	return ""
}

// extractActionReasonCode: the launch reason code a connector's action result
// carries next to its human-readable reason; "" when it carries none.
func extractActionReasonCode(payload map[string]any) string {
	if v, ok := payload["reason_code"].(string); ok {
		if code := apiv3.NormalizeLaunchReasonCode(v); code != "" {
			return string(code)
		}
	}
	return ""
}

func filterAvailableInstallations(installations []domain.Installation, choices []domain.InventoryChoice) ([]domain.Installation, []domain.Installation, []string) {
	decisions := domain.ToolDecisionsOf(choices)

	declared := make([]domain.Installation, 0, len(installations))
	available := make([]domain.Installation, 0, len(installations))
	seen := make(map[string]struct{}, len(installations))
	names := make([]string, 0, len(installations))
	for _, inst := range installations {
		tool := strings.TrimSpace(inst.Tool)
		if tool == "" || isSyntheticInstallation(inst) {
			continue
		}
		declared = append(declared, inst)
		if isInstallationNotSpawnable(inst, decisions) {
			continue
		}
		available = append(available, inst)
		low := strings.ToLower(tool)
		if _, dup := seen[low]; !dup {
			seen[low] = struct{}{}
			names = append(names, tool)
		}
	}
	sort.Strings(names)
	return declared, available, names
}

// SpawnableInstallationsByOwner returns, per active (non-retired) machine owned by
// ownerUserID, the installations that are spawnable according to `filterAvailableInstallations`
// (excluding synthetic installations, `excluded`/`detected` inventory choices across tool
// aliases, and capability-level `excluded`/`detected` states).
func (s *OrchestrationService) SpawnableInstallationsByOwner(ctx context.Context, ownerUserID int64) (map[int64][]domain.Installation, error) {
	if s == nil || s.repo == nil || ownerUserID <= 0 {
		return map[int64][]domain.Installation{}, nil
	}
	all, err := s.repo.ListInstallationsByOwner(ctx, ownerUserID)
	if err != nil {
		return nil, fmt.Errorf("list installations by owner %d: %w", ownerUserID, err)
	}
	byMachine := make(map[int64][]domain.Installation)
	for _, inst := range all {
		byMachine[inst.MachineID] = append(byMachine[inst.MachineID], inst)
	}
	out := make(map[int64][]domain.Installation, len(byMachine))
	for machID, insts := range byMachine {
		choices, err := s.repo.ListInventoryChoicesByMachine(ctx, machID)
		if err != nil {
			return nil, fmt.Errorf("list inventory choices for machine %d: %w", machID, err)
		}
		_, available, _ := filterAvailableInstallations(insts, choices)
		if len(available) > 0 {
			out[machID] = available
		}
	}
	return out, nil
}

// CanSpawnToolOnMachine reports whether `tool` (matching raw name or canonical alias via
// `domain.NormalizeToolAlias`) matches any spawnable installation in `available`.
func CanSpawnToolOnMachine(tool string, available []domain.Installation) bool {
	raw := strings.TrimSpace(tool)
	if raw == "" || len(available) == 0 {
		return false
	}
	return matchInstalledTool(raw, domain.NormalizeToolAlias(raw), available) != nil
}

// checkRepositoryApproval refuses a launch or a handoff in a project the owner
// has not approved on the machine: one rule for every tool.
func checkRepositoryApproval(
	actor domain.Actor,
	machineID int64,
	machineName, tool, repo, folder string,
	installations []domain.Installation,
	choices []domain.InventoryChoice,
) *domain.Refusal {
	aimed := domain.RepositoryToApprove(tool, installations, repo, folder, choices)
	if aimed == nil {
		return nil
	}
	ctx := map[string]any{
		"machine_id": machineID,
		"machine":    machineName,
		"tool":       tool,
		"repository": aimed.Repo,
		"key":        aimed.Key,
		"path":       aimed.Path,
	}
	if actor.Kind == domain.ActorSession {
		ref := domain.Forbidden(
			apiv3.CodeRepositoryNotApproved,
			fmt.Sprintf("Spawn refused: project %s is not approved on %s for %s.", aimed.Path, machineName, tool),
			"Only the human owner can approve this repository in the Machines view.",
		)
		ref.Details = ctx
		return ref
	}
	ref := domain.Conflict(
		apiv3.CodeRepositoryNeedsApproval,
		fmt.Sprintf("Project %s is not yet approved on %s: %s requires approval before spawning.", aimed.Path, machineName, tool),
		"Approve this repository in the Machines view (POST /api/v3/ui/machines/choices), then spawn again.",
	)
	ref.Details = ctx
	return ref
}

func matchInstalledTool(rawTool, normalizedTool string, available []domain.Installation) *domain.Installation {
	for i := range available {
		if strings.EqualFold(available[i].Tool, rawTool) {
			return &available[i]
		}
	}
	if normalizedTool != "" && !strings.EqualFold(normalizedTool, rawTool) {
		for i := range available {
			if strings.EqualFold(available[i].Tool, normalizedTool) {
				return &available[i]
			}
		}
	}
	for i := range available {
		if strings.EqualFold(domain.NormalizeToolAlias(available[i].Tool), normalizedTool) {
			return &available[i]
		}
	}
	return nil
}

func extractActionFailureReason(in ActionResultInput, payload map[string]any) string {
	strVal := func(key string) string {
		if v, ok := payload[key].(string); ok {
			return strings.TrimSpace(v)
		}
		return ""
	}
	detail := strings.TrimSpace(in.Detail)
	if detail == "" {
		detail = strVal("detail")
	}
	errText := strings.TrimSpace(in.Error)
	if errText == "" {
		errText = strVal("error")
	}
	if errText == "" {
		errText = strVal("reason")
	}
	if errText == "" {
		errText = strVal("message")
	}
	switch {
	case detail != "" && errText != "" && !strings.EqualFold(detail, errText):
		return detail + " (" + errText + ")"
	case detail != "":
		return detail
	case errText != "":
		return errText
	default:
		return "no reason provided"
	}
}

func extractSpawnActionThreads(act domain.Action) (targetThreadID, originThreadID int64) {
	var params struct {
		ThreadID       int64 `json:"thread_id"`
		OriginThreadID int64 `json:"origin_thread_id"`
	}
	if len(act.Parameters) > 0 {
		_ = json.Unmarshal(act.Parameters, &params)
	}
	targetThreadID = params.ThreadID
	if targetThreadID <= 0 && act.OriginThreadID != nil && *act.OriginThreadID > 0 {
		targetThreadID = *act.OriginThreadID
	}
	originThreadID = params.OriginThreadID
	if originThreadID <= 0 && targetThreadID <= 0 && act.OriginThreadID != nil && *act.OriginThreadID > 0 {
		originThreadID = *act.OriginThreadID
	}
	return targetThreadID, originThreadID
}

func uniquePositiveThreadIDs(ids ...int64) []int64 {
	out := make([]int64, 0, len(ids))
	for _, id := range ids {
		if id <= 0 {
			continue
		}
		dup := false
		for _, prev := range out {
			if prev == id {
				dup = true
				break
			}
		}
		if !dup {
			out = append(out, id)
		}
	}
	return out
}

func formatSpawnRefusalMessage(role, machine, tool, model, reason, reasonCode string, details map[string]any, targetThreadID, originThreadID int64) (string, []byte) {
	role = strings.TrimSpace(role)
	machine = strings.TrimSpace(machine)
	tool = strings.TrimSpace(tool)
	model = strings.TrimSpace(model)
	reason = strings.TrimSpace(reason)
	if reason == "" {
		reason = "spawn refused"
	}

	meta := make([]string, 0, 3)
	toolSpec := tool
	if model != "" {
		if toolSpec != "" && !strings.HasPrefix(model, tool+"/") {
			toolSpec += "/" + model
		} else {
			toolSpec = model
		}
	}
	switch {
	case toolSpec != "" && machine != "":
		meta = append(meta, fmt.Sprintf("%s on %s", toolSpec, machine))
	case toolSpec != "":
		meta = append(meta, toolSpec)
	case machine != "":
		meta = append(meta, "on "+machine)
	}
	if role != "" {
		meta = append(meta, "role: "+role)
	}

	var content string
	if len(meta) > 0 {
		content = fmt.Sprintf("Session launch refused (%s): %s", strings.Join(meta, ", "), reason)
	} else {
		content = fmt.Sprintf("Session launch refused: %s", reason)
	}

	evMap := map[string]any{
		"kind":             "spawn_refused",
		"role":             role,
		"machine":          machine,
		"tool":             tool,
		"model":            model,
		"reason":           reason,
		"raison":           reason,
		"target_thread_id": targetThreadID,
		"origin_thread_id": originThreadID,
	}
	if reasonCode != "" {
		evMap["reason_code"] = reasonCode
	}
	// Structured refusal details the interface writes its sentence from
	// (#1039): only the display facts, never identifiers.
	for _, k := range []string{"repository", "path", "label", "provider", "window", "resets_at"} {
		if v, ok := details[k].(string); ok && strings.TrimSpace(v) != "" {
			evMap[k] = v
		}
	}
	evData, _ := json.Marshal(evMap)
	return content, evData
}

func (s *OrchestrationService) notifySpawnRefusal(
	ctx context.Context,
	targetThreadID, originThreadID int64,
	role, machine, tool, model, reason, reasonCode string,
	details map[string]any,
) {
	if s.repo == nil {
		return
	}
	notifyThreads := uniquePositiveThreadIDs(targetThreadID, originThreadID)
	if len(notifyThreads) == 0 {
		return
	}
	now := s.clock.Now().UTC()
	content, evData := formatSpawnRefusalMessage(role, machine, tool, model, reason, reasonCode, details, targetThreadID, originThreadID)

	type posted struct {
		threadID int64
		msgID    int64
	}
	postedList := make([]posted, 0, len(notifyThreads))
	postAll := func(postCtx context.Context) error {
		for _, tid := range notifyThreads {
			mid, err := s.repo.PostThreadSystemMessage(postCtx, tid, content, "launch_failed", evData, now)
			if err != nil {
				continue
			}
			if mid > 0 {
				postedList = append(postedList, posted{threadID: tid, msgID: mid})
			}
		}
		return nil
	}
	if s.tx != nil {
		_ = s.tx.WithinTx(ctx, postAll)
	} else {
		_ = postAll(ctx)
	}

	for _, p := range postedList {
		wakeupPayload := map[string]any{
			"thread_id":  p.threadID,
			"message_id": p.msgID,
			"event":      "launch_failed",
			"kind":       "spawn_refused",
		}
		if s.messaging != nil {
			s.messaging.PublishThreadWakeup(ctx, p.threadID, "message_created", wakeupPayload, now)
		} else if s.bus != nil {
			if raw, mErr := json.Marshal(wakeupPayload); mErr == nil {
				ch := fmt.Sprintf("thread_%d", p.threadID)
				_ = s.bus.Publish(ctx, ch, ports.Event{
					Channel:    ch,
					Type:       "message_created",
					Payload:    raw,
					OccurredAt: now,
				})
			}
		}
	}
}

func formatSpawnFailureMessage(act domain.Action, reason, reasonCode string) (string, []byte) {
	var params struct {
		Tool           string `json:"tool"`
		Model          string `json:"model"`
		Machine        string `json:"machine"`
		Role           string `json:"role"`
		ThreadID       int64  `json:"thread_id"`
		OriginThreadID int64  `json:"origin_thread_id"`
	}
	if len(act.Parameters) > 0 {
		_ = json.Unmarshal(act.Parameters, &params)
	}
	tool := strings.TrimSpace(params.Tool)
	model := strings.TrimSpace(params.Model)
	machine := strings.TrimSpace(params.Machine)
	role := strings.TrimSpace(params.Role)
	targetThreadID, originThreadID := extractSpawnActionThreads(act)

	verb := "failed"
	if act.State == domain.ActionStateRejected {
		verb = "rejected"
	}

	meta := make([]string, 0, 3)
	meta = append(meta, fmt.Sprintf("action #%d", act.ID))
	switch {
	case tool != "" && machine != "":
		meta = append(meta, fmt.Sprintf("%s on %s", tool, machine))
	case tool != "":
		meta = append(meta, tool)
	case machine != "":
		meta = append(meta, "on "+machine)
	}
	if role != "" {
		meta = append(meta, "role: "+role)
	}

	content := fmt.Sprintf("Session launch %s (%s): %s", verb, strings.Join(meta, ", "), reason)
	evMap := map[string]any{
		"kind":             "spawn_refused",
		"action":           act.ID,
		"state":            act.State,
		"reason":           reason,
		"raison":           reason,
		"role":             role,
		"machine":          machine,
		"tool":             tool,
		"model":            model,
		"target_thread_id": targetThreadID,
		"origin_thread_id": originThreadID,
	}
	if reasonCode != "" {
		evMap["reason_code"] = reasonCode
	}
	evData, _ := json.Marshal(evMap)
	return content, evData
}
