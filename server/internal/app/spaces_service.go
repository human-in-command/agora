package app

import (
	"context"
	"errors"
	"fmt"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

// ListSpaces returns the caller's spaces (default space first, then alphabetical),
// ensuring the user's default space exists.
func (s *ProjectsService) ListSpaces(ctx context.Context, actor domain.Actor) ([]domain.Space, error) {
	if actor.UserID <= 0 || actor.Kind == domain.ActorGateway {
		return nil, domain.Forbidden(
			apiv3.CodeAccessDenied,
			"This caller cannot list spaces.",
			"Authenticate as a user operator.",
		)
	}
	if _, err := s.repo.EnsureDefaultSpace(ctx, actor.UserID, s.clock.Now().UTC()); err != nil {
		return nil, err
	}
	return s.repo.ListSpaces(ctx, actor.UserID)
}

// CreateSpace creates a new user-owned space from a human label (operator only).
func (s *ProjectsService) CreateSpace(ctx context.Context, actor domain.Actor, label string) (domain.Space, error) {
	if ref := domain.CheckHumanOperatorOnly(actor, apiv3.CodeNotOperator, "Only the human operator can create a space.", "Use the web interface to manage spaces."); ref != nil {
		return domain.Space{}, ref
	}
	cleanLabel, ref := domain.CheckSpaceLabel(label)
	if ref != nil {
		return domain.Space{}, ref
	}
	key, ok := domain.DeriveSpaceKey(cleanLabel)
	if !ok {
		return domain.Space{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("Cannot derive a valid space key from %q.", cleanLabel),
			"Choose a label containing letters (not reserved 'all' or digits alone).",
			apiv3.FieldProblem{Name: "label", Problem: "does not produce a valid space key"},
		)
	}
	now := s.clock.Now().UTC()
	var created domain.Space
	if err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		if _, err := s.repo.EnsureDefaultSpace(txCtx, actor.UserID, now); err != nil {
			return err
		}
		var err error
		created, err = s.repo.CreateSpace(txCtx, actor.UserID, key, cleanLabel, false, now)
		if errors.Is(err, domain.ErrConflict) {
			return domain.Conflict(
				apiv3.CodeSpaceKeyTaken,
				fmt.Sprintf("A space with key %q already exists.", key),
				"Choose a different label.",
			)
		}
		return err
	}); err != nil {
		return domain.Space{}, err
	}
	return created, nil
}

// RenameSpace updates a space's display label while keeping its key immutable (operator only).
func (s *ProjectsService) RenameSpace(ctx context.Context, actor domain.Actor, rawKey, label string) (domain.Space, error) {
	if ref := domain.CheckHumanOperatorOnly(actor, apiv3.CodeNotOperator, "Only the human operator can rename a space.", "Use the web interface to manage spaces."); ref != nil {
		return domain.Space{}, ref
	}
	key, ok := domain.NormalizeSpaceKey(rawKey)
	if !ok {
		return domain.Space{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("Invalid space key %q.", rawKey),
			"Use a valid space key from GET /api/v3/ui/spaces.",
			apiv3.FieldProblem{Name: "key", Problem: "invalid space key"},
		)
	}
	cleanLabel, ref := domain.CheckSpaceLabel(label)
	if ref != nil {
		return domain.Space{}, ref
	}
	var updated domain.Space
	if err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		var err error
		updated, err = s.repo.RenameSpace(txCtx, actor.UserID, key, cleanLabel, s.clock.Now().UTC())
		if errors.Is(err, domain.ErrNotFound) {
			return domain.NotFound(
				apiv3.CodeNotFound,
				fmt.Sprintf("Space %q was not found.", key),
				"Check GET /api/v3/ui/spaces for your spaces.",
			)
		}
		return err
	}); err != nil {
		return domain.Space{}, err
	}
	return updated, nil
}

// DeleteSpace deletes a non-default space (operator only), enforcing the 409
// space_is_default and space_in_use pre-flight guardrails and reassigning any
// orphaned projects to the user's default space when confirm=true.
func (s *ProjectsService) DeleteSpace(ctx context.Context, actor domain.Actor, rawKey string, confirm bool) error {
	if ref := domain.CheckHumanOperatorOnly(actor, apiv3.CodeNotOperator, "Only the human operator can delete a space.", "Use the web interface to manage spaces."); ref != nil {
		return ref
	}
	key, ok := domain.NormalizeSpaceKey(rawKey)
	if !ok {
		return domain.InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("Invalid space key %q.", rawKey),
			"Use a valid space key from GET /api/v3/ui/spaces.",
			apiv3.FieldProblem{Name: "key", Problem: "invalid space key"},
		)
	}
	now := s.clock.Now().UTC()
	return s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		sp, err := s.repo.GetSpaceByKey(txCtx, actor.UserID, key)
		if errors.Is(err, domain.ErrNotFound) {
			return domain.NotFound(
				apiv3.CodeNotFound,
				fmt.Sprintf("Space %q was not found.", key),
				"Check GET /api/v3/ui/spaces for your spaces.",
			)
		}
		if err != nil {
			return err
		}
		affected, err := s.repo.ListSpaceProjects(txCtx, actor.UserID, sp.ID)
		if err != nil {
			return err
		}
		if ref := domain.CheckDeleteSpace(sp, affected, confirm); ref != nil {
			return ref
		}
		defSpace, err := s.repo.EnsureDefaultSpace(txCtx, actor.UserID, now)
		if err != nil {
			return err
		}
		return s.repo.DeleteSpaceAndReassignOrphans(txCtx, actor.UserID, sp.ID, defSpace.ID, now)
	})
}

// SpaceKeyExists reports whether userID owns a space with key.
func (s *ProjectsService) SpaceKeyExists(ctx context.Context, userID int64, key string) (bool, error) {
	if userID <= 0 {
		return false, nil
	}
	return s.repo.SpaceKeyExists(ctx, userID, key)
}
