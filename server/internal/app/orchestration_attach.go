package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/shared/apiv3"
)

// AttachDeclaredSession links a newly declared session to its originating spawn
// action (by explicit action_id or by matching session_key), auto-joins it to
// the spawn's origin thread, and wakes the machine connector so the session
// immediately receives its brief.
func (s *OrchestrationService) AttachDeclaredSession(
	ctx context.Context,
	machineID int64,
	sess domain.SessionDetail,
	actionID *int64,
) error {
	if machineID <= 0 || sess.ID <= 0 {
		return nil
	}
	if actionID != nil && *actionID > 0 {
		act, err := s.repo.GetActionByID(ctx, *actionID)
		if err == nil && isSpawnActionType(act.Type) && act.TargetSessionID == nil &&
			(act.State == domain.ActionStateRequested || act.State == domain.ActionStateInProgress || act.State == domain.ActionStateDone) {
			actMachineID, _, ownErr := s.repo.GetActionOwnership(ctx, act.ID)
			if ownErr == nil && actMachineID == machineID {
				return s.attachSpawnedSession(ctx, act, sess)
			}
		}
	}
	key := strings.TrimSpace(sess.SessionKey)
	if key == "" {
		return nil
	}
	act, err := s.repo.FindUnattachedSpawnActionBySessionKey(ctx, machineID, key)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return nil
		}
		return err
	}
	return s.attachSpawnedSession(ctx, act, sess)
}

type spawnAttachParams struct {
	ThreadID       int64           `json:"thread_id"`
	Role           string          `json:"role"`
	HandoffID      int64           `json:"handoff_id"`
	BriefMessageID int64           `json:"brief_message_id"`
	ApprovedBy     int64           `json:"approved_by"`
	Because        string          `json:"because"`
	TeamThread     bool            `json:"team_thread"`
	TaskContract   json.RawMessage `json:"task_contract"`
}

func parseSpawnAttachParams(act domain.Action) (spawnAttachParams, int64, int64) {
	var params spawnAttachParams
	var availabilityID int64
	if len(act.Parameters) > 0 {
		_ = json.Unmarshal(act.Parameters, &params)
		var rawParams map[string]any
		if json.Unmarshal(act.Parameters, &rawParams) == nil {
			availabilityID = parsePositiveInt64Value(rawParams["availability_id"])
		}
	}
	var threadID int64
	if act.OriginThreadID != nil && *act.OriginThreadID > 0 {
		threadID = *act.OriginThreadID
	} else if params.ThreadID > 0 {
		threadID = params.ThreadID
	}
	return params, availabilityID, threadID
}

type spawnAttachResult struct {
	attached           bool
	joined             bool
	joinMsgID          int64
	threadID           int64
	handoffCompleted   bool
	completedHandoffID int64
	transferredThreads []domain.HandoffTransferredThread
}

func (s *OrchestrationService) attachSpawnedSession(ctx context.Context, act domain.Action, sess domain.SessionDetail) error {
	params, availabilityID, threadID := parseSpawnAttachParams(act)
	now := s.clock.Now().UTC()
	result, err := s.attachSpawnedSessionTx(ctx, act, sess, params, availabilityID, threadID, now)
	if err != nil || !result.attached {
		return err
	}
	s.publishSpawnAttachNotifications(ctx, act, sess, result, now)
	if result.handoffCompleted {
		s.afterHandoffAttached(ctx, result.completedHandoffID, sess, now)
	}
	return nil
}

func (s *OrchestrationService) attachSpawnedSessionTx(ctx context.Context, act domain.Action, sess domain.SessionDetail, params spawnAttachParams, availabilityID, threadID int64, now time.Time) (spawnAttachResult, error) {
	var result spawnAttachResult
	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		res, txErr := s.attachSpawnedSessionInTx(txCtx, act, sess, params, availabilityID, threadID, now)
		result = res
		return txErr
	})
	if err != nil {
		return spawnAttachResult{}, err
	}
	return result, nil
}

func (s *OrchestrationService) attachSpawnedSessionInTx(txCtx context.Context, act domain.Action, sess domain.SessionDetail, params spawnAttachParams, availabilityID, threadID int64, now time.Time) (spawnAttachResult, error) {
	var result spawnAttachResult
	attached, txErr := s.repo.AttachSessionToSpawnAction(txCtx, act.ID, sess.ID)
	result.attached = attached
	if txErr != nil || !attached {
		return result, txErr
	}
	if availabilityID > 0 {
		if txErr = s.repo.LinkAvailabilityLiaison(txCtx, availabilityID, sess.ID); txErr != nil {
			return result, txErr
		}
	}
	// Resolve any handoff associated with this spawn action (by parameter or action_id).
	result.handoffCompleted, result.completedHandoffID, result.transferredThreads, txErr = s.completeHandoffInAttachTx(
		txCtx, act, sess, params.HandoffID, now,
	)
	if txErr != nil {
		return result, txErr
	}
	spawnRole := strings.TrimSpace(params.Role)
	if !result.handoffCompleted && sess.Role == "" && spawnRole != "" && !strings.ContainsAny(spawnRole, "\r\n") && len([]rune(spawnRole)) <= 60 && s.sessions != nil {
		_, _ = s.sessions.PatchSession(txCtx, sess.ID, &spawnRole, false, now)
	}
	if domain.HasJSONValue(params.TaskContract) && s.sessions != nil {
		if txErr = s.sessions.SetSessionTaskContract(txCtx, sess.ID, params.TaskContract); txErr != nil {
			return result, txErr
		}
	}
	// Only a session launched into a team thread, or its liaison, joins it here: a
	// handoff has moved the threads of the predecessor above.
	if threadID > 0 && !params.TeamThread && availabilityID == 0 {
		team, teamErr := s.isTeamThread(txCtx, threadID)
		if teamErr != nil {
			return result, teamErr
		}
		if team {
			threadID = 0
		}
	}
	result.threadID = threadID
	if threadID > 0 && params.TeamThread {
		if txErr = s.admitTeamSession(txCtx, threadID, sess, now); txErr != nil {
			return result, txErr
		}
	}
	if threadID > 0 {
		content, evData := buildSpawnJoinMessage(act, sess, params)
		result.joined, result.joinMsgID, txErr = s.repo.AutoJoinSpawnedSession(
			txCtx, threadID, sess.AgentID, sess.ID, act.RequesterAgentID, params.BriefMessageID, content, evData, now,
		)
		if txErr != nil {
			return result, txErr
		}
	}
	return result, nil
}

func buildSpawnJoinMessage(act domain.Action, sess domain.SessionDetail, params spawnAttachParams) (string, []byte) {
	requester := strings.TrimSpace(act.RequesterHandle)
	if requester == "" {
		requester = "Odea"
	}
	sessionLabel := fmt.Sprintf("%s#%s", sess.Handle(), sess.Code)
	content := fmt.Sprintf("joined: session spawned by %s (%s)", requester, sessionLabel)
	joinData := map[string]any{
		"by":         "launch",
		"who":        requester,
		"invited":    sessionLabel,
		"action":     act.ID,
		"session_id": sess.ID,
	}
	if params.ApprovedBy > 0 {
		// Trace of the human approval behind a max-tier launch.
		content += fmt.Sprintf(", max level approved by the human in msg %d", params.ApprovedBy)
		joinData["approved_by"] = params.ApprovedBy
	}
	if because := strings.TrimSpace(params.Because); because != "" {
		// Not verified: the agent's own words on why it imposed its choice.
		content += ", choice imposed because: " + because
		joinData["because"] = because
	}
	// #1007 B: a chain's start line says what was refused before ("started with
	// openrouter; grok refused: quota exhausted").
	if refusals := domain.RefusalsOfParams(act.Parameters); len(refusals) > 0 {
		var raw map[string]any
		_ = json.Unmarshal(act.Parameters, &raw)
		provider, _ := raw["provider"].(string)
		content += ", " + domain.FormatChainStart(provider, refusals)
		joinData["refusals"] = refusals
		joinData["provider"] = strings.TrimSpace(provider)
	}
	evData, _ := json.Marshal(joinData)
	return content, evData
}

// publishSpawnAttachNotifications notifies the connector's delivery loop and
// thread subscribers so the newly joined session immediately receives its
// brief and thread history.
func (s *OrchestrationService) publishSpawnAttachNotifications(ctx context.Context, act domain.Action, sess domain.SessionDetail, result spawnAttachResult, now time.Time) {
	if s.bus == nil {
		return
	}
	payload := map[string]any{
		"action_id":  act.ID,
		"session_id": sess.ID,
	}
	if result.threadID > 0 {
		payload["thread_id"] = result.threadID
	}
	if result.joinMsgID > 0 {
		payload["message_id"] = result.joinMsgID
	}
	if result.handoffCompleted {
		payload["handoff_id"] = result.completedHandoffID
	}
	if raw, mErr := json.Marshal(payload); mErr == nil {
		s.publishSessionJoined(ctx, sess, raw, now)
		if result.joined && result.threadID > 0 {
			s.publishThreadParticipantJoined(ctx, result.threadID, raw, now)
		}
	}
	s.publishTransferredThreadJoins(ctx, act, sess, result, now)
}

func (s *OrchestrationService) publishSessionJoined(ctx context.Context, sess domain.SessionDetail, raw []byte, now time.Time) {
	if sess.MachineID <= 0 {
		return
	}
	machCh := fmt.Sprintf("machine_%d", sess.MachineID)
	_ = s.bus.Publish(ctx, machCh, ports.Event{
		Channel:    machCh,
		Type:       "session.joined",
		Payload:    raw,
		OccurredAt: now,
	})
	connCh := connectorChannel(sess.MachineID)
	_ = s.bus.Publish(ctx, connCh, ports.Event{
		Channel:    connCh,
		Type:       "session.joined",
		Payload:    raw,
		OccurredAt: now,
	})
}

func (s *OrchestrationService) publishThreadParticipantJoined(ctx context.Context, threadID int64, raw []byte, now time.Time) {
	thCh := fmt.Sprintf("thread_%d", threadID)
	_ = s.bus.Publish(ctx, thCh, ports.Event{
		Channel:    thCh,
		Type:       "participant.joined",
		Payload:    raw,
		OccurredAt: now,
	})
}

func (s *OrchestrationService) publishTransferredThreadJoins(ctx context.Context, act domain.Action, sess domain.SessionDetail, result spawnAttachResult, now time.Time) {
	for _, tr := range result.transferredThreads {
		if tr.ThreadID <= 0 || (result.joined && tr.ThreadID == result.threadID) {
			continue
		}
		trPayload := map[string]any{
			"action_id":  act.ID,
			"session_id": sess.ID,
			"thread_id":  tr.ThreadID,
			"handoff_id": result.completedHandoffID,
		}
		if tr.MessageID > 0 {
			trPayload["message_id"] = tr.MessageID
		}
		if raw, mErr := json.Marshal(trPayload); mErr == nil {
			s.publishThreadParticipantJoined(ctx, tr.ThreadID, raw, now)
		}
	}
}

// isTeamThread says whether threadID is a thread of a team.
func (s *OrchestrationService) isTeamThread(ctx context.Context, threadID int64) (bool, error) {
	if s.messaging == nil || s.messaging.repo == nil {
		return false, nil
	}
	th, err := s.messaging.repo.GetThread(ctx, threadID)
	if errors.Is(err, domain.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return th.Scope == domain.ThreadScopeTeam || (th.TeamID != nil && *th.TeamID > 0), nil
}

// admitTeamSession admits a session its owner launched into a team thread, as when they add
// one of their own there.
func (s *OrchestrationService) admitTeamSession(ctx context.Context, threadID int64, sess domain.SessionDetail, now time.Time) error {
	if s.messaging == nil || s.messaging.repo == nil {
		return nil
	}
	th, err := s.messaging.repo.GetThread(ctx, threadID)
	if errors.Is(err, domain.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if th.TeamID == nil {
		return nil
	}
	// The owner may have left the team since: the session then stays out, unable to read.
	isMember, err := s.messaging.repo.IsTeamMember(ctx, *th.TeamID, sess.OwnerUserID)
	if err != nil || !isMember {
		return err
	}
	return s.messaging.repo.GrantThreadAgent(ctx, threadID, sess.AgentID, sess.OwnerUserID, now)
}

func (s *OrchestrationService) attachLaunchDocsInTx(txCtx context.Context, actor domain.Actor, in LaunchSessionInput, tid int64) ([]domain.AttachedDocSummary, error) {
	if len(in.DocIDs) == 0 {
		return nil, nil
	}
	if s.content == nil {
		return nil, fmt.Errorf("content service is required to attach documents during spawn")
	}
	accessMode := domain.DeckAccessModeEdit
	if in.DocReadOnly {
		accessMode = domain.DeckAccessModeRead
	}
	var attachedDocs []domain.AttachedDocSummary
	seen := make(map[int64]struct{}, len(in.DocIDs))
	for _, docID := range in.DocIDs {
		if docID <= 0 {
			return nil, domain.InvalidInput(
				apiv3.CodeInvalidField,
				"Document IDs must be positive integers.",
				"Provide valid document IDs in doc_ids.",
				apiv3.FieldProblem{Name: "doc_ids", Problem: "must contain positive integers"},
			)
		}
		if _, dup := seen[docID]; dup {
			continue
		}
		seen[docID] = struct{}{}
		res, err := s.content.AttachDeckInTx(txCtx, actor, tid, docID, AttachDeckOptions{AccessMode: accessMode})
		if err != nil {
			return nil, err
		}
		attachedDocs = append(attachedDocs, domain.AttachedDocSummary{
			ID:         res.DeckID,
			Title:      res.Title,
			AccessMode: res.EffectiveAccessMode,
		})
	}
	return attachedDocs, nil
}

type declaredRepoEntry struct {
	Name string
	Path string
}

func normalizeSlashPath(p string) string {
	p = strings.TrimSpace(strings.ReplaceAll(p, "\\", "/"))
	for len(p) > 1 && strings.HasSuffix(p, "/") {
		p = strings.TrimSuffix(p, "/")
	}
	return p
}

func normalizeRepoKey(name string) string {
	return strings.ReplaceAll(strings.ToLower(strings.TrimSpace(name)), "-", "_")
}

func extractDeclaredRepos(rawCaps []byte) []declaredRepoEntry {
	if len(rawCaps) == 0 {
		return nil
	}
	var caps map[string]any
	if json.Unmarshal(rawCaps, &caps) != nil {
		return nil
	}
	out := make([]declaredRepoEntry, 0)
	seen := make(map[string]struct{})
	add := func(name, p string) {
		name = strings.TrimSpace(name)
		p = normalizeSlashPath(p)
		if name == "" && p == "" {
			return
		}
		key := name + "|" + p
		if _, ok := seen[key]; ok {
			return
		}
		seen[key] = struct{}{}
		out = append(out, declaredRepoEntry{Name: name, Path: p})
	}
	for _, field := range []string{"repositories_detail", "repositories", "depots_detail", "depots"} {
		items, ok := caps[field].([]any)
		if !ok {
			continue
		}
		for _, item := range items {
			switch v := item.(type) {
			case string:
				add(v, "")
			case map[string]any:
				name, _ := v["name"].(string)
				if name == "" {
					name, _ = v["nom"].(string)
				}
				p, _ := v["path"].(string)
				if p == "" {
					p, _ = v["chemin"].(string)
				}
				add(name, p)
			}
		}
	}
	return out
}

func pathMatchesRepoRef(cleanPath, rawRef string, loose bool) bool {
	if cleanPath == "" || rawRef == "" {
		return false
	}
	cleanRef := strings.TrimPrefix(normalizeSlashPath(rawRef), "./")
	if cleanRef == "" {
		return false
	}
	if !loose {
		if cleanPath == cleanRef {
			return true
		}
		return strings.HasSuffix(cleanPath, "/"+cleanRef)
	}
	lp := normalizeRepoKey(cleanPath)
	lr := normalizeRepoKey(cleanRef)
	return lp == lr || strings.HasSuffix(lp, "/"+lr)
}

// resolveLaunchRepository maps a caller-provided project reference (bare name,
// case/dash variant, nested relative suffix like "infra/forge-locale", or full
// path) to the canonical repository name declared by the connector, or to a
// confirmed repository folder path from inventory_choices.
func resolveLaunchRepository(
	rawRepo string,
	installations []domain.Installation,
	targetInstID *int64,
	choices []domain.InventoryChoice,
) (string, string) {
	trimmed := strings.TrimSpace(rawRepo)
	if trimmed == "" {
		return "", ""
	}
	ordered := orderedDeclaredRepos(installations, targetInstID)
	if name, ok := matchDeclaredRepoByName(ordered, trimmed); ok {
		return name, ""
	}
	if name, repoPath, ok := matchDeclaredRepoByPath(ordered, trimmed); ok {
		return name, repoPath
	}
	confirmedPaths := confirmedRepositoryPaths(choices)
	if repoPath, ok := matchConfirmedRepoPath(confirmedPaths, trimmed); ok {
		return "", repoPath
	}
	return trimmed, ""
}

// orderedDeclaredRepos collects declared repositories, prioritizing the
// target installation.
func orderedDeclaredRepos(installations []domain.Installation, targetInstID *int64) []declaredRepoEntry {
	ordered := make([]declaredRepoEntry, 0)
	if targetInstID != nil {
		for _, inst := range installations {
			if inst.ID == *targetInstID {
				ordered = append(ordered, extractDeclaredRepos(inst.Capabilities)...)
				break
			}
		}
	}
	for _, inst := range installations {
		if targetInstID != nil && inst.ID == *targetInstID {
			continue
		}
		ordered = append(ordered, extractDeclaredRepos(inst.Capabilities)...)
	}
	return ordered
}

// matchDeclaredRepoByName matches a declared repository by exact name, then
// by normalized name (case and dash/underscore).
func matchDeclaredRepoByName(ordered []declaredRepoEntry, trimmed string) (string, bool) {
	for _, e := range ordered {
		if e.Name != "" && e.Name == trimmed {
			return e.Name, true
		}
	}
	targetKey := normalizeRepoKey(trimmed)
	for _, e := range ordered {
		if e.Name != "" && normalizeRepoKey(e.Name) == targetKey {
			return e.Name, true
		}
	}
	return "", false
}

// matchDeclaredRepoByPath matches a declared repository by exact or suffix
// path, loose suffix first only when no exact match exists.
func matchDeclaredRepoByPath(ordered []declaredRepoEntry, trimmed string) (string, string, bool) {
	for _, loose := range []bool{false, true} {
		for _, e := range ordered {
			if pathMatchesRepoRef(e.Path, trimmed, loose) {
				if e.Name != "" {
					return e.Name, "", true
				}
				return "", e.Path, true
			}
		}
	}
	return "", "", false
}

func confirmedRepositoryPaths(choices []domain.InventoryChoice) []string {
	confirmedPaths := make([]string, 0)
	for _, c := range choices {
		if normalizeChoiceKind(c.Kind) == "repository" && normalizeChoiceState(c.State) == "confirmed" {
			if p := normalizeSlashPath(c.Key); p != "" {
				confirmedPaths = append(confirmedPaths, p)
			}
		}
	}
	return confirmedPaths
}

func matchConfirmedRepoPath(confirmedPaths []string, trimmed string) (string, bool) {
	for _, loose := range []bool{false, true} {
		for _, p := range confirmedPaths {
			if pathMatchesRepoRef(p, trimmed, loose) {
				return p, true
			}
		}
	}
	targetKey := normalizeRepoKey(trimmed)
	for _, p := range confirmedPaths {
		if normalizeRepoKey(path.Base(p)) == targetKey {
			return p, true
		}
	}
	return "", false
}

func formatLaunchBriefSummary(role, tool, machine string) string {
	var summary string
	switch {
	case role != "" && tool != "" && machine != "":
		summary = fmt.Sprintf("Launch brief: %s (%s, %s)", role, tool, machine)
	case tool != "" && machine != "":
		summary = fmt.Sprintf("Launch brief (%s, %s)", tool, machine)
	default:
		summary = "Launch brief"
	}
	runes := []rune(summary)
	if len(runes) > 200 {
		return string(runes[:199]) + "…"
	}
	return summary
}
