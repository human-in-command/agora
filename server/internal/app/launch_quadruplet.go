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

type quadrupletResolution struct {
	InstID    *int64
	AccountID *int64
	Model     string
	Provider  string
	Refusal   *domain.Refusal
}

func needsAccountMarginInputs(inst domain.Installation, accounts []domain.ToolAccount) (needQuotas, needLocalActive bool) {
	if len(inst.Accounts) > 1 {
		needQuotas = true
	}
	provCount := make(map[string]int, len(accounts))
	localCount := 0
	for _, a := range accounts {
		prov := strings.ToLower(strings.TrimSpace(a.Provider))
		if prov != "" {
			provCount[prov]++
			if provCount[prov] > 1 {
				needQuotas = true
			}
		}
		if domain.EffectiveAccountBillingTier(a) == domain.BillingTierLocal {
			localCount++
		}
	}
	if localCount > 1 {
		needLocalActive = true
	}
	return needQuotas, needLocalActive
}

// resolveLaunchQuadruplet enforces the coherent (machine, tool, account, model)
// quadruplet once the target tool and model have been selected (explicitly or
// via arbitration). A model outside the target tool's declared catalog on the
// machine is refused with the list of available models, and the account is
// derived from the installation's model lists rather than from the tool's
// default account.
func (s *OrchestrationService) resolveLaunchQuadruplet(
	ctx context.Context,
	ownerUserID int64,
	machineName string,
	availableInstallations []domain.Installation,
	targetInstID *int64,
	chosenTool, chosenModel, chosenProvider string,
	ownerAccounts []domain.ToolAccount,
) (quadrupletResolution, error) {
	res := quadrupletResolution{
		InstID:   targetInstID,
		Model:    strings.TrimSpace(chosenModel),
		Provider: strings.ToLower(strings.TrimSpace(chosenProvider)),
	}
	targetInst := findInstallationByIDOrTool(availableInstallations, targetInstID, chosenTool)
	if targetInst == nil {
		return res, nil
	}
	inst := *targetInst
	if strings.TrimSpace(inst.MachineName) == "" {
		inst.MachineName = machineName
	}
	id := inst.ID
	res.InstID = &id

	if res.Model != "" && !domain.IsToolOwnPick(res.Model) && domain.InstallationDeclaresCatalog(inst) {
		resolvedID, ok := domain.MatchInstallationModel(inst, res.Model)
		if !ok {
			res.Refusal = domain.ModelNotInToolCatalogRefusal(
				inst.MachineName, chosenTool, res.Model, domain.InstallationAvailableModels(inst),
			)
			return res, nil
		}
		res.Model = resolvedID
	}

	var (
		quotas          []domain.QuotaWindow
		activeByAccount map[int64]int
	)
	needQuotas, needLocalActive := needsAccountMarginInputs(inst, ownerAccounts)
	if needQuotas && ownerUserID > 0 {
		if q, err := s.repo.ListQuotasByOwner(ctx, ownerUserID); err == nil {
			quotas = q
		}
	}
	if needLocalActive && ownerUserID > 0 {
		if openSessions, err := s.repo.ListOpenSessionsForArbitration(ctx, ownerUserID); err == nil {
			activeByAccount = domain.CountActiveSessionsByAccount(openSessions)
		}
	}

	resolved := domain.ResolveLaunchAccount(domain.LaunchAccountInput{
		Installation:      inst,
		ModelID:           res.Model,
		PreferredProvider: res.Provider,
		Accounts:          ownerAccounts,
		Quotas:            quotas,
		ActiveByAccount:   activeByAccount,
		Now:               s.clock.Now().UTC(),
	})
	if resolved.Suspended != nil {
		res.Refusal = resolved.Suspended
		return res, nil
	}
	if resolved.OutOfCatalog != nil {
		res.Refusal = resolved.OutOfCatalog
		return res, nil
	}
	if resolved.ResolvedModelID != "" {
		res.Model = resolved.ResolvedModelID
	}
	res.AccountID = resolved.AccountID
	if resolved.Provider != "" {
		res.Provider = resolved.Provider
	}
	return res, nil
}

// prepareHandoffQuadruplet validates the requested tool and model against the
// session's machine installations and resolves the coherent installation and
// account for the successor.
func (s *OrchestrationService) prepareHandoffQuadruplet(
	ctx context.Context,
	sess domain.SessionDetail,
	reqTool, reqModel, targetTool, finalModel, preferredProvider string,
	project handoffProject,
) (quadrupletResolution, error) {
	if strings.TrimSpace(targetTool) == "" {
		if ref := domain.CheckModelRequiresTool("", reqModel); ref != nil {
			return quadrupletResolution{Refusal: ref}, nil
		}
		return quadrupletResolution{Model: finalModel, Provider: preferredProvider}, nil
	}
	if sess.OwnerUserID <= 0 || sess.MachineID <= 0 {
		return quadrupletResolution{Model: finalModel, Provider: preferredProvider}, nil
	}
	allInstallations := project.machine
	if len(allInstallations) == 0 {
		var err error
		allInstallations, err = s.repo.ListInstallationsByMachine(ctx, sess.MachineID)
		if err != nil {
			return quadrupletResolution{}, fmt.Errorf("list installations for machine %d: %w", sess.MachineID, err)
		}
	}
	choices, err := s.repo.ListInventoryChoicesByMachine(ctx, sess.MachineID)
	if err != nil {
		return quadrupletResolution{}, fmt.Errorf("list inventory choices for machine %d: %w", sess.MachineID, err)
	}
	ownerAccounts := project.accounts
	if len(ownerAccounts) == 0 {
		ownerAccounts, err = s.repo.ListToolAccountsByOwner(ctx, sess.OwnerUserID)
		if err != nil {
			return quadrupletResolution{}, fmt.Errorf("list tool accounts for owner %d: %w", sess.OwnerUserID, err)
		}
	}
	declaredInstallations, availableInstallations, availableTools := filterAvailableInstallations(allInstallations, choices)
	if reqTool != "" && len(declaredInstallations) > 0 {
		if matchInstalledTool(reqTool, reqTool, availableInstallations) == nil {
			why := fmt.Sprintf("Tool %q is not served by machine %q (no available tools).", reqTool, sess.MachineName)
			whatToDo := fmt.Sprintf("Verify tool installations and exclusions on machine %q.", sess.MachineName)
			if len(availableTools) > 0 {
				availList := strings.Join(availableTools, ", ")
				why = fmt.Sprintf("Tool %q is not served by machine %q (available: %s).", reqTool, sess.MachineName, availList)
				whatToDo = fmt.Sprintf("Choose one of the available tools on %s: %s.", sess.MachineName, availList)
			}
			return quadrupletResolution{
				Refusal: domain.InvalidInput(
					apiv3.CodeInvalidField,
					why,
					whatToDo,
					apiv3.FieldProblem{Name: "tool", Problem: "not served by target machine"},
				),
			}, nil
		}
	}
	return s.resolveLaunchQuadruplet(
		ctx, sess.OwnerUserID, sess.MachineName, availableInstallations, nil,
		targetTool, finalModel, preferredProvider, ownerAccounts,
	)
}

// handoffSpawnActionTarget returns the coherent target installation, account,
// provider, and owner accounts for a handoff's spawn action, never falling back
// to an installation's default tool_account_id on a multi-account mismatch.
func (s *OrchestrationService) handoffSpawnActionTarget(
	ctx context.Context,
	sess domain.SessionDetail,
	prep preparedHandoff,
) (*int64, *int64, string, []domain.ToolAccount) {
	if prep.TargetInstID != nil && prep.TargetAccountID != nil {
		var accounts []domain.ToolAccount
		if len(prep.Project.accounts) > 0 {
			accounts = prep.Project.accounts
		} else if sess.OwnerUserID > 0 {
			accounts, _ = s.repo.ListToolAccountsByOwner(ctx, sess.OwnerUserID)
		}
		return prep.TargetInstID, prep.TargetAccountID, prep.Provider, accounts
	}
	return s.resolveHandoffTargetAccount(ctx, sess, prep.Tool, prep.Model, prep.Provider)
}

func applyHandoffOptionalParams(paramsMap map[string]any, prep preparedHandoff, approvedBy int64) {
	if prep.Model != "" {
		paramsMap["model"] = prep.Model
	}
	if prep.Reasoning != "" {
		paramsMap["reasoning"] = prep.Reasoning
	}
	if prep.Level != "" {
		paramsMap["level"] = prep.Level
	}
	if prep.LevelFallback != nil {
		paramsMap["level_fallback"] = prep.LevelFallback
	}
	if prep.Isolation != "" {
		paramsMap["isolation"] = prep.Isolation
	}
	if prep.FallbackCredit {
		paramsMap["fallback_credit"] = true
	}
	if approvedBy > 0 {
		paramsMap["approved_by"] = approvedBy
	}
	if prep.LaunchChoice == domain.ChoiceOdea {
		paramsMap["choice"] = domain.ChoiceOdea
	}
}

// resolveHandoffTargetAccount resolves the target installation and account for
// a handoff spawn action without ever falling back to an unrelated tool default.
func (s *OrchestrationService) resolveHandoffTargetAccount(
	ctx context.Context,
	sess domain.SessionDetail,
	tool, model, provider string,
) (*int64, *int64, string, []domain.ToolAccount) {
	if sess.OwnerUserID <= 0 || sess.MachineID <= 0 || strings.TrimSpace(tool) == "" {
		return nil, nil, strings.ToLower(strings.TrimSpace(provider)), nil
	}
	accounts, _ := s.repo.ListToolAccountsByOwner(ctx, sess.OwnerUserID)
	insts, err := s.repo.ListInstallationsByMachine(ctx, sess.MachineID)
	if err != nil || len(insts) == 0 {
		if inst, fErr := s.repo.FindInstallationByMachineAndTool(ctx, sess.MachineID, tool); fErr == nil {
			insts = []domain.Installation{inst}
		}
	}
	quad, qErr := s.resolveLaunchQuadruplet(
		ctx, sess.OwnerUserID, sess.MachineName, insts, nil, tool, model, provider, accounts,
	)
	if qErr != nil || quad.Refusal != nil {
		return quad.InstID, nil, strings.ToLower(strings.TrimSpace(provider)), accounts
	}
	return quad.InstID, quad.AccountID, quad.Provider, accounts
}

// populateActionAccountParams attaches the resolved account metadata to a spawn
// action's JSON parameters map.
func populateActionAccountParams(
	paramsMap map[string]any,
	targetAccountID *int64,
	chosenProvider string,
	accounts []domain.ToolAccount,
) {
	var resolvedAccount *domain.ToolAccount
	if targetAccountID != nil && *targetAccountID > 0 {
		for i := range accounts {
			if accounts[i].ID == *targetAccountID {
				resolvedAccount = &accounts[i]
				break
			}
		}
	}
	prov := strings.ToLower(strings.TrimSpace(chosenProvider))
	if prov == "" && resolvedAccount != nil {
		prov = strings.ToLower(strings.TrimSpace(resolvedAccount.Provider))
	}
	if prov != "" {
		paramsMap["provider"] = prov
	}
	if targetAccountID != nil && *targetAccountID > 0 {
		paramsMap["tool_account_id"] = *targetAccountID
	}
	if resolvedAccount != nil {
		if l := strings.TrimSpace(resolvedAccount.Label); l != "" {
			paramsMap["account_label"] = l
		}
		if k := strings.TrimSpace(resolvedAccount.Key); k != "" {
			paramsMap["account_key"] = k
		}
		if t := strings.TrimSpace(resolvedAccount.Type); t != "" {
			paramsMap["account_type"] = t
		}
	}
}

// resolveSessionCreditProvider returns the provider of an open session for
// credit failover and reset wake-ups, preferring the session's own recorded
// tool_account_id and model-derived account before falling back to the
// installation's default provider.
func resolveSessionCreditProvider(
	sess ports.WorkerCreditSession,
	tool string,
	installations []domain.Installation,
	accounts []domain.ToolAccount,
	accountByID map[int64]domain.ToolAccount,
) string {
	if sess.ToolAccountID != nil && *sess.ToolAccountID > 0 {
		if acc, ok := accountByID[*sess.ToolAccountID]; ok {
			if prov := strings.ToLower(strings.TrimSpace(acc.Provider)); prov != "" {
				return prov
			}
		}
	}
	if m := strings.TrimSpace(sess.Model); m != "" && !domain.IsToolOwnPick(m) {
		for _, inst := range installations {
			if inst.MachineID != sess.MachineID {
				continue
			}
			if !strings.EqualFold(domain.NormalizeToolAlias(inst.Tool), domain.NormalizeToolAlias(tool)) {
				continue
			}
			res := domain.ResolveLaunchAccount(domain.LaunchAccountInput{
				Installation: inst,
				ModelID:      m,
				Accounts:     accounts,
			})
			if res.Provider != "" {
				return res.Provider
			}
			break
		}
	}
	if prov := domain.ToolInstallationsProviderOnMachine(tool, sess.MachineID, installations, accounts); prov != "" {
		return prov
	}
	return domain.ProviderOfTool(tool)
}

func resolveFailoverTargetAccount(
	targetInst domain.Installation,
	target domain.AvailableModel,
	accounts []domain.ToolAccount,
	quotas []domain.QuotaWindow,
	activeByAccount map[int64]int,
	now time.Time,
) domain.LaunchAccountResult {
	return domain.ResolveLaunchAccount(domain.LaunchAccountInput{
		Installation:      targetInst,
		ModelID:           target.ID,
		PreferredProvider: target.Account,
		Accounts:          accounts,
		Quotas:            quotas,
		ActiveByAccount:   activeByAccount,
		Now:               now,
	})
}
