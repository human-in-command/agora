package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"agora/server/internal/domain"
)

// maybeRecordLaunchConfigDrift checks whether the first non-empty model or
// reasoning report for an Agora-launched session differs from the values
// requested in its spawn action, and records at most one config_drift incident
// per session.
func (s *OrchestrationService) maybeRecordLaunchConfigDrift(
	ctx context.Context,
	actor domain.Actor,
	it ConnectorSessionMetricInput,
	prevModel, prevReasoning string,
	now time.Time,
) {
	if s.incidents == nil {
		return
	}

	newModel := strings.TrimSpace(it.Model)
	newReasoning := strings.TrimSpace(it.Reasoning)
	firstModel := prevModel == "" && newModel != ""
	firstReasoning := prevReasoning == "" && newReasoning != ""
	if !firstModel && !firstReasoning {
		return
	}

	appliedModel := newModel
	if appliedModel == "" {
		appliedModel = prevModel
	}
	appliedReasoning := newReasoning
	if appliedReasoning == "" {
		appliedReasoning = prevReasoning
	}
	if appliedModel == "" && appliedReasoning == "" {
		return
	}

	sess, err := s.sessions.GetSessionByID(ctx, it.SessionID)
	if err != nil {
		return
	}
	act, err := s.repo.FindSpawnActionForSession(ctx, sess.ID, sess.MachineID, sess.SessionKey)
	if err != nil {
		return
	}

	var params struct {
		Tool      string `json:"tool"`
		Model     string `json:"model"`
		Reasoning string `json:"reasoning"`
		Effort    string `json:"effort"`
		Level     string `json:"level"`
		Rank      int    `json:"rank"`
	}
	if len(act.Parameters) > 0 {
		_ = json.Unmarshal(act.Parameters, &params)
	}

	reqModel := strings.TrimSpace(params.Model)
	reqEffort := strings.TrimSpace(params.Reasoning)
	if reqEffort == "" {
		reqEffort = strings.TrimSpace(params.Effort)
	}
	tool := strings.TrimSpace(it.Tool)
	if tool == "" {
		tool = strings.TrimSpace(params.Tool)
	}
	if tool == "" {
		tool = inferSessionTool(sess.Adapter, sess.AgentType)
	}

	drift := domain.DetectLaunchConfigDrift(tool, reqModel, reqEffort, appliedModel, appliedReasoning)
	if drift == nil {
		return
	}
	// An explicit max-tier launch (including an owner override that placed a
	// model at max) is expected to run at max effort.
	if drift.EffortDrift && !drift.ModelDrift && drift.RequestedEffort == "" && drift.AppliedEffort == "max" &&
		(strings.EqualFold(strings.TrimSpace(params.Level), "max") || params.Rank >= domain.MaxRank) {
		return
	}

	detailsMap := map[string]any{
		"action_id":        act.ID,
		"session_id":       sess.ID,
		"requested_model":  reqModel,
		"applied_model":    appliedModel,
		"requested_effort": drift.RequestedEffort,
		"applied_effort":   drift.AppliedEffort,
		"model_drift":      drift.ModelDrift,
		"effort_drift":     drift.EffortDrift,
	}
	if lvl := strings.TrimSpace(params.Level); lvl != "" {
		detailsMap["requested_level"] = lvl
	}
	detailsJSON, _ := json.Marshal(detailsMap)

	sessionCode := strings.TrimSpace(sess.Code)
	if sessionCode == "" {
		sessionCode = fmt.Sprintf("%d", sess.ID)
	}
	var ownerID *int64
	if sess.OwnerUserID > 0 {
		uid := sess.OwnerUserID
		ownerID = &uid
	}

	inc := domain.ConnectorIncident{
		Kind:        domain.IncidentKindConfigDrift,
		Severity:    drift.Severity,
		Machine:     strings.TrimSpace(sess.MachineName),
		OwnerUserID: ownerID,
		Agent:       strings.TrimSpace(sess.AgentName),
		SessionCode: sessionCode,
		Tool:        tool,
		Message:     drift.Message,
		Details:     detailsJSON,
		OccurredAt:  now,
	}
	if _, _, err := s.incidents.RecordOnceForSession(ctx, actor, inc); err != nil && s.logger != nil {
		s.logger.Warn("record launch config drift incident failed",
			"session_id", sess.ID,
			"session_code", sessionCode,
			"action_id", act.ID,
			"error", err,
		)
	}
}
