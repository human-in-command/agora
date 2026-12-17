package domain

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"agora/shared/apiv3"
)

// Deck, block and gateway validation rules.

// NormalizeBlockType maps wire block type aliases to canonical schema values.
func NormalizeBlockType(raw string) (string, *Refusal) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "text", "texte":
		return "text", nil
	case "attachment", "piece":
		return "attachment", nil
	case "section":
		return "section", nil
	default:
		return "", InvalidInput(
			apiv3.CodeInvalidField,
			"Unsupported block type.",
			"Use one of: text, attachment, or section.",
			apiv3.FieldProblem{Name: "type", Problem: "must be text, attachment, or section"},
		)
	}
}

// NormalizeAudience validates and normalizes deck/document audience values.
func NormalizeAudience(raw string) (string, *Refusal) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "human":
		return "human", nil
	case "agents", "agent":
		return "agents", nil
	default:
		return "", InvalidInput(
			apiv3.CodeInvalidField,
			"Unsupported audience value.",
			"Use 'human' or 'agents'.",
			apiv3.FieldProblem{Name: "audience", Problem: "must be human or agents"},
		)
	}
}

// DeckRoundSummary describes one review round in a deck's lifecycle.
type DeckRoundSummary struct {
	N          int
	ReadyAt    *time.Time
	ReviewedAt *time.Time
}

// DeckHiddenAsDraft reports whether a deck is a first draft its readers have never
// received: only such a deck is left out of their lists. A deck back in "draft" for a
// later round (its author revising it after a review) was delivered before: it stays
// listed where the reader left it, and its new round shows once marked ready (#130).
func DeckHiddenAsDraft(state string, round int) bool {
	return state == "draft" && round <= 1
}

// GlobalRemarkInRound reports whether a remark on the whole deck, written in round
// `remarkRound`, shows when reading round `target`: the remarks of that round, and the
// still open ones of earlier rounds, which concern the whole deck until resolved. Global
// remarks once recorded in round 1 by mistake come back this way, without a data
// migration (#134).
func GlobalRemarkInRound(remarkRound int, resolved bool, target int) bool {
	if remarkRound <= 0 {
		remarkRound = 1
	}
	if target <= 0 {
		target = 1
	}
	if remarkRound == target {
		return true
	}
	return remarkRound < target && !resolved
}

// ReviewOfRound returns the deck's last review date as the review of a round delivered
// at `readyAt`, or nil when that review is older than the delivery: it closed an earlier
// round, not this one (#136).
func ReviewOfRound(readyAt, reviewedAt *time.Time) *time.Time {
	if reviewedAt == nil {
		return nil
	}
	if readyAt != nil && reviewedAt.Before(*readyAt) {
		return nil
	}
	return reviewedAt
}

// DeckRoundForHuman returns the round a human reads when asking for `requested` (0: the
// current one) in a deck at `round` in `state`. While a later round is still a draft, the
// human reads the last delivered round (round-1), and a request for the draft round falls
// back to it; otherwise the request stands (#138).
func DeckRoundForHuman(state string, round, requested int) int {
	if state != "draft" || round <= 1 {
		return requested
	}
	if requested <= 0 || requested >= round {
		return round - 1
	}
	return requested
}

// NormalizeDeckState validates and normalizes the initial deck lifecycle state.
// Empty defaults to "ready" for backward compatibility; agent-audience decks
// are always created in the "ready" state.
func NormalizeDeckState(raw, audience string) (string, *Refusal) {
	st := strings.ToLower(strings.TrimSpace(raw))
	if st == "" {
		st = "ready"
	}
	if st != "draft" && st != "ready" {
		return "", InvalidInput(
			apiv3.CodeInvalidField,
			"Unsupported deck state.",
			"Use 'draft' or 'ready'.",
			apiv3.FieldProblem{Name: "state", Problem: "must be draft or ready"},
		)
	}
	if audience == "agents" {
		st = "ready"
	}
	return st, nil
}

// ValidateDeckChoices enforces the canonical choice format (2..4 distinct entries,
// valid snake_case keys, 1..40 character labels, no reserved "to_review" key).
// An empty slice returns nil: no decision is asked.
func ValidateDeckChoices(raw []DeckChoice) ([]DeckChoice, *Refusal) {
	if len(raw) == 0 {
		return nil, nil
	}
	if len(raw) < 2 || len(raw) > 4 {
		return nil, InvalidInput(
			apiv3.CodeInvalidChoices,
			"A panel offers between 2 and 4 choices.",
			"Provide between 2 and 4 distinct choices, or none to ask no decision.",
			apiv3.FieldProblem{Name: "choices", Problem: "must contain between 2 and 4 entries"},
		)
	}
	seen := make(map[string]struct{}, len(raw))
	out := make([]DeckChoice, 0, len(raw))
	for i, c := range raw {
		label := strings.TrimSpace(c.Label)
		labelLen := utf8.RuneCountInString(label)
		if labelLen < 1 || labelLen > 40 {
			return nil, InvalidInput(
				apiv3.CodeInvalidChoices,
				fmt.Sprintf("Choice #%d label must be between 1 and 40 characters.", i+1),
				"Provide a concise non-empty label of at most 40 characters for every choice.",
				apiv3.FieldProblem{Name: "choices", Problem: "each label must be 1..40 characters"},
			)
		}
		key := NormalizeDeckChoiceKey(c.Key)
		if key == "" {
			key = NormalizeDeckChoiceKey(slugifyChoiceKey(label))
		}
		if !choiceKeyPattern.MatchString(key) {
			return nil, InvalidInput(
				apiv3.CodeInvalidChoices,
				fmt.Sprintf("Choice key %q is invalid.", key),
				"Choice keys must match ^[a-z0-9_]{1,40}$.",
				apiv3.FieldProblem{Name: "choices", Problem: "invalid choice key format"},
			)
		}
		if key == "to_review" {
			return nil, InvalidInput(
				apiv3.CodeInvalidChoices,
				"Choice key 'to_review' is reserved for undecided blocks.",
				"Choose a different key name for this option.",
				apiv3.FieldProblem{Name: "choices", Problem: "'to_review' is reserved"},
			)
		}
		if _, dup := seen[key]; dup {
			return nil, InvalidInput(
				apiv3.CodeInvalidChoices,
				fmt.Sprintf("Duplicate choice key %q.", key),
				"Ensure every choice has a unique key.",
				apiv3.FieldProblem{Name: "choices", Problem: "duplicate choice key"},
			)
		}
		seen[key] = struct{}{}
		out = append(out, DeckChoice{
			Key:    key,
			Label:  label,
			Resume: c.Resume,
		})
	}
	return out, nil
}

// IsBlockDecided reports whether a block status represents a recorded verdict
// (anything other than empty, "to_review", or legacy "a_voir").
func IsBlockDecided(status *string) bool {
	if status == nil {
		return false
	}
	st := strings.ToLower(strings.TrimSpace(*status))
	return st != "" && st != "to_review" && st != "a_voir"
}

// ValidateGatewayName checks gateway display name bounds.
func ValidateGatewayName(raw string) (string, *Refusal) {
	name := strings.Join(strings.Fields(strings.TrimSpace(raw)), " ")
	if len(name) < GatewayNameMinLen || len(name) > GatewayNameMaxLen {
		return "", InvalidInput(
			apiv3.CodeInvalidField,
			"Gateway guest name must be between 2 and 40 characters.",
			"Provide a guest name between 2 and 40 characters.",
			apiv3.FieldProblem{Name: "name", Problem: "must be between 2 and 40 characters"},
		)
	}
	return name, nil
}

// NormalizeGatewayCode strips whitespace and dashes and uppercases an activation code.
func NormalizeGatewayCode(raw string) string {
	cleaned := strings.ReplaceAll(strings.TrimSpace(raw), "-", "")
	cleaned = strings.ReplaceAll(cleaned, " ", "")
	return strings.ToUpper(cleaned)
}

// ValidateGatewayPermissions validates and normalizes a gateway permission mode.
// Empty defaults to read_write for backward compatibility.
func ValidateGatewayPermissions(raw string) (string, *Refusal) {
	mode := strings.ToLower(strings.TrimSpace(raw))
	if mode == "" {
		return GatewayPermissionReadWrite, nil
	}
	switch mode {
	case GatewayPermissionReadWrite, GatewayPermissionReadOnly, GatewayPermissionWriteOnly, GatewayPermissionReadAsk:
		return mode, nil
	default:
		return "", InvalidInput(
			apiv3.CodeInvalidField,
			"Unsupported gateway permissions mode.",
			"Use one of: read_write, read_only, write_only, or read_ask.",
			apiv3.FieldProblem{Name: "permissions", Problem: "must be read_write, read_only, write_only, or read_ask"},
		)
	}
}

// Gateway proposal action values persisted in gateway_proposals.action.
const (
	GatewayProposalActionCreate = "create"
	GatewayProposalActionRearm  = "rearm"
	GatewayProposalActionExtend = "extend"
	GatewayProposalActionRevoke = "revoke"
)

// GatewayProposal is a guest gateway requested by an agent session that waits
// for an operator decision. It carries no code and opens no access.
type GatewayProposal struct {
	ID               int64
	ThreadID         int64
	Action           string // create, rearm, extend, revoke
	TargetGatewayID  *int64
	Name             string
	DurationHours    int
	IncludeHistory   bool
	Permissions      string
	RequesterAgentID *int64
	RequesterSession *int64
	RequesterHandle  string
	State            string // pending, approved, rejected
	Reason           string
	GatewayID        *int64
	CreatedAt        time.Time
	DecidedAt        *time.Time
}

// NormalizedAction returns "create" when Action is empty or unrecognized.
func (p GatewayProposal) NormalizedAction() string {
	switch p.Action {
	case GatewayProposalActionRearm, GatewayProposalActionExtend, GatewayProposalActionRevoke:
		return p.Action
	default:
		return GatewayProposalActionCreate
	}
}
