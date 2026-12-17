package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

// ConnectorConfigView holds the durable configuration returned by GET /api/v3/connector/config.
type ConnectorConfigView struct {
	Machine       string
	Account       string
	Version       string
	Tools         map[string]string
	Roots         map[string]string
	ToolAccounts  map[string]string
	Repositories  map[string]string
	TrustedRoots  map[string]string
	Folders       []string
	Installations []domain.Installation
}

// GetConnectorConfig reads real inventory choices, folders, and installations from PostgreSQL.
func (s *OrchestrationService) GetConnectorConfig(ctx context.Context, actor domain.Actor) (ConnectorConfigView, error) {
	if actor.Kind != domain.ActorMachine || actor.MachineID <= 0 {
		return ConnectorConfigView{}, domain.Forbidden(
			apiv3.CodeConnectorOnly,
			"Only enrolled machine connectors may read connector configuration.",
			"Authenticate with a machine X-Agora-Token.",
		)
	}
	choices, err := s.repo.ListInventoryChoicesByMachine(ctx, actor.MachineID)
	if err != nil {
		return ConnectorConfigView{}, err
	}
	folders, err := s.repo.ListMachineFolders(ctx, actor.MachineID, 100)
	if err != nil {
		return ConnectorConfigView{}, err
	}
	installations, err := s.repo.ListInstallationsByMachine(ctx, actor.MachineID)
	if err != nil {
		return ConnectorConfigView{}, err
	}

	view := ConnectorConfigView{
		Machine:       actor.MachineName,
		Account:       actor.UserLogin,
		Tools:         map[string]string{},
		Roots:         map[string]string{},
		ToolAccounts:  map[string]string{},
		Repositories:  map[string]string{},
		TrustedRoots:  map[string]string{},
		Folders:       folders,
		Installations: installations,
	}

	for _, c := range domain.AlignChoiceSpellings(choices) {
		state := normalizeChoiceState(c.State)
		kind := normalizeChoiceKind(c.Kind)
		switch kind {
		case "tool":
			view.Tools[c.Key] = state
		case "root":
			view.Roots[c.Key] = state
		case "tool_account":
			view.ToolAccounts[c.Key] = state
		case "repository":
			view.Repositories[c.Key] = state
		case "trusted_root":
			view.TrustedRoots[c.Key] = state
		}
	}
	view.Folders = mergeConfirmedRepositoryFolders(folders, choices)
	view.Version = connectorConfigVersion(choices)
	return view, nil
}

// connectorConfigVersion identifies the choices of one machine. It depends on
// their content alone, so it survives a server restart and a choice written
// again unchanged; GET /api/v3/connector/config and GET
// /api/v3/connector/actions must both serve it, or a connector would reread
// its configuration at every poll.
func connectorConfigVersion(choices []domain.InventoryChoice) string {
	lines := make([]string, 0, len(choices))
	for _, c := range domain.AlignChoiceSpellings(choices) {
		lines = append(lines, normalizeChoiceKind(c.Kind)+"|"+c.Key+"|"+normalizeChoiceState(c.State))
	}
	sort.Strings(lines)
	sum := sha256.Sum256([]byte(strings.Join(lines, "\n")))
	return hex.EncodeToString(sum[:8])
}

// GetConnectorFolders returns recent working directories observed on the machine
// together with confirmed repository paths from inventory choices.
func (s *OrchestrationService) GetConnectorFolders(ctx context.Context, actor domain.Actor) ([]string, error) {
	if actor.Kind != domain.ActorMachine || actor.MachineID <= 0 {
		return nil, domain.Forbidden(
			apiv3.CodeConnectorOnly,
			"Only enrolled machine connectors may list machine folders.",
			"Authenticate with a machine X-Agora-Token.",
		)
	}
	folders, err := s.repo.ListMachineFolders(ctx, actor.MachineID, 100)
	if err != nil {
		return nil, err
	}
	choices, err := s.repo.ListInventoryChoicesByMachine(ctx, actor.MachineID)
	if err != nil {
		return nil, err
	}
	return mergeConfirmedRepositoryFolders(folders, choices), nil
}

func mergeConfirmedRepositoryFolders(sessionFolders []string, choices []domain.InventoryChoice) []string {
	out := make([]string, 0, len(sessionFolders)+len(choices))
	seen := make(map[string]struct{}, len(sessionFolders)+len(choices))
	for _, f := range sessionFolders {
		clean := domain.RepoPathKey(f)
		if clean == "" {
			continue
		}
		if _, dup := seen[clean]; dup {
			continue
		}
		seen[clean] = struct{}{}
		out = append(out, f)
	}
	for _, c := range choices {
		if normalizeChoiceKind(c.Kind) != "repository" || normalizeChoiceState(c.State) != "confirmed" {
			continue
		}
		clean := domain.RepoPathKey(c.Key)
		if clean == "" {
			continue
		}
		if _, dup := seen[clean]; dup {
			continue
		}
		seen[clean] = struct{}{}
		out = append(out, strings.TrimSpace(c.Key))
	}
	return out
}

// ConnectorChoicesInput holds installer choices pushed via PUT /api/v3/connector/choices.
type ConnectorChoicesInput struct {
	Tools        map[string]string
	Roots        map[string]string
	ToolAccounts map[string]string
	Repositories map[string]string
	TrustedRoots map[string]string
}

// PutConnectorChoices persists machine inventory choices into inventory_choices.
func (s *OrchestrationService) PutConnectorChoices(ctx context.Context, actor domain.Actor, in ConnectorChoicesInput) (ConnectorConfigView, error) {
	if actor.Kind != domain.ActorMachine || actor.MachineID <= 0 {
		return ConnectorConfigView{}, domain.Forbidden(
			apiv3.CodeConnectorOnly,
			"Only enrolled machine connectors may update machine choices.",
			"Authenticate with a machine X-Agora-Token.",
		)
	}
	now := s.clock.Now().UTC()
	decidedBy := actor.MachineName
	if decidedBy == "" {
		decidedBy = "connector"
	}
	rows, err := buildConnectorChoiceRows(actor.MachineID, in, now, decidedBy)
	if err != nil {
		return ConnectorConfigView{}, err
	}
	if err := s.persistConnectorChoices(ctx, rows); err != nil {
		return ConnectorConfigView{}, err
	}
	s.NotifyMachineConfigChanged(ctx, actor.MachineID)
	return s.GetConnectorConfig(ctx, actor)
}

func buildConnectorChoiceRows(machineID int64, in ConnectorChoicesInput, now time.Time, decidedBy string) ([]domain.InventoryChoice, error) {
	groups := []struct {
		kind string
		data map[string]string
	}{
		{kind: "tool", data: in.Tools},
		{kind: "root", data: in.Roots},
		{kind: "tool_account", data: in.ToolAccounts},
		{kind: "repository", data: in.Repositories},
		{kind: "trusted_root", data: in.TrustedRoots},
	}
	var rows []domain.InventoryChoice
	for _, g := range groups {
		for k, st := range g.data {
			row, err := connectorChoiceRow(machineID, g.kind, k, st, now, decidedBy)
			if err != nil {
				return nil, err
			}
			rows = append(rows, row)
		}
	}
	return rows, nil
}

func connectorChoiceRow(machineID int64, kind, k, st string, now time.Time, decidedBy string) (domain.InventoryChoice, error) {
	key := strings.TrimSpace(k)
	state := strings.ToLower(strings.TrimSpace(st))
	if key == "" || len(key) > 1024 {
		return domain.InventoryChoice{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Choice key must be between 1 and 1024 characters.",
			"Provide valid non-empty keys.",
			apiv3.FieldProblem{Name: kind, Problem: "invalid key"},
		)
	}
	if kind == "repository" || kind == "root" || kind == "trusted_root" {
		canon := domain.CanonicalRepoPathKey(key)
		if canon == "" {
			return domain.InventoryChoice{}, domain.InvalidInput(
				apiv3.CodeInvalidField,
				fmt.Sprintf("Invalid path key %q for %s.", k, kind),
				"Provide an absolute non-root path without relative segments.",
				apiv3.FieldProblem{Name: kind, Problem: "must be an absolute canonical path"},
			)
		}
		key = canon
	}
	if state != "confirmed" && state != "excluded" {
		return domain.InventoryChoice{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("Invalid choice state %q for %s.", st, kind),
			"Use 'confirmed' or 'excluded'.",
			apiv3.FieldProblem{Name: kind, Problem: "state must be confirmed or excluded"},
		)
	}
	return domain.InventoryChoice{
		MachineID: machineID,
		Kind:      kind,
		Key:       key,
		State:     state,
		DecidedAt: now,
		DecidedBy: decidedBy,
	}, nil
}

func (s *OrchestrationService) persistConnectorChoices(ctx context.Context, rows []domain.InventoryChoice) error {
	return s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		for _, c := range rows {
			if _, err := s.repo.UpsertInventoryChoice(txCtx, c); err != nil {
				return err
			}
		}
		return nil
	})
}

// NotifyMachineConfigChanged wakes the waiting connector of a machine after a
// write to its inventory choices. Every writer of inventory_choices calls it,
// once the write is committed.
func (s *OrchestrationService) NotifyMachineConfigChanged(ctx context.Context, machineID int64) {
	s.publishMachineWake(ctx, machineID, "config.updated", map[string]any{
		"machine_id": machineID,
	})
}

// RepositoryEndCheckInput holds the payload for POST /api/v3/sessions/{session_id}/repository-end-check.
type RepositoryEndCheckInput struct {
	MergedOnMain  bool
	MainBranch    string
	CommitsCount  int
	CommandAccess bool
}

// RepositoryEndCheckResult holds the response for POST /api/v3/sessions/{session_id}/repository-end-check.
type RepositoryEndCheckResult struct {
	Ask            bool
	Reason         string
	Question       string
	RepositoryID   int64
	DisplayName    string
	CurrentVersion int
	Describe       string
	Edit           string
	Verify         string
}

// RepositoryEndCheck performs the at-most-once end-of-session repository sheet check.
// The question is only asked for a non-liaison session that merged work onto the main
// branch of an active, tracked repository whose sheet the session has not already touched.
func (s *OrchestrationService) RepositoryEndCheck(
	ctx context.Context,
	actor domain.Actor,
	sessionID int64,
	in RepositoryEndCheckInput,
) (RepositoryEndCheckResult, error) {
	if !actor.IsAuthenticated() || actor.Kind == domain.ActorGateway {
		return RepositoryEndCheckResult{}, domain.Forbidden(
			apiv3.CodeAccessDenied,
			"Authentication is required for repository end checks.",
			"Authenticate with a machine or session credential.",
		)
	}
	info, err := s.repo.GetSessionRepositoryInfo(ctx, sessionID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return RepositoryEndCheckResult{}, domain.NotFound(
				apiv3.CodeUnknownSession,
				fmt.Sprintf("Session %d was not found.", sessionID),
				"Verify the session identifier.",
			)
		}
		return RepositoryEndCheckResult{}, err
	}
	if !actor.CanAdmin() && info.MachineID != actor.MachineID && info.OwnerUserID != actor.UserID {
		return RepositoryEndCheckResult{}, domain.Forbidden(
			apiv3.CodeForeignSession,
			"You cannot check a session belonging to another machine.",
			"Target a session owned by your machine.",
		)
	}
	if info.EndPromptAt != nil {
		return RepositoryEndCheckResult{Reason: "already_asked"}, nil
	}
	end, err := s.repo.GetRepositoryEndContext(ctx, sessionID, endCheckAuthorLabel(actor))
	if err != nil {
		return RepositoryEndCheckResult{}, err
	}
	dec := domain.EndOfSessionDecide(domain.EndOfSessionInput{
		IsLiaison:               end.IsLiaison,
		MergedOnMain:            in.MergedOnMain,
		AlreadyAsked:            false,
		AlreadyUpdatedInSession: end.Touched,
		Repo:                    end.Repo,
		MainBranch:              in.MainBranch,
		CommandAccess:           in.CommandAccess,
	})
	if !dec.Ask {
		return RepositoryEndCheckResult{Reason: dec.Reason}, nil
	}
	marked, err := s.repo.MarkSessionEndPrompted(ctx, sessionID, s.clock.Now().UTC())
	if err != nil {
		return RepositoryEndCheckResult{}, err
	}
	if !marked {
		return RepositoryEndCheckResult{Reason: "already_asked"}, nil
	}
	return RepositoryEndCheckResult{
		Ask:            true,
		Question:       dec.Question,
		RepositoryID:   dec.RepositoryID,
		DisplayName:    dec.DisplayName,
		CurrentVersion: dec.CurrentVersion,
		Describe:       dec.Describe,
		Edit:           dec.Edit,
		Verify:         dec.Verify,
	}, nil
}

// endCheckAuthorLabel returns the label under which an actor's sheet verifications are recorded.
func endCheckAuthorLabel(actor domain.Actor) string {
	return actorAuthorLabel(actor)
}
