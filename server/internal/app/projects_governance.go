package app

import (
	"agora/server/internal/domain"
	"agora/shared/apiv3"
	"context"
	"errors"
	"fmt"
	"strings"
)

// UpdateKeys updates a repository's canonical key and aliases (operator only).
func (s *ProjectsService) UpdateKeys(ctx context.Context, actor domain.Actor, repoID int64, canonicalKey string, aliases []string) (ProjectView, error) {
	if ref := domain.CheckHumanOperatorOnly(actor, apiv3.CodeNotOperator, "Only the human operator can edit repository keys.", "Use the web interface to edit keys."); ref != nil {
		return ProjectView{}, ref
	}
	repo, _, err := s.loadOwnerRepo(ctx, actor, repoID)
	if err != nil {
		return ProjectView{}, err
	}
	cleanKey := strings.TrimSpace(canonicalKey)
	if cleanKey == "" || len(cleanKey) > domain.ProjectCanonicalKeyMax {
		return ProjectView{}, domain.InvalidInput(apiv3.CodeInvalidField, "canonical_key is invalid.", "Provide a non-empty canonical key.")
	}
	now := s.clock.Now().UTC()
	var nextDisplayCandidates []string
	if !strings.EqualFold(cleanKey, repo.CanonicalKey) {
		nextDisplayCandidates = domain.NextDisplayNameCandidatesForRemoteChange(repo.DisplayName, repo.CanonicalKey, cleanKey)
	}
	if err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		if err := s.repo.UpdateRepositoryKeys(txCtx, repo.OwnerUserID, repo.ID, cleanKey, aliases, now); err != nil {
			if errors.Is(err, domain.ErrConflict) {
				return domain.Conflict(
					apiv3.CodeRepositoryExists,
					fmt.Sprintf("A project with key `%s` already exists.", cleanKey),
					"Choose a different canonical key or merge the duplicate repositories.",
				)
			}
			return err
		}
		if len(nextDisplayCandidates) > 0 {
			if _, _, err := s.repo.UpdateRepositoryDisplayNameIfAvailable(txCtx, repo.OwnerUserID, repo.ID, nextDisplayCandidates, now); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return ProjectView{}, err
	}
	updated, err := s.repo.GetRepository(ctx, repo.ID)
	if err != nil {
		return ProjectView{}, err
	}
	return s.hydrateSingle(ctx, updated, true)
}

// SetRepositorySpaces replaces a repository's space memberships and all_spaces flag (operator only).
func (s *ProjectsService) SetRepositorySpaces(ctx context.Context, actor domain.Actor, repoID int64, spaces []string, allSpaces bool) (ProjectView, error) {
	if ref := domain.CheckHumanOperatorOnly(actor, apiv3.CodeNotOperator, "Only the human operator can assign spaces to a project.", "Use the web interface to set project spaces."); ref != nil {
		return ProjectView{}, ref
	}
	repo, _, err := s.loadOwnerRepo(ctx, actor, repoID)
	if err != nil {
		return ProjectView{}, err
	}
	clean, ok := domain.NormalizeSpaceKeys(spaces)
	if !ok {
		return ProjectView{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"spaces contains an invalid space key.",
			"Pass space keys returned by GET /api/v3/ui/spaces.",
			apiv3.FieldProblem{Name: "spaces", Problem: "contains an invalid space key"},
		)
	}
	if err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		return s.repo.UpdateRepositorySpaces(txCtx, repo.OwnerUserID, repo.ID, clean, allSpaces, s.clock.Now().UTC())
	}); err != nil {
		return ProjectView{}, err
	}
	updated, err := s.repo.GetRepository(ctx, repo.ID)
	if err != nil {
		return ProjectView{}, err
	}
	return s.hydrateSingle(ctx, updated, true)
}

// SetClientZDR says whether a project works for a client who requires zero data
// retention (operator only).
func (s *ProjectsService) SetClientZDR(ctx context.Context, actor domain.Actor, repoID int64, clientZDR bool) (ProjectView, error) {
	if ref := domain.CheckHumanOperatorOnly(actor, apiv3.CodeNotOperator, "Only the human operator can mark a project as working for a client under zero data retention.", "Ask the owner of the project to set the mark in the web interface."); ref != nil {
		return ProjectView{}, ref
	}
	repo, _, err := s.loadOwnerRepo(ctx, actor, repoID)
	if err != nil {
		return ProjectView{}, err
	}
	if err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		return s.repo.UpdateRepositoryClientZDR(txCtx, repo.OwnerUserID, repo.ID, clientZDR, s.clock.Now().UTC())
	}); err != nil {
		return ProjectView{}, err
	}
	updated, err := s.repo.GetRepository(ctx, repo.ID)
	if err != nil {
		return ProjectView{}, err
	}
	return s.hydrateSingle(ctx, updated, true)
}

// SetNoSupervised says whether a project refuses the subscriptions a company supervises
// (operator only).
func (s *ProjectsService) SetNoSupervised(ctx context.Context, actor domain.Actor, repoID int64, noSupervised bool) (ProjectView, error) {
	if ref := domain.CheckHumanOperatorOnly(actor, apiv3.CodeNotOperator, "Only the human operator can close a project to supervised subscriptions, or open it again.", "Ask the owner of the project to change the setting in the web interface."); ref != nil {
		return ProjectView{}, ref
	}
	repo, _, err := s.loadOwnerRepo(ctx, actor, repoID)
	if err != nil {
		return ProjectView{}, err
	}
	if err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		return s.repo.UpdateRepositoryNoSupervised(txCtx, repo.OwnerUserID, repo.ID, noSupervised, s.clock.Now().UTC())
	}); err != nil {
		return ProjectView{}, err
	}
	updated, err := s.repo.GetRepository(ctx, repo.ID)
	if err != nil {
		return ProjectView{}, err
	}
	return s.hydrateSingle(ctx, updated, true)
}

// ResolveAlert resolves an open owner review alert (operator only).
func (s *ProjectsService) ResolveAlert(ctx context.Context, actor domain.Actor, alertID int64, action, reason string) (domain.RepositoryAlert, error) {
	if ref := domain.CheckHumanOperatorOnly(actor, apiv3.CodeNotOperator, "Only the human operator can resolve sheet alerts.", "Use the web interface to resolve alerts."); ref != nil {
		return domain.RepositoryAlert{}, ref
	}
	alert, err := s.repo.GetAlert(ctx, alertID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.RepositoryAlert{}, domain.NotFound(apiv3.CodeNotFound, "Alert not found.", "Check the alert identifier.")
		}
		return domain.RepositoryAlert{}, err
	}
	if alert.OwnerUserID != actor.UserID {
		return domain.RepositoryAlert{}, domain.NotFound(apiv3.CodeNotFound, "Alert not found.", "Check the alert identifier.")
	}
	if alert.ResolvedAt != nil {
		return domain.RepositoryAlert{}, domain.Conflict(apiv3.CodeAlreadyResolved, "Alert is already resolved.", "Reload your alerts.")
	}
	act := strings.ToLower(strings.TrimSpace(action))
	var resolution string
	switch act {
	case "keep":
		resolution = "kept"
	case "restore":
		resolution = "restored"
	default:
		return domain.RepositoryAlert{}, domain.InvalidInput(apiv3.CodeInvalidField, "action must be keep or restore.", "Send keep or restore.")
	}
	now := s.clock.Now().UTC()
	if act == "restore" {
		if alert.BaseVersion == nil || alert.Kind == "dispute_unanswered" {
			return domain.RepositoryAlert{}, domain.InvalidInput(
				apiv3.CodeInvalidField,
				"This alert has no previous version to restore.",
				"Use `keep` or edit the project sheet directly.",
			)
		}
		note := strings.TrimSpace(reason)
		if note == "" {
			note = fmt.Sprintf("Restored v%d from review alert", *alert.BaseVersion)
		}
		if _, err := s.restoreVersion(ctx, actor, alert.RepositoryID, *alert.BaseVersion, note, false); err != nil {
			return domain.RepositoryAlert{}, err
		}
		return s.repo.ResolveAlert(ctx, alert.ID, actorAuthorLabel(actor), resolution, now)
	}
	var resolved domain.RepositoryAlert
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		var err error
		resolved, err = s.repo.ResolveAlert(txCtx, alert.ID, actorAuthorLabel(actor), resolution, now)
		if err != nil {
			return err
		}
		if alert.Kind == "dispute_unanswered" {
			repo, err := s.repo.GetRepository(txCtx, alert.RepositoryID)
			if err != nil {
				return err
			}
			if repo.Mark == "disputed" {
				return s.repo.ClearRepositoryMark(txCtx, repo.ID, now)
			}
		}
		return nil
	})
	return resolved, err
}

// -- Reversible merges -------------------------------------------------------

// DeclareSame merges two duplicate repositories in the owner's universe reversibly.
func (s *ProjectsService) DeclareSame(ctx context.Context, actor domain.Actor, firstID, secondID int64) (MergeResult, error) {
	if firstID == secondID {
		return MergeResult{}, domain.InvalidInput(apiv3.CodeInvalidField, "Cannot merge a repository with itself.", "Provide two distinct repository IDs.")
	}
	repoA, _, err := s.loadOwnerRepo(ctx, actor, firstID)
	if err != nil {
		return MergeResult{}, err
	}
	repoB, _, err := s.loadOwnerRepo(ctx, actor, secondID)
	if err != nil {
		return MergeResult{}, err
	}
	if repoA.MergedIntoID != nil || repoB.MergedIntoID != nil {
		return MergeResult{}, domain.Conflict(apiv3.CodeAlreadyDecided, "One of the repositories is already merged.", "Unmerge it first if needed.")
	}

	var verA, verB *domain.RepositorySheetVersion
	if repoA.CurrentVersion > 0 {
		if v, err := s.repo.GetSheetVersion(ctx, repoA.ID, repoA.CurrentVersion); err == nil {
			verA = &v
		}
	}
	if repoB.CurrentVersion > 0 {
		if v, err := s.repo.GetSheetVersion(ctx, repoB.ID, repoB.CurrentVersion); err == nil {
			verB = &v
		}
	}
	target, source := domain.ChooseMergeTarget(repoA, verA, repoB, verB)
	now := s.clock.Now().UTC()

	var merge domain.RepositoryMerge
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		var err error
		merge, err = s.repo.MergeRepositories(txCtx, actor.UserID, target.ID, source.ID, actorAuthorLabel(actor), now)
		if err != nil {
			return err
		}
		// The absorbed repository no longer owns review items: close them with the merge.
		label := actorAuthorLabel(actor)
		if _, err := s.repo.ResolveOpenAlertsForRepo(txCtx, source.ID, label, "superseded", nil, now); err != nil {
			return err
		}
		_, err = s.repo.ResolveOpenDriftsForRepo(txCtx, source.ID, label, "superseded", now)
		return err
	})
	if err != nil {
		return MergeResult{}, err
	}
	tRepo, err := s.repo.GetRepository(ctx, target.ID)
	if err != nil {
		return MergeResult{}, err
	}
	sRepo, err := s.repo.GetRepository(ctx, source.ID)
	if err != nil {
		return MergeResult{}, err
	}
	tView, err := s.hydrateSingle(ctx, tRepo, false)
	if err != nil {
		return MergeResult{}, err
	}
	sView, err := s.hydrateSingle(ctx, sRepo, false)
	if err != nil {
		return MergeResult{}, err
	}
	return MergeResult{Merge: merge, Target: tView, Source: sView}, nil
}

// UnmergeProject reverses the latest merge of a previously merged repository.
func (s *ProjectsService) UnmergeProject(ctx context.Context, actor domain.Actor, repoID int64) (MergeResult, error) {
	repo, _, err := s.loadOwnerRepo(ctx, actor, repoID)
	if err != nil {
		return MergeResult{}, err
	}
	if repo.MergedIntoID == nil {
		return MergeResult{}, domain.Conflict(apiv3.CodeInvalidField, "This repository is not currently merged.", "Specify the ID of a merged repository.")
	}
	now := s.clock.Now().UTC()
	var merge domain.RepositoryMerge
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		var err error
		merge, err = s.repo.UnmergeRepository(txCtx, actor.UserID, repo.ID, actorAuthorLabel(actor), now)
		return err
	})
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return MergeResult{}, domain.NotFound(apiv3.CodeNotFound, "No active merge found for this repository.", "Check the repository merge state.")
		}
		if errors.Is(err, domain.ErrConflict) {
			return MergeResult{}, domain.Conflict(
				apiv3.CodeRepositoryExists,
				"Cannot unmerge: the target repository currently uses this project's original display name or primary remote.",
				"Rename the target repository or change its primary remote, then retry unmerge.",
			)
		}
		return MergeResult{}, err
	}
	tRepo, err := s.repo.GetRepository(ctx, merge.TargetRepositoryID)
	if err != nil {
		return MergeResult{}, err
	}
	sRepo, err := s.repo.GetRepository(ctx, merge.SourceRepositoryID)
	if err != nil {
		return MergeResult{}, err
	}
	tView, err := s.hydrateSingle(ctx, tRepo, false)
	if err != nil {
		return MergeResult{}, err
	}
	sView, err := s.hydrateSingle(ctx, sRepo, false)
	if err != nil {
		return MergeResult{}, err
	}
	return MergeResult{Merge: merge, Target: tView, Source: sView}, nil
}

// -- Repository mandates (human operator only) -------------------------------

// SetMandate grants or replaces a repository mandate (human operator only).
func (s *ProjectsService) SetMandate(ctx context.Context, actor domain.Actor, repoID int64, scope, exceptions string) (ProjectView, error) {
	if ref := domain.CheckHumanOperatorOnly(
		actor,
		apiv3.CodeInterfaceOnly,
		"Only the human owner through the web interface can grant, modify, or revoke a repository mandate.",
		"Manage repository mandates from the Projects screen in the web interface.",
	); ref != nil {
		return ProjectView{}, ref
	}
	repo, _, err := s.loadOwnerRepo(ctx, actor, repoID)
	if err != nil {
		return ProjectView{}, err
	}
	cleanScope, cleanExc, ref := domain.ValidateMandateFields(scope, exceptions)
	if ref != nil {
		return ProjectView{}, ref
	}
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		_, err := s.repo.SetRepositoryMandate(txCtx, domain.RepositoryMandate{
			OwnerUserID:  actor.UserID,
			RepositoryID: repo.ID,
			Scope:        cleanScope,
			Exceptions:   cleanExc,
			GrantedAt:    s.clock.Now().UTC(),
			GrantedBy:    actorAuthorLabel(actor),
		})
		return err
	})
	if err != nil {
		return ProjectView{}, err
	}
	return s.hydrateSingle(ctx, repo, true)
}

// RevokeMandate revokes the active repository mandate (human operator only).
func (s *ProjectsService) RevokeMandate(ctx context.Context, actor domain.Actor, repoID int64) (ProjectView, error) {
	if ref := domain.CheckHumanOperatorOnly(
		actor,
		apiv3.CodeInterfaceOnly,
		"Only the human owner through the web interface can grant, modify, or revoke a repository mandate.",
		"Manage repository mandates from the Projects screen in the web interface.",
	); ref != nil {
		return ProjectView{}, ref
	}
	repo, _, err := s.loadOwnerRepo(ctx, actor, repoID)
	if err != nil {
		return ProjectView{}, err
	}
	_, revoked, err := s.repo.RevokeRepositoryMandate(ctx, repo.ID, actorAuthorLabel(actor), s.clock.Now().UTC())
	if err != nil {
		return ProjectView{}, err
	}
	if !revoked {
		return ProjectView{}, domain.NotFound(apiv3.CodeNotFound, "No active mandate exists for this project.", "Grant a mandate before revoking it.")
	}
	return s.hydrateSingle(ctx, repo, true)
}
