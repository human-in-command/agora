package app

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

// The owner's data marks (domain/data_marks.go) applied to launches and handoffs. A read
// failure is an error, never an absence of mark.

// launchProjectMarks returns the marks of the project a launch is for. A repository given
// by its name alone is also looked up by the folders the machine declares for it; when
// they disagree, a client project wins.
func (s *OrchestrationService) launchProjectMarks(ctx context.Context, ownerUserID, machineID int64, repo, cwd string, installations []domain.Installation) (domain.ProjectMarks, error) {
	if ownerUserID <= 0 || (strings.TrimSpace(repo) == "" && strings.TrimSpace(cwd) == "") {
		return domain.ProjectMarks{NoProject: true}, nil
	}
	index, err := s.repo.LoadMarkedProjects(ctx, ownerUserID)
	if err != nil || index == nil {
		return domain.ProjectMarks{NoProject: true}, err
	}
	folders := []string{cwd}
	if strings.TrimSpace(cwd) == "" {
		folders = append(domain.DeclaredRepositoryPaths(installations, repo), "")
	}
	found := domain.ProjectMarks{NoProject: true}
	for _, folder := range folders {
		marks := projectMarksOf(index, domain.SessionProjectInput{CWD: folder, AgentRepo: repo, MachineID: machineID})
		if marks.ClientZDR {
			return marks, nil
		}
		if found.NoProject {
			found = marks
		}
	}
	return found, nil
}

// sessionProjectMarks returns the marks of the project a session works in.
func sessionProjectMarks(ctx context.Context, repository ports.ProjectMarksRepository, ownerUserID, sessionID int64) (domain.ProjectMarks, error) {
	index, err := repository.LoadMarkedProjects(ctx, ownerUserID)
	if err != nil || index == nil {
		return domain.ProjectMarks{NoProject: true}, err
	}
	in, err := repository.LoadSessionProjectInput(ctx, sessionID)
	if err != nil {
		return domain.ProjectMarks{}, fmt.Errorf("find the project of session %d: %w", sessionID, err)
	}
	return projectMarksOf(index, in), nil
}

func (s *OrchestrationService) sessionProjectMarks(ctx context.Context, sess domain.SessionDetail) (domain.ProjectMarks, error) {
	if sess.OwnerUserID <= 0 {
		return domain.ProjectMarks{NoProject: true}, nil
	}
	return sessionProjectMarks(ctx, s.repo, sess.OwnerUserID, sess.ID)
}

func projectMarksOf(index *domain.ProjectIndex, in domain.SessionProjectInput) domain.ProjectMarks {
	project, ok := index.Resolve(in)
	if !ok {
		return domain.ProjectMarks{NoProject: true}
	}
	return project.Marks()
}

// clientPick asks for a model on a client project. ToolNamed says the tool was named, so
// that a subscription reserved for manual use counts, and so does one out of credit.
type clientPick struct {
	OwnerUserID   int64
	Rank          int
	Installations []domain.Installation
	Kind          string
	Project       domain.ProjectMarks
	ToolNamed     bool
	// Exclude lists the (account, model) attempts already tried by a retry chain (#1007).
	Exclude []domain.TriedAttempt
}

// pickForClient picks the model serving a level among those a client project accepts; it
// refuses when there is none, or no credit left.
func (s *OrchestrationService) pickForClient(ctx context.Context, p clientPick) (*domain.ArbitrationChoice, error) {
	var board *arbitrationBoard
	var err error
	if len(p.Exclude) > 0 {
		board, err = s.boardExcludingTried(ctx, p.OwnerUserID, p.Installations, p.Exclude)
	} else {
		board, err = s.loadArbitrationBoard(ctx, p.OwnerUserID, p.Installations, false)
	}
	if err != nil {
		return nil, err
	}
	if err != nil {
		return nil, err
	}
	usable := domain.WithoutSuspendedInstallations(p.Installations, board.toolAccounts)
	usable = domain.InstallationsForProject(usable, board.toolAccounts, p.Project)
	board.models = domain.ModelsOffered(board.models, usable, board.toolAccounts, p.Project, true)
	board.arb = board.arb.ForProject(p.Project, board.toolAccounts)
	if p.ToolNamed {
		board.arb = board.arb.ToolNamed()
	}
	choice, reason := board.pick(p.Rank)
	if choice == nil {
		return nil, domain.NoModelForProject(p.Project, domain.LevelRoles[p.Rank])
	}
	if choice.Unavailable != "" {
		choice.Unavailable = "no ZDR model of this level is available"
	}
	if m := choice.Model; !p.ToolNamed {
		if w := domain.CreditExhausted(board.quotasByProv[m.Account], domain.ScopesForModel(m.Tool, m.ID, m.Account), board.now); w != nil {
			return nil, domain.NoCreditForProject(p.Project, m.Account, *w)
		}
	}
	s.recordArbitration(ctx, p.OwnerUserID, p.Rank, choice, reason, true, p.Kind)
	return choice, nil
}

func installationsOfTool(insts []domain.Installation, tool string) []domain.Installation {
	norm := domain.NormalizeToolAlias(strings.TrimSpace(tool))
	var out []domain.Installation
	for _, inst := range insts {
		if strings.EqualFold(domain.NormalizeToolAlias(inst.Tool), norm) {
			out = append(out, inst)
		}
	}
	return out
}

// handoffProject is what the marks of a session's project change to its handoff.
type handoffProject struct {
	marks    domain.ProjectMarks
	accounts []domain.ToolAccount
	machine  []domain.Installation
}

func (s *OrchestrationService) loadHandoffProject(ctx context.Context, sess domain.SessionDetail) (handoffProject, error) {
	marks, err := s.sessionProjectMarks(ctx, sess)
	if err != nil || (!marks.ClientZDR && !marks.NoSupervised) {
		return handoffProject{marks: marks}, err
	}
	p := handoffProject{marks: marks}
	if p.accounts, err = s.repo.ListToolAccountsByOwner(ctx, sess.OwnerUserID); err != nil {
		return handoffProject{}, fmt.Errorf("list tool accounts for owner %d: %w", sess.OwnerUserID, err)
	}
	if p.machine, err = s.repo.ListInstallationsByMachine(ctx, sess.MachineID); err != nil {
		return handoffProject{}, fmt.Errorf("list installations for machine %d: %w", sess.MachineID, err)
	}
	return p, nil
}

func (p handoffProject) check(tool, model string) error {
	if ref := domain.CheckProjectTool(p.marks, tool, p.machine, p.accounts); ref != nil {
		return ref
	}
	if ref := domain.CheckProjectModel(p.marks, tool, model, p.machine, p.accounts); ref != nil {
		return ref
	}
	return nil
}

func asRefusal(err error) *domain.Refusal {
	var ref *domain.Refusal
	if errors.As(err, &ref) {
		return ref
	}
	return nil
}
