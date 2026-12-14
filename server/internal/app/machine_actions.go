package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

// RevokeMachineResult describes the outcome of revoking a machine's tokens.
type RevokeMachineResult struct {
	Machine       string
	RevokedAt     time.Time
	SessionsEnded int64
}

// WithdrawMachineResult describes the outcome of retiring a machine.
type WithdrawMachineResult struct {
	Machine       string
	RetiredAt     time.Time
	SessionsEnded int64
}

// MergeMachineResult describes the outcome of merging one machine into another.
type MergeMachineResult struct {
	Machine       string
	MergedInto    string
	SessionsEnded int64
}

// SetMachineChoiceParams carries the inputs for recording a machine inventory choice.
type SetMachineChoiceParams struct {
	MachineID     int64
	Kind          string
	State         string
	Key           string
	ToolAccountID *int64
}

// SetMachineChoiceResult describes the persisted machine inventory choice.
type SetMachineChoiceResult struct {
	MachineID int64
	Machine   string
	Kind      string
	Key       string
	State     string
	DecidedAt time.Time
}

// DismissMachineProjectResult describes the updated ignored state of a repository on a machine.
type DismissMachineProjectResult struct {
	Machine string
	Key     string
	Ignored bool
}

func (s *UIService) ownedMachine(ctx context.Context, userID, machineID int64) (domain.Machine, error) {
	m, err := s.repo.GetOwnedMachine(ctx, machineID, userID)
	if errors.Is(err, domain.ErrNotFound) {
		return domain.Machine{}, domain.NotFound(apiv3.CodeNotFound, "Machine not found.", "Choose one of your own machines.")
	}
	if err != nil {
		return domain.Machine{}, err
	}
	return m, nil
}

func (s *UIService) ownedActiveMachine(ctx context.Context, userID, machineID int64) (domain.Machine, error) {
	m, err := s.ownedMachine(ctx, userID, machineID)
	if err == nil && m.RetiredAt != nil {
		return domain.Machine{}, domain.NotFound(apiv3.CodeNotFound, "Machine not found.", "Choose one of your active machines.")
	}
	return m, err
}

// RevokeMachine revokes all active tokens and ends active sessions on a machine owned by actor.
func (s *UIService) RevokeMachine(ctx context.Context, actor domain.Actor, machineID int64, rawReason string) (RevokeMachineResult, error) {
	userID, _, err := requireUIActor(actor)
	if err != nil {
		return RevokeMachineResult{}, err
	}
	reason := strings.TrimSpace(rawReason)
	if reason == "" {
		reason = "Revoked by operator"
	}
	m, err := s.ownedMachine(ctx, userID, machineID)
	if err != nil {
		return RevokeMachineResult{}, err
	}
	now := s.clock.Now().UTC()
	sessionsEnded, err := s.repo.RevokeMachine(ctx, m.ID, now, actorDecider(actor), reason)
	if err != nil {
		return RevokeMachineResult{}, fmt.Errorf("revoke machine %q: %w", m.Name, err)
	}
	return RevokeMachineResult{
		Machine:       m.Name,
		RevokedAt:     now,
		SessionsEnded: sessionsEnded,
	}, nil
}

// WithdrawMachine closes pending work, revokes tokens, ends active sessions, and retires a non-operator machine.
func (s *UIService) WithdrawMachine(ctx context.Context, actor domain.Actor, machineID int64, rawReason string) (WithdrawMachineResult, error) {
	userID, _, err := requireUIActor(actor)
	if err != nil {
		return WithdrawMachineResult{}, err
	}
	reason := strings.TrimSpace(rawReason)
	if reason == "" {
		reason = "Withdrawn by operator"
	}
	m, err := s.ownedMachine(ctx, userID, machineID)
	if err != nil {
		return WithdrawMachineResult{}, err
	}
	if m.IsOperator {
		return WithdrawMachineResult{}, domain.Conflict(apiv3.CodeInvalidField, "Operator machine cannot be withdrawn.", "Choose a non-operator machine.")
	}
	now := s.clock.Now().UTC()
	sessionsEnded, err := s.repo.WithdrawMachine(ctx, m.ID, now, actorDecider(actor), reason)
	if err != nil {
		return WithdrawMachineResult{}, fmt.Errorf("withdraw machine %q: %w", m.Name, err)
	}
	return WithdrawMachineResult{
		Machine:       m.Name,
		RetiredAt:     now,
		SessionsEnded: sessionsEnded,
	}, nil
}

// MergeMachine merges a non-operator source machine into an active non-operator target machine.
func (s *UIService) MergeMachine(ctx context.Context, actor domain.Actor, srcMachineID, dstMachineID int64, rawReason string) (MergeMachineResult, error) {
	userID, _, err := requireUIActor(actor)
	if err != nil {
		return MergeMachineResult{}, err
	}
	src, err := s.ownedMachine(ctx, userID, srcMachineID)
	if err != nil {
		return MergeMachineResult{}, err
	}
	if dstMachineID <= 0 || dstMachineID == src.ID {
		return MergeMachineResult{}, domain.InvalidInput(apiv3.CodeInvalidField, "A distinct target machine is required in 'into_id'.", "Specify the id of an active target machine.")
	}
	if src.IsOperator {
		return MergeMachineResult{}, domain.Conflict(apiv3.CodeOperatorNotRemovable, "Operator machine cannot be merged.", "Choose a non-operator source machine.")
	}
	dst, err := s.ownedActiveMachine(ctx, userID, dstMachineID)
	if err != nil {
		return MergeMachineResult{}, err
	}
	if dst.IsOperator {
		return MergeMachineResult{}, domain.Conflict(apiv3.CodeOperatorNotRemovable, "A machine cannot be merged into the administration entry.", "Choose another target machine.")
	}
	reason := strings.TrimSpace(rawReason)
	if reason == "" {
		reason = fmt.Sprintf("Merged into %s", dst.Name)
	}
	reason = domain.TruncateRunes(reason, 300)
	now := s.clock.Now().UTC()
	sessionsEnded, err := s.repo.MergeMachine(ctx, src.ID, dst.ID, now, actorDecider(actor), reason)
	if err != nil {
		return MergeMachineResult{}, fmt.Errorf("merge machine %q into %q: %w", src.Name, dst.Name, err)
	}
	return MergeMachineResult{
		Machine:       src.Name,
		MergedInto:    dst.Name,
		SessionsEnded: sessionsEnded,
	}, nil
}

func validateMachineChoiceInput(params SetMachineChoiceParams) (kind, state, key string, resolveToolAccountKey bool, err error) {
	kind = strings.TrimSpace(strings.ToLower(params.Kind))
	state = strings.TrimSpace(strings.ToLower(params.State))
	key = strings.TrimSpace(params.Key)
	resolveToolAccountKey = kind == "tool_account" && key == "" && params.ToolAccountID != nil
	validKinds := map[string]bool{
		"tool": true, "root": true, "tool_account": true,
		"repository": true, "trusted_root": true,
	}
	if !validKinds[kind] || (state != "confirmed" && state != "excluded") || (key == "" && !resolveToolAccountKey) {
		return "", "", "", false, domain.InvalidInput(apiv3.CodeInvalidField, "Invalid machine choice parameters.", "Provide valid machine_id, kind, key, and state ('confirmed' or 'excluded').")
	}
	if kind == "repository" || kind == "root" || kind == "trusted_root" {
		canon := domain.CanonicalRepoPathKey(key)
		if canon == "" {
			return "", "", "", false, domain.InvalidInput(
				apiv3.CodeInvalidField,
				"Invalid path key for machine choice.",
				"Provide an absolute non-root path without relative segments.",
				apiv3.FieldProblem{Name: "key", Problem: "must be an absolute canonical path"},
			)
		}
		key = canon
	}
	return kind, state, key, resolveToolAccountKey, nil
}

// SetMachineChoice validates and persists a confirmation or exclusion choice for a machine's inventory item.
func (s *UIService) SetMachineChoice(ctx context.Context, actor domain.Actor, params SetMachineChoiceParams) (SetMachineChoiceResult, error) {
	userID, _, err := requireUIActor(actor)
	if err != nil {
		return SetMachineChoiceResult{}, err
	}
	kind, state, key, resolveToolAccountKey, err := validateMachineChoiceInput(params)
	if err != nil {
		return SetMachineChoiceResult{}, err
	}
	m, err := s.ownedActiveMachine(ctx, userID, params.MachineID)
	if err != nil {
		return SetMachineChoiceResult{}, err
	}
	if resolveToolAccountKey {
		key, err = s.repo.GetOwnedToolAccountKey(ctx, *params.ToolAccountID, userID)
		if errors.Is(err, domain.ErrNotFound) {
			return SetMachineChoiceResult{}, domain.NotFound(apiv3.CodeNotFound, "Tool account was not found.", "Verify the tool_account_id.")
		}
		if err != nil {
			return SetMachineChoiceResult{}, fmt.Errorf("load tool account key for machine choice: %w", err)
		}
	}
	now := s.clock.Now().UTC()
	if err := s.repo.UpsertInventoryChoice(ctx, m.ID, kind, key, state, now, actorDecider(actor)); err != nil {
		return SetMachineChoiceResult{}, err
	}
	return SetMachineChoiceResult{
		MachineID: m.ID,
		Machine:   m.Name,
		Kind:      kind,
		Key:       key,
		State:     state,
		DecidedAt: now,
	}, nil
}

// DismissMachineProject marks or unmarks a repository key as ignored on an active owned machine.
func (s *UIService) DismissMachineProject(ctx context.Context, actor domain.Actor, machineID int64, rawKey string, ignoredPtr *bool) (DismissMachineProjectResult, error) {
	userID, _, err := requireUIActor(actor)
	if err != nil {
		return DismissMachineProjectResult{}, err
	}
	key := strings.TrimSpace(rawKey)
	if key == "" {
		return DismissMachineProjectResult{}, domain.InvalidInput(apiv3.CodeInvalidField, "key is required.", "Provide the repository key.")
	}
	// A path is stored under its canonical key (domain.RepoPathKey); a bare
	// folder name stays as given.
	if ck := domain.CanonicalRepoPathKey(key); ck != "" {
		key = ck
	}
	ignored := true
	if ignoredPtr != nil {
		ignored = *ignoredPtr
	}
	m, err := s.ownedActiveMachine(ctx, userID, machineID)
	if err != nil {
		return DismissMachineProjectResult{}, err
	}
	if err := s.repo.SetIgnoredRepository(ctx, m.ID, key, ignored, s.clock.Now().UTC(), actorDecider(actor)); err != nil {
		return DismissMachineProjectResult{}, fmt.Errorf("update ignored repository: %w", err)
	}
	return DismissMachineProjectResult{
		Machine: m.Name,
		Key:     key,
		Ignored: ignored,
	}, nil
}
