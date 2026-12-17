package app

import (
	"context"
	"fmt"
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/shared/apiv3"
)

// Per-level model choices (#838): PUT /api/v3/ui/model-selection/levels writes
// them, every reader goes through domain.ApplyLevelChoices.

// LevelChoiceInput carries one item of PUT /api/v3/ui/model-selection/levels:
// the model chosen for one level of one (tool, provider). ModelID nil restores
// Odea's default for that level, "" means "no model at this level", an id
// chooses that model.
type LevelChoiceInput struct {
	Tool     string
	Provider string
	Rank     int
	ModelID  *string
}

// SetUIModelSelectionLevels persists the owner's per-level model choices and
// returns the refreshed view.
func (s *OrchestrationService) SetUIModelSelectionLevels(ctx context.Context, actor domain.Actor, inputs []LevelChoiceInput) (ModelSelectionView, error) {
	if actor.Kind != domain.ActorOperator && !actor.CanAdmin() {
		return ModelSelectionView{}, domain.Forbidden(
			apiv3.CodeUIOnly,
			"Model selection configuration is reserved for human operators.",
			"Authenticate through the web interface.",
		)
	}
	now := s.clock.Now().UTC()
	upserts, resets, err := parseLevelChoiceInputs(inputs)
	if err != nil {
		return ModelSelectionView{}, err
	}
	if err := s.persistLevelChoices(ctx, actor, upserts, resets, inputs, now); err != nil {
		return ModelSelectionView{}, err
	}
	return s.GetUIModelSelection(ctx, actor)
}

// parseLevelChoiceInputs validates the PUT items: a valid tool, a canonical
// level rank (10..50), and a model id — nil for restore, "" for no model.
func parseLevelChoiceInputs(inputs []LevelChoiceInput) ([]domain.LevelModelChoice, []ports.LevelChoiceKey, error) {
	var upserts []domain.LevelModelChoice
	var resets []ports.LevelChoiceKey
	for i, in := range inputs {
		tool := domain.NormalizeToolAlias(in.Tool)
		prov := strings.ToLower(strings.TrimSpace(in.Provider))
		if tool == "" {
			return nil, nil, domain.InvalidInput(
				apiv3.CodeInvalidField,
				fmt.Sprintf("choices[%d].tool is required.", i),
				"Specify a valid CLI tool name for each level choice.",
				apiv3.FieldProblem{Name: "choices", Problem: "tool is required"},
			)
		}
		if !domain.IsValidLevelRank(in.Rank) {
			return nil, nil, domain.InvalidInput(
				apiv3.CodeInvalidField,
				fmt.Sprintf("choices[%d].rank (%d) must be one of 10, 20, 30, 40, 50.", i, in.Rank),
				"Use 10 (basic), 20 (standard), 30 (advanced), 40 (expert) or 50 (max).",
				apiv3.FieldProblem{Name: "choices", Problem: "invalid rank"},
			)
		}
		if in.ModelID == nil {
			resets = append(resets, ports.LevelChoiceKey{Tool: tool, Provider: prov, Rank: in.Rank})
			continue
		}
		upserts = append(upserts, domain.LevelModelChoice{
			Tool:      tool,
			Provider:  prov,
			LevelRank: in.Rank,
			ModelID:   strings.TrimSpace(*in.ModelID),
		})
	}
	return upserts, resets, nil
}

// persistLevelChoices writes the choices in one transaction, and also deletes
// the legacy rank-0 rows that a choice or a restore on a level lifts (#838).
func (s *OrchestrationService) persistLevelChoices(ctx context.Context, actor domain.Actor, upserts []domain.LevelModelChoice, resets []ports.LevelChoiceKey, inputs []LevelChoiceInput, now time.Time) error {
	persist := func(txCtx context.Context) error {
		overrideResets, err := s.legacyRank0ResetsForLevels(txCtx, actor.UserID, inputs)
		if err != nil {
			return err
		}
		if len(overrideResets) > 0 {
			if err := s.repo.UpsertUserLevelOverrides(txCtx, actor.UserID, nil, overrideResets, now); err != nil {
				return err
			}
		}
		return s.repo.UpsertUserLevelModelChoices(txCtx, actor.UserID, upserts, resets, now)
	}
	if s.tx != nil {
		return s.tx.WithinTx(ctx, persist)
	}
	return persist(ctx)
}

// legacyRank0ResetsForLevels lists the legacy rank-0 rows to delete: a choice or
// a restore on level R of a (tool, provider) also lifts the "not used
// automatically" rows of the models whose catalog default range covers R,
// so they can be undone from the screen. Only rank-0 rows are ever deleted;
// wildcard (provider "") inputs concern every provider of the tool.
func (s *OrchestrationService) legacyRank0ResetsForLevels(ctx context.Context, ownerUserID int64, inputs []LevelChoiceInput) ([][3]string, error) {
	if len(inputs) == 0 {
		return nil, nil
	}
	installations, err := s.repo.ListInstallationsByOwner(ctx, ownerUserID)
	if err != nil {
		return nil, err
	}
	accounts, err := s.repo.ListToolAccountsByOwner(ctx, ownerUserID)
	if err != nil {
		return nil, err
	}
	stored, err := s.repo.ListUserLevelOverrides(ctx, ownerUserID)
	if err != nil {
		return nil, err
	}
	catalog := domain.ExpandLocalGridModels(domain.ModelsFor(installations), accounts)
	var out [][3]string
	seen := make(map[[3]string]bool)
	for _, in := range inputs {
		for _, key := range legacyRank0ResetsForInput(catalog, stored, in) {
			if !seen[key] {
				seen[key] = true
				out = append(out, key)
			}
		}
	}
	return out, nil
}

// legacyRank0ResetsForInput lists the legacy rank-0 rows one PUT item lifts: the
// rows of the catalog models of its (tool, provider) whose default range covers
// its level. A wildcard (provider "") input concerns every provider of the tool.
func legacyRank0ResetsForInput(catalog []domain.AvailableModel, stored []domain.UserLevelOverride, in LevelChoiceInput) [][3]string {
	tool := domain.NormalizeToolAlias(in.Tool)
	prov := strings.ToLower(strings.TrimSpace(in.Provider))
	if tool == "" || !domain.IsValidLevelRank(in.Rank) {
		return nil
	}
	var out [][3]string
	for _, m := range catalog {
		if !catalogModelCoversLevel(m, tool, prov, in.Rank) {
			continue
		}
		for _, ov := range stored {
			if ov.Rank == 0 && domain.LegacyOverrideMatches(ov, m.Tool, m.Account, m.LevelID()) {
				out = append(out, [3]string{ov.Tool, ov.Provider, ov.ModelID})
			}
		}
	}
	return out
}

// catalogModelCoversLevel reports whether a catalog model belongs to the
// (tool, provider) of an input — wildcard provider included — and its default
// range covers the input's level.
func catalogModelCoversLevel(m domain.AvailableModel, tool, prov string, rank int) bool {
	if !strings.EqualFold(domain.NormalizeToolAlias(m.Tool), tool) {
		return false
	}
	if prov != "" && strings.ToLower(strings.TrimSpace(m.Account)) != prov {
		return false
	}
	return domain.LevelsServedOf(m.Rank, m.UpToRank).Has(rank)
}
