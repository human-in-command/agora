package app

import (
	"agora/server/internal/domain"
	"agora/shared/apiv3"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// -- Sheet pre-flight, write, verify, dispute, versions & restore ------------

// CheckSheet runs the anti-leak pre-flight check without persisting.
func (s *ProjectsService) CheckSheet(ctx context.Context, actor domain.Actor, repoID int64, in SheetWriteInput) ([]domain.PreflightIssue, error) {
	repo, _, err := s.loadOwnerRepo(ctx, actor, repoID)
	if err != nil {
		return nil, err
	}
	sheet := domain.ShowableSheet{
		Title:            strings.TrimSpace(in.Title),
		Mission:          strings.TrimSpace(in.Mission),
		Purpose:          in.Purpose,
		WhatToAsk:        in.WhatToAsk,
		Responsibilities: in.Responsibilities,
		OutOfScope:       in.OutOfScope,
		Status:           in.Status,
	}
	if ref := domain.ValidateSheetFields(sheet, in.References, in.ProjectKey, in.Reason, false); ref != nil {
		return nil, ref
	}
	opts, err := s.preflightOptions(ctx, repo.OwnerUserID, repo)
	if err != nil {
		return nil, err
	}
	issues := domain.CheckSheetPreflight(sheet, opts)
	if issues == nil {
		issues = []domain.PreflightIssue{}
	}
	return issues, nil
}

// buildShowableSheet normalizes the sheet fields of a write request, with the
// repository status as the default status.
func buildShowableSheet(repo domain.Repository, in SheetWriteInput) (domain.ShowableSheet, string) {
	status := strings.ToLower(strings.TrimSpace(in.Status))
	if status == "" {
		status = repo.Status
	}
	return domain.ShowableSheet{
		Title:            strings.TrimSpace(in.Title),
		Mission:          strings.TrimSpace(in.Mission),
		Purpose:          in.Purpose,
		WhatToAsk:        in.WhatToAsk,
		Responsibilities: in.Responsibilities,
		OutOfScope:       in.OutOfScope,
		Status:           status,
	}, status
}

// remoteKeyChange resolves the canonical-key change a sheet write requests
// through its remote field, with the display-name candidates it implies.
func (s *ProjectsService) remoteKeyChange(ctx context.Context, repo domain.Repository, in SheetWriteInput) (newKey string, candidates []string, err error) {
	rawRemote := strings.TrimSpace(in.Remote)
	if rawRemote == "" {
		return "", nil, nil
	}
	forgeMap, err := s.forgeAliasMap(ctx, repo.OwnerUserID)
	if err != nil {
		return "", nil, err
	}
	normKey := domain.NormalizeRemote(rawRemote, forgeMap)
	if normKey == "" {
		return "", nil, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"remote must be a valid git remote URL.",
			"Provide a valid git remote URL (e.g. git@host:owner/repo.git or https://host/owner/repo).",
			apiv3.FieldProblem{Name: "remote", Problem: "must be a valid git remote URL"},
		)
	}
	normKey = domain.TruncateRunes(normKey, domain.ProjectCanonicalKeyMax)
	if strings.EqualFold(normKey, repo.CanonicalKey) {
		return "", nil, nil
	}
	return normKey, domain.NextDisplayNameCandidatesForRemoteChange(repo.DisplayName, repo.CanonicalKey, normKey), nil
}

// sheetAuthor derives the author kind and identifiers of a sheet write.
func sheetAuthor(actor domain.Actor) (kind string, agentID, sessionID *int64) {
	kind = "agent"
	if actor.Kind == domain.ActorOperator {
		kind = "human"
	}
	if actor.AgentID > 0 {
		id := actor.AgentID
		agentID = &id
	}
	if actor.SessionID > 0 {
		id := actor.SessionID
		sessionID = &id
	}
	return kind, agentID, sessionID
}

// writeSheetInTx applies the canonical-key change, the rename, the new sheet
// version and the alert/drift resolution inside one transaction.
func (s *ProjectsService) writeSheetInTx(ctx context.Context, actor domain.Actor, repo domain.Repository, sheet domain.ShowableSheet, status, newName, newCanonicalKey string, nextDisplayCandidates []string, in SheetWriteInput, authorKind string, authorAgentID, authorSessionID *int64, now time.Time) error {
	return s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		if err := s.promoteSheetKey(txCtx, repo, newCanonicalKey, nextDisplayCandidates, now); err != nil {
			return err
		}
		if err := s.renameSheetRepo(txCtx, repo, newName, now); err != nil {
			return err
		}
		return s.writeSheetVersion(txCtx, actor, repo, sheet, status, in, authorKind, authorAgentID, authorSessionID, now)
	})
}

// promoteSheetKey applies the canonical-key change of a sheet write, with the
// display-name candidates a remote change implies.
func (s *ProjectsService) promoteSheetKey(ctx context.Context, repo domain.Repository, newCanonicalKey string, nextDisplayCandidates []string, now time.Time) error {
	if newCanonicalKey == "" {
		return nil
	}
	if err := s.repo.PromoteRepositoryCanonicalKey(ctx, repo.OwnerUserID, repo.ID, newCanonicalKey, repo.CanonicalKey, now); err != nil {
		if errors.Is(err, domain.ErrConflict) {
			return domain.Conflict(
				apiv3.CodeRepositoryExists,
				fmt.Sprintf("A project with key `%s` already exists.", newCanonicalKey),
				"Use the existing project or merge duplicates via POST /api/v3/projects/same.",
			)
		}
		return err
	}
	if len(nextDisplayCandidates) > 0 {
		if _, _, err := s.repo.UpdateRepositoryDisplayNameIfAvailable(ctx, repo.OwnerUserID, repo.ID, nextDisplayCandidates, now); err != nil {
			return err
		}
	}
	return nil
}

// renameSheetRepo applies the explicit display-name change of a sheet write,
// refusing a name another project already carries.
func (s *ProjectsService) renameSheetRepo(ctx context.Context, repo domain.Repository, newName string, now time.Time) error {
	if newName == "" || newName == repo.DisplayName {
		return nil
	}
	_, renamed, err := s.repo.UpdateRepositoryDisplayNameIfAvailable(ctx, repo.OwnerUserID, repo.ID, []string{newName}, now)
	if err != nil && !errors.Is(err, domain.ErrConflict) {
		return err
	}
	if !renamed {
		return domain.Conflict(
			apiv3.CodeDisplayNameTaken,
			fmt.Sprintf("A project named `%s` already exists.", newName),
			"Choose a different display_name.",
		)
	}
	return nil
}

// writeSheetVersion creates the next sheet version and settles what it
// supersedes (open alerts and drifts), raising an edit alert when needed.
func (s *ProjectsService) writeSheetVersion(ctx context.Context, actor domain.Actor, repo domain.Repository, sheet domain.ShowableSheet, status string, in SheetWriteInput, authorKind string, authorAgentID, authorSessionID *int64, now time.Time) error {
	var prev *domain.RepositorySheetVersion
	if repo.CurrentVersion > 0 {
		if p, err := s.repo.GetSheetVersion(ctx, repo.ID, repo.CurrentVersion); err == nil {
			prev = &p
		}
	}
	nextVersion := repo.CurrentVersion + 1
	created, err := s.repo.CreateSheetVersion(ctx, domain.RepositorySheetVersion{
		RepositoryID:     repo.ID,
		Version:          nextVersion,
		Title:            sheet.Title,
		Mission:          sheet.Mission,
		Purpose:          sheet.Purpose,
		WhatToAsk:        sheet.WhatToAsk,
		Responsibilities: sheet.Responsibilities,
		OutOfScope:       sheet.OutOfScope,
		Status:           status,
		References:       in.References,
		ProjectKey:       in.ProjectKey,
		AuthorKind:       authorKind,
		AuthorLabel:      actorAuthorLabel(actor),
		AuthorAgentID:    authorAgentID,
		AuthorSessionID:  authorSessionID,
		AuthorMachine:    actor.MachineName,
		Reason:           strings.TrimSpace(in.Reason),
		PreflightOK:      true,
		PreflightIssues:  []domain.PreflightIssue{},
		CreatedAt:        now,
	})
	if err != nil {
		return err
	}
	if err := s.repo.UpdateRepositorySheetMeta(ctx, repo.ID, nextVersion, status, true, now); err != nil {
		return err
	}
	var supersede []string // nil resolves every open alert (a human edit settles them all)
	if authorKind != "human" {
		supersede = []string{"dispute_unanswered"}
	}
	if _, err := s.repo.ResolveOpenAlertsForRepo(ctx, repo.ID, actorAuthorLabel(actor), "superseded", supersede, now); err != nil {
		return err
	}
	if _, err := s.repo.ResolveOpenDriftsForRepo(ctx, repo.ID, actorAuthorLabel(actor), "sheet_updated", now); err != nil {
		return err
	}
	if alert := domain.DetectEditAlert(prev, created, now); alert != nil {
		alert.OwnerUserID = repo.OwnerUserID
		if _, err := s.repo.CreateAlert(ctx, *alert); err != nil {
			return err
		}
	}
	return nil
}

// WriteSheet validates and persists a new version of a project sheet after the
// anti-leak pre-flight, applying the requested remote-key or display-name change.
func (s *ProjectsService) WriteSheet(ctx context.Context, actor domain.Actor, repoID int64, in SheetWriteInput) (ProjectView, error) {
	repo, _, err := s.loadOwnerRepo(ctx, actor, repoID)
	if err != nil {
		return ProjectView{}, err
	}
	presences, err := s.repo.ListPresencesForRepo(ctx, repo.ID)
	if err != nil {
		return ProjectView{}, err
	}
	matches, err := s.sessionMatchesRepo(ctx, actor, repo, presences)
	if err != nil {
		return ProjectView{}, err
	}
	if !matches {
		return ProjectView{}, domain.Forbidden(
			apiv3.CodeNotRepositorySession,
			fmt.Sprintf("This session is not declared on project `%s` and cannot modify its sheet.", repo.DisplayName),
			"Only a session working in this project (or the owner via the interface) can update its sheet.",
		)
	}

	sheet, status := buildShowableSheet(repo, in)
	if ref := domain.ValidateSheetFields(sheet, in.References, in.ProjectKey, in.Reason, false); ref != nil {
		return ProjectView{}, ref
	}
	newCanonicalKey, nextDisplayCandidates, err := s.remoteKeyChange(ctx, repo, in)
	if err != nil {
		return ProjectView{}, err
	}
	newName := strings.TrimSpace(in.DisplayName)
	if newName != "" {
		nextDisplayCandidates = nil // a chosen name wins over one derived from the remote
		if ref := domain.CheckNewDisplayName(newName); ref != nil {
			return ProjectView{}, ref
		}
	}
	opts, err := s.preflightOptions(ctx, repo.OwnerUserID, repo)
	if err != nil {
		return ProjectView{}, err
	}
	if issues := domain.CheckSheetPreflight(sheet, opts); len(issues) > 0 {
		return ProjectView{}, domain.PreflightRefusal(issues)
	}

	if in.BaseVersion != nil && *in.BaseVersion != repo.CurrentVersion {
		return ProjectView{}, domain.Conflict(
			apiv3.CodeStaleVersion,
			fmt.Sprintf("Sheet version conflict: expected %d, current is %d.", *in.BaseVersion, repo.CurrentVersion),
			"Reload the project sheet and retry with the latest base_version.",
		)
	}

	now := s.clock.Now().UTC()
	authorKind, authorAgentID, authorSessionID := sheetAuthor(actor)
	if err := s.writeSheetInTx(ctx, actor, repo, sheet, status, newName, newCanonicalKey, nextDisplayCandidates, in, authorKind, authorAgentID, authorSessionID, now); err != nil {
		return ProjectView{}, err
	}
	updated, err := s.repo.GetRepository(ctx, repo.ID)
	if err != nil {
		return ProjectView{}, err
	}
	return s.hydrateSingle(ctx, updated, true)
}

// VerifySheet marks a repository sheet as verified and resolves open drifts.
func (s *ProjectsService) VerifySheet(ctx context.Context, actor domain.Actor, repoID int64) (ProjectView, error) {
	repo, _, err := s.loadOwnerRepo(ctx, actor, repoID)
	if err != nil {
		return ProjectView{}, err
	}
	presences, err := s.repo.ListPresencesForRepo(ctx, repo.ID)
	if err != nil {
		return ProjectView{}, err
	}
	matches, err := s.sessionMatchesRepo(ctx, actor, repo, presences)
	if err != nil {
		return ProjectView{}, err
	}
	if !matches {
		return ProjectView{}, domain.Forbidden(
			apiv3.CodeNotRepositorySession,
			fmt.Sprintf("This session is not declared on project `%s` and cannot verify its sheet.", repo.DisplayName),
			"Verify the sheet from a session working in this project or from the web interface.",
		)
	}
	if repo.CurrentVersion <= 0 {
		return ProjectView{}, domain.Conflict(
			apiv3.CodeNoVersion,
			fmt.Sprintf("Project `%s` has no sheet to verify yet.", repo.DisplayName),
			"Write a first sheet version before verifying it.",
		)
	}
	now := s.clock.Now().UTC()
	label := actorAuthorLabel(actor)
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		if err := s.repo.VerifyRepository(txCtx, repo.ID, label, now); err != nil {
			return err
		}
		_, err := s.repo.ResolveOpenDriftsForRepo(txCtx, repo.ID, label, "verified", now)
		return err
	})
	if err != nil {
		return ProjectView{}, err
	}
	updated, err := s.repo.GetRepository(ctx, repo.ID)
	if err != nil {
		return ProjectView{}, err
	}
	return s.hydrateSingle(ctx, updated, true)
}

// DisputeSheet marks a repository sheet as disputed with a mandatory reason.
func (s *ProjectsService) DisputeSheet(ctx context.Context, actor domain.Actor, repoID int64, reason string) (ProjectView, error) {
	repo, _, err := s.loadOwnerRepo(ctx, actor, repoID)
	if err != nil {
		return ProjectView{}, err
	}
	cleanReason := strings.TrimSpace(reason)
	if cleanReason == "" || len(cleanReason) > domain.ProjectReasonMax {
		return ProjectView{}, domain.InvalidInput(
			apiv3.CodeReasonRequired,
			fmt.Sprintf("Dispute reason must be 1 to %d characters.", domain.ProjectReasonMax),
			"Provide a concise reason for disputing the sheet.",
			apiv3.FieldProblem{Name: "reason", Problem: fmt.Sprintf("1 to %d characters", domain.ProjectReasonMax)},
		)
	}
	now := s.clock.Now().UTC()
	if err := s.repo.MarkRepository(ctx, repo.ID, "disputed", cleanReason, actorAuthorLabel(actor), now); err != nil {
		return ProjectView{}, err
	}
	updated, err := s.repo.GetRepository(ctx, repo.ID)
	if err != nil {
		return ProjectView{}, err
	}
	return s.hydrateSingle(ctx, updated, true)
}

// ListVersions lists all sheet versions of a repository.
func (s *ProjectsService) ListVersions(ctx context.Context, actor domain.Actor, repoID int64) ([]domain.RepositorySheetVersion, error) {
	repo, _, err := s.loadOwnerRepo(ctx, actor, repoID)
	if err != nil {
		return nil, err
	}
	return s.repo.ListSheetVersions(ctx, repo.ID)
}

// GetVersion returns one sheet version of a repository.
func (s *ProjectsService) GetVersion(ctx context.Context, actor domain.Actor, repoID int64, version int) (domain.RepositorySheetVersion, error) {
	repo, _, err := s.loadOwnerRepo(ctx, actor, repoID)
	if err != nil {
		return domain.RepositorySheetVersion{}, err
	}
	v, err := s.repo.GetSheetVersion(ctx, repo.ID, version)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.RepositorySheetVersion{}, domain.NotFound(
				apiv3.CodeNotFound,
				fmt.Sprintf("Version %d not found for project %d.", version, repo.ID),
				"List available versions with GET /api/v3/projects/{repo_id}/versions.",
			)
		}
		return domain.RepositorySheetVersion{}, err
	}
	return v, nil
}

// RestoreVersion restores an older sheet version as a new version (operator only).
func (s *ProjectsService) RestoreVersion(ctx context.Context, actor domain.Actor, repoID int64, version int, reason string) (ProjectView, error) {
	return s.restoreVersion(ctx, actor, repoID, version, reason, true)
}

func (s *ProjectsService) restoreVersion(ctx context.Context, actor domain.Actor, repoID int64, version int, reason string, resolveAlerts bool) (ProjectView, error) {
	if ref := domain.CheckHumanOperatorOnly(actor, apiv3.CodeNotOperator, "Only the human operator can restore a previous sheet version.", "Use the web interface to restore a sheet version."); ref != nil {
		return ProjectView{}, ref
	}
	repo, _, err := s.loadOwnerRepo(ctx, actor, repoID)
	if err != nil {
		return ProjectView{}, err
	}
	oldVer, err := s.repo.GetSheetVersion(ctx, repo.ID, version)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return ProjectView{}, domain.NotFound(apiv3.CodeNotFound, "Sheet version not found.", "Check the version number.")
		}
		return ProjectView{}, err
	}
	opts, err := s.preflightOptions(ctx, repo.OwnerUserID, repo)
	if err != nil {
		return ProjectView{}, err
	}
	issues := domain.CheckSheetPreflight(domain.ProjectShowableSheet(&oldVer), opts)
	if issues == nil {
		issues = []domain.PreflightIssue{}
	}
	preflightOK := len(issues) == 0 && strings.TrimSpace(oldVer.Title) != ""
	now := s.clock.Now().UTC()
	label := actorAuthorLabel(actor)
	note := strings.TrimSpace(reason)
	if note == "" {
		note = fmt.Sprintf("Restored from v%d", version)
	}
	restoredFrom := oldVer.Version
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		nextVer := repo.CurrentVersion + 1
		if _, err := s.repo.CreateSheetVersion(txCtx, domain.RepositorySheetVersion{
			RepositoryID:     repo.ID,
			Version:          nextVer,
			Title:            oldVer.Title,
			Mission:          oldVer.Mission,
			Purpose:          oldVer.Purpose,
			WhatToAsk:        oldVer.WhatToAsk,
			Responsibilities: oldVer.Responsibilities,
			OutOfScope:       oldVer.OutOfScope,
			Status:           oldVer.Status,
			References:       oldVer.References,
			ProjectKey:       oldVer.ProjectKey,
			AuthorKind:       "human",
			AuthorLabel:      label,
			Reason:           note,
			PreflightOK:      preflightOK,
			PreflightIssues:  issues,
			RestoredFrom:     &restoredFrom,
			CreatedAt:        now,
		}); err != nil {
			return err
		}
		if err := s.repo.UpdateRepositorySheetMeta(txCtx, repo.ID, nextVer, oldVer.Status, true, now); err != nil {
			return err
		}
		if !preflightOK {
			markReason := fmt.Sprintf("Restored from v%d with %d pre-flight issue(s) or empty title", version, len(issues))
			if err := s.repo.MarkRepository(txCtx, repo.ID, "to_review", markReason, label, now); err != nil {
				return err
			}
		}
		if resolveAlerts {
			if _, err := s.repo.ResolveOpenAlertsForRepo(txCtx, repo.ID, label, "superseded", nil, now); err != nil {
				return err
			}
		}
		_, err := s.repo.ResolveOpenDriftsForRepo(txCtx, repo.ID, label, "sheet_updated", now)
		return err
	})
	if err != nil {
		return ProjectView{}, err
	}
	updated, err := s.repo.GetRepository(ctx, repo.ID)
	if err != nil {
		return ProjectView{}, err
	}
	return s.hydrateSingle(ctx, updated, true)
}
