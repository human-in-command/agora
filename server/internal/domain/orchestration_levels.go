package domain

import (
	"fmt"
	"strings"
	"time"

	"agora/shared/apiv3"
)

// Cognitive tier levels: parsing, spawn choice checks and max-level approvals.

// Orchestration refusal codes aligned with the API v3 contract.
const (
	CodeHumanApprovalRequired apiv3.RefusalCode = "human_approval_required"
	CodeApprovalNotFound      apiv3.RefusalCode = "approval_not_found"
	CodeApprovalNotHuman      apiv3.RefusalCode = "approval_not_human"
	CodeApprovalNotOwner      apiv3.RefusalCode = "approval_not_owner"
	CodeApprovalWithdrawn     apiv3.RefusalCode = "approval_withdrawn"
	CodeApprovalExpired       apiv3.RefusalCode = "approval_expired"
	CodeApprovalBeforeJoining apiv3.RefusalCode = "approval_before_joining"
	CodeApprovalAlreadyUsed   apiv3.RefusalCode = "approval_already_used"
	CodeActionNotFound        apiv3.RefusalCode = "unknown_action"
	CodeActionAlreadyFinished apiv3.RefusalCode = "action_already_finished"
	CodeLiaisonCannotLaunch   apiv3.RefusalCode = "liaison_cannot_launch"
	CodeTeamThreadLaunch      apiv3.RefusalCode = "team_thread"
	CodeNotLauncher           apiv3.RefusalCode = "not_launcher"
	CodeAccountSuspended      apiv3.RefusalCode = "account_suspended"
)

var (
	// AllLevelRanks lists the five canonical cognitive tier ranks in ascending order.
	AllLevelRanks = []int{BasicRank, StandardRank, AdvancedRank, ExpertRank, MaxRank}

	// LevelRoles maps canonical arbitration ranks to their cognitive tier slugs.
	LevelRoles = map[int]string{
		BasicRank:    "basic",
		StandardRank: "standard",
		AdvancedRank: "advanced",
		ExpertRank:   "expert",
		MaxRank:      "max",
	}

	providerOfTool = map[string]string{
		"claude-code":  "anthropic",
		"gemini":       "google",
		"zcode":        "zai",
		"cursor-agent": "cursor",
		"cursor-ide":   "cursor",
		"opencode":     "opencode", // served without any account
		"pi":           "openrouter",
		"dsh":          "openrouter",
		"vibe":         "mistral",
		"grok":         "xai",
		"codex":        "openai",
	}

	toolAliases = map[string]string{
		"claude":       "claude-code",
		"claude_code":  "claude-code",
		"claudecode":   "claude-code",
		"gemini-cli":   "gemini",
		"gemini_cli":   "gemini",
		"cursor":       "cursor-agent",
		"cursor_agent": "cursor-agent",
		"codex-cli":    "codex",
		"codex_cli":    "codex",
		"open-code":    "opencode",
		"open_code":    "opencode",
	}

	levelAliases = map[string]int{
		"basic":    BasicRank,
		"10":       BasicRank,
		"standard": StandardRank,
		"20":       StandardRank,
		"advanced": AdvancedRank,
		"30":       AdvancedRank,
		"expert":   ExpertRank,
		"40":       ExpertRank,
		"max":      MaxRank,
		"50":       MaxRank,
	}

	descendingEfforts = []string{"xhigh", "high", "medium", "low"}
)

// ParseLevel converts a cognitive tier slug (basic, standard, advanced, expert,
// max, or numeric rank 10..50) into its canonical integer rank.
// Returns (0, nil) when raw is blank, or a 422 Refusal when unrecognized.
func ParseLevel(raw string) (int, *Refusal) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return 0, nil
	}
	if rank, ok := levelAliases[s]; ok {
		return rank, nil
	}
	return 0, InvalidInput(
		apiv3.CodeInvalidField,
		"Unknown launch level: expected basic, standard, advanced, expert, or max.",
		"Choose a level among basic, standard, advanced, expert, or max.",
		apiv3.FieldProblem{Name: "level", Problem: "invalid launch level"},
	)
}

// CheckLevelWithoutExplicitChoice refuses a launch or handoff that names a
// level together with an explicit model. The level only steers Odea's
// arbitration, which an explicit model bypasses: accepting both would run the
// named model while the caller believes it got the requested tier. A tool may
// come with a level: Odea then picks the model among those of that tool. A
// model that is the tool's own pick ("auto", "default") is no explicit model.
func CheckLevelWithoutExplicitChoice(level, tool, model string) *Refusal {
	if strings.TrimSpace(level) == "" {
		return nil
	}
	if !IsToolOwnPick(model) {
		return InvalidInput(
			apiv3.CodeInvalidField,
			"--level only applies when Odea picks the model: with an explicit --model, that model runs and the level is ignored.",
			"Drop --model to let Odea pick a model of that level, or drop --level to run the named model.",
			apiv3.FieldProblem{Name: "level", Problem: "not allowed with an explicit model"},
		)
	}
	return nil
}

// BecauseMaxRunes bounds the sentence an agent gives with `--because`.
const BecauseMaxRunes = 200

// OneLine folds every run of white space into one space and cuts the text to max runes.
func OneLine(text string, max int) string {
	t := strings.Join(strings.Fields(text), " ")
	if r := []rune(t); len(r) > max {
		return strings.TrimSpace(string(r[:max]))
	}
	return t
}

// CheckSpawnChoice is the pre-flight of a spawn asked by an agent (a 409, nothing starts): it
// must say the level it wants, or why it imposes a tool, a model or an effort. A human
// launching from the interface, a liaison and any session Odea opens itself are never asked.
// `--approved-by` (max level) answers the second question.
func CheckSpawnChoice(actor Actor, liaison bool, level, tool, model, effort, because string, approvedBy int64) *Refusal {
	if actor.Kind != ActorSession || liaison {
		return nil
	}
	t := strings.TrimSpace(tool)
	imposed := (t != "" && !strings.EqualFold(t, "auto")) || !IsToolOwnPick(model) || strings.TrimSpace(effort) != ""
	if imposed {
		if strings.TrimSpace(because) != "" || approvedBy > 0 {
			return nil
		}
		return Conflict(
			apiv3.CodeChoiceReasonRequired,
			"You impose a tool, a model or an effort. Did your human explicitly ask for it? If not, give only a level: Odea chooses.",
			"Run the spawn again with --because \"<one sentence, or the number of the message>\" if they asked, or drop --tool / --model / --effort and give --level <level>.",
		)
	}
	if strings.TrimSpace(level) != "" {
		return nil
	}
	return Conflict(
		apiv3.CodeLevelRequired,
		"No level given; by default it would be standard.",
		"Run the spawn again with --level <level>, standard included: that is the confirmation. Levels — "+apiv3.LevelGuide+".",
	)
}

// CheckIsolationSupported refuses a worktree isolation for a tool that cannot
// honor it: only claude-code isolates a spawned session in a worktree, the
// other tools would start on the project and write in it.
func CheckIsolationSupported(tool, isolation string) *Refusal {
	if !strings.EqualFold(strings.TrimSpace(isolation), "worktree") || ToolSupportsIsolation(tool) {
		return nil
	}
	return InvalidInput(
		apiv3.CodeInvalidField,
		fmt.Sprintf("--isolation worktree is only supported by claude-code; %s would start on the project and write in it.", strings.TrimSpace(tool)),
		"Add --tool claude-code to keep the worktree, or drop --isolation.",
		apiv3.FieldProblem{Name: "isolation", Problem: "not supported by the tool"},
	)
}

// MaxLevelApprovalWindow bounds how old the human message approving a max
// launch may be: an old remark cannot be replayed as a fresh approval.
const MaxLevelApprovalWindow = 24 * time.Hour

// LaunchApproval is the human message an agent cites (--approved-by) to
// launch the max tier, with the facts the approval check needs. Found is
// false when the message does not exist or is outside the launcher's scope.
type LaunchApproval struct {
	MessageID     int64
	ThreadID      int64
	Found         bool
	Kind          string
	AuthorIsHuman bool
	// AuthoredBySession is true when a session wrote the message: a human
	// author never writes through a session.
	AuthoredBySession     bool
	AuthorUserID          int64
	CreatedAt             time.Time
	Deleted               bool
	Withdrawn             bool
	LauncherIsParticipant bool
	// LauncherJoinedBefore is true when the launcher was already a
	// participant of the thread when the human wrote: the message was
	// addressed to it, not found afterwards.
	LauncherJoinedBefore bool
	// AlreadyUsed is true when the message already approved a launch or a
	// handoff: one message approves one max launch.
	AlreadyUsed bool
}

// RequiresMaxLevelApproval reports whether a launch at these ranks needs an
// explicit human approval: the max tier is never chosen on an agent's own
// initiative. Human operators and platform admins launch it directly.
func RequiresMaxLevelApproval(actor Actor, ranks ...int) bool {
	if actor.Kind == ActorOperator || actor.CanAdmin() {
		return false
	}
	for _, r := range ranks {
		if r == MaxRank {
			return true
		}
	}
	return false
}

// CheckLevelPermission is the pre-flight guardrail on the max tier (rank 50)
// for an actor that is not a human operator: without a cited approval it
// returns 409 human_approval_required; with one, it delegates to
// CheckMaxLevelApproval. Other ranks always pass.
func CheckLevelPermission(actor Actor, rank int, approval *LaunchApproval, now time.Time) *Refusal {
	if !RequiresMaxLevelApproval(actor, rank) {
		return nil
	}
	if approval == nil {
		return PreFlightRequired(
			CodeHumanApprovalRequired,
			"The 'max' level is reserved for an explicit request from the human: Odea never picks it on an agent's initiative.",
			"Launch again with --approved-by <id of the message where the human asks for max>, or choose another level (basic, standard, advanced, or expert).",
		)
	}
	return CheckMaxLevelApproval(actor, *approval, now)
}

// CheckMaxLevelApproval validates the human message an agent cites to launch
// the max tier: authored by a human who owns the launching session, in a
// thread where the launcher participated before the message was written,
// neither a system line nor written through a session, neither deleted nor
// withdrawn, younger than MaxLevelApprovalWindow, and not spent yet. A message
// outside the launcher's scope answers 404 so its existence is not leaked.
func CheckMaxLevelApproval(actor Actor, a LaunchApproval, now time.Time) *Refusal {
	if !a.Found || !a.LauncherIsParticipant {
		return NotFound(
			CodeApprovalNotFound,
			fmt.Sprintf("Approval message %d was not found in a thread you participate in.", a.MessageID),
			"Cite the id of the human's message in one of your threads (odea read <thread>).",
		)
	}
	if !a.AuthorIsHuman || a.AuthoredBySession || a.Kind == MessageKindSystem {
		return Forbidden(
			CodeApprovalNotHuman,
			fmt.Sprintf("Message %d was written by an agent: only the human can approve the 'max' level.", a.MessageID),
			"Cite the message where the human asks for max, or ask the human (odea ask).",
		)
	}
	if a.AuthorUserID <= 0 || a.AuthorUserID != actor.UserID {
		return Forbidden(
			CodeApprovalNotOwner,
			fmt.Sprintf("Message %d was written by a human who does not own your session.", a.MessageID),
			"Cite a message from your own human, or ask them (odea ask).",
		)
	}
	if a.Deleted || a.Withdrawn {
		return Conflict(
			CodeApprovalWithdrawn,
			fmt.Sprintf("Message %d was deleted or withdrawn: it no longer approves anything.", a.MessageID),
			"Ask the human again (odea ask) and cite their new message.",
		)
	}
	if !a.LauncherJoinedBefore {
		return Conflict(
			CodeApprovalBeforeJoining,
			fmt.Sprintf("Message %d was written before you joined its thread: it was not addressed to you.", a.MessageID),
			"Ask the human in a thread you are in (odea ask) and cite their new message.",
		)
	}
	if now.Sub(a.CreatedAt) > MaxLevelApprovalWindow {
		return Conflict(
			CodeApprovalExpired,
			fmt.Sprintf("Message %d is older than %s: the approval has expired.", a.MessageID, MaxLevelApprovalWindow),
			"Ask the human again (odea ask) and cite their new message.",
		)
	}
	if a.AlreadyUsed {
		return ApprovalAlreadyUsed(a.MessageID)
	}
	return nil
}

// ApprovalAlreadyUsed is the refusal for an approval message already spent
// on a max launch or handoff.
func ApprovalAlreadyUsed(messageID int64) *Refusal {
	return Conflict(
		CodeApprovalAlreadyUsed,
		fmt.Sprintf("Message %d already approved a max launch: one approval serves once.", messageID),
		"Ask the human again (odea ask) and cite their new message.",
	)
}
