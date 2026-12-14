package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/shared/apiv3"
)

const networkColorPaletteSize = 14

// PinThreadResult describes the state after pinning a thread.
type PinThreadResult struct {
	ThreadID int64
	Pinned   bool
	Already  bool
	Kind     string
	Since    time.Time
}

// SetThreadPinMarkResult describes the state after setting a thread pin mark.
type SetThreadPinMarkResult struct {
	ThreadID int64
	Pinned   bool
	Kind     string
	Note     *string
	Since    time.Time
}

// SetThreadAccessResult describes the outcome of updating a thread's access mode.
type SetThreadAccessResult struct {
	ID      int64
	Access  string
	Changed bool
}

// SetNetworkColorResult describes the persisted repository network color.
type SetNetworkColorResult struct {
	Repo  string
	Slot  *int
	Color *string
}

func isValidHexColor(s string) bool {
	if len(s) != 7 || s[0] != '#' {
		return false
	}
	for i := 1; i < 7; i++ {
		c := s[i]
		isDigit := c >= '0' && c <= '9'
		isLower := c >= 'a' && c <= 'f'
		isUpper := c >= 'A' && c <= 'F'
		if !isDigit && !isLower && !isUpper {
			return false
		}
	}
	return true
}

func normalizePinMarkKind(raw string) (string, error) {
	switch strings.TrimSpace(strings.ToLower(raw)) {
	case "", "epingle", "pin":
		return "pin", nil
	case "attente", "waiting":
		return "waiting", nil
	case "fond", "background":
		return "background", nil
	default:
		return "", domain.InvalidInput(apiv3.CodeInvalidField, "Mark kind must be 'pin', 'waiting', or 'background'.", "Provide a valid kind.")
	}
}

func validatePinMarkNote(kind string, rawNote *string) (*string, error) {
	if rawNote == nil {
		return nil, nil
	}
	n := strings.Join(strings.Fields(*rawNote), " ")
	if n == "" {
		return nil, nil
	}
	if kind != "waiting" {
		return nil, domain.InvalidInput(apiv3.CodeInvalidField, "note is only allowed when kind is 'waiting'.", "Omit note for pin/background marks.")
	}
	if utf8.RuneCountInString(n) > 120 {
		return nil, domain.InvalidInput(apiv3.CodeInvalidField, "note exceeds 120 characters.", "Shorten the note.")
	}
	return &n, nil
}

// PinThread pins a visible thread for the authenticated UI operator.
func (s *UIService) PinThread(ctx context.Context, actor domain.Actor, threadID int64) (PinThreadResult, error) {
	userID, _, err := requireUIActor(actor)
	if err != nil {
		return PinThreadResult{}, err
	}
	now := s.clock.Now().UTC()
	already, err := s.repo.PinThread(ctx, userID, threadID, now)
	if err != nil {
		return PinThreadResult{}, err
	}
	return PinThreadResult{ThreadID: threadID, Pinned: true, Already: already, Kind: "pin", Since: now}, nil
}

// SetThreadPinMark sets or updates the operator's pin/waiting/background mark on a thread.
func (s *UIService) SetThreadPinMark(ctx context.Context, actor domain.Actor, threadID int64, rawKind string, rawNote *string) (SetThreadPinMarkResult, error) {
	userID, _, err := requireUIActor(actor)
	if err != nil {
		return SetThreadPinMarkResult{}, err
	}
	kind, err := normalizePinMarkKind(rawKind)
	if err != nil {
		return SetThreadPinMarkResult{}, err
	}
	notePtr, err := validatePinMarkNote(kind, rawNote)
	if err != nil {
		return SetThreadPinMarkResult{}, err
	}
	now := s.clock.Now().UTC()
	pinnedAt, err := s.repo.SetThreadPinMark(ctx, userID, threadID, kind, notePtr, now)
	if err != nil {
		return SetThreadPinMarkResult{}, err
	}
	return SetThreadPinMarkResult{ThreadID: threadID, Pinned: kind == "pin", Kind: kind, Note: notePtr, Since: pinnedAt.UTC()}, nil
}

// UnpinThread removes any pin/mark for the operator on a thread.
func (s *UIService) UnpinThread(ctx context.Context, actor domain.Actor, threadID int64) error {
	userID, _, err := requireUIActor(actor)
	if err != nil {
		return err
	}
	return s.repo.UnpinThread(ctx, userID, threadID)
}

// SetThreadAccess validates and updates the access mode ('free' or 'invitation') of a thread.
func (s *UIService) SetThreadAccess(ctx context.Context, actor domain.Actor, threadID int64, state, scope, currentAccess, rawAccess string) (SetThreadAccessResult, error) {
	if _, _, err := requireUIActor(actor); err != nil {
		return SetThreadAccessResult{}, err
	}
	acc := strings.TrimSpace(strings.ToLower(rawAccess))
	if acc != "free" && acc != "invitation" {
		return SetThreadAccessResult{}, domain.InvalidInput(apiv3.CodeInvalidField, "access must be 'free' or 'invitation'.", "Provide a valid access mode.")
	}
	if state == "archived" {
		return SetThreadAccessResult{}, domain.Conflict(apiv3.CodeThreadArchived, "Archived threads cannot change access.", "Choose an active thread.")
	}
	if scope == "team" && acc == "free" {
		return SetThreadAccessResult{}, domain.Conflict(apiv3.CodeTeamAccess, "A team thread is never open-access: entry is only via an availability or an invitation.", "Leave the thread on 'invitation'.")
	}
	if currentAccess == acc {
		return SetThreadAccessResult{ID: threadID, Access: acc, Changed: false}, nil
	}
	if err := s.repo.UpdateThreadAccess(ctx, threadID, acc); err != nil {
		return SetThreadAccessResult{}, err
	}
	return SetThreadAccessResult{ID: threadID, Access: acc, Changed: true}, nil
}

// OpenThreadToTeam opens a team-scoped thread to the entire team.
// It accepts both authenticated UI operators and authenticated agent sessions.
func (s *UIService) OpenThreadToTeam(ctx context.Context, actor domain.Actor, threadID int64, scope string, confirm bool) error {
	if !actor.IsAuthenticated() || (actor.Kind != domain.ActorSession && actor.Kind != domain.ActorOperator) {
		return domain.Unauthorized(
			apiv3.CodeSessionRequired,
			"An authenticated agent session or UI operator is required.",
			"Provide X-Agora-Session alongside X-Agora-Token.",
		)
	}
	if !confirm {
		return domain.Conflict(apiv3.CodeInvalidField, "Confirmation is required to open this thread to the entire team.", "Resend with {\"confirm\": true}.")
	}
	if actor.Kind == domain.ActorSession && actor.AgentID > 0 {
		isParticipant, err := s.repo.IsAgentThreadParticipant(ctx, threadID, actor.AgentID)
		if err != nil {
			return err
		}
		if !isParticipant {
			return domain.NotFound(apiv3.CodeNotFound, "Thread was not found.", "Verify the thread ID.")
		}
	}
	if scope != "team" {
		return domain.Conflict(apiv3.CodeInvalidField, "Only team-scoped threads can be opened to the team.", "Verify thread scope.")
	}
	return s.repo.OpenThreadToTeam(ctx, threadID)
}

func validateNetworkColorInput(rawRepo string, slot *int, color *string) (string, *string, error) {
	repo := strings.TrimSpace(rawRepo)
	if repo == "" || utf8.RuneCountInString(repo) > 100 {
		return "", nil, domain.InvalidInput(apiv3.CodeInvalidField, "Repository name must be between 1 and 100 characters.", "Provide a valid repository name.", apiv3.FieldProblem{Name: "repo", Problem: "invalid"})
	}
	if (slot == nil) == (color == nil) {
		return "", nil, domain.InvalidInput(apiv3.CodeInvalidField, "Provide either slot (a palette index) or color (#rrggbb), not both.", "Send exactly one of slot or color.")
	}
	if slot != nil {
		if *slot < 0 || *slot >= networkColorPaletteSize {
			return "", nil, domain.InvalidInput(apiv3.CodeInvalidField, fmt.Sprintf("Slot must be between 0 and %d.", networkColorPaletteSize-1), "Choose a valid palette index.", apiv3.FieldProblem{Name: "slot", Problem: "out_of_range"})
		}
		return repo, nil, nil
	}
	raw := strings.TrimSpace(*color)
	if !isValidHexColor(raw) {
		return "", nil, domain.InvalidInput(apiv3.CodeInvalidField, "Color must match #rrggbb.", "Provide a six-digit hexadecimal color.", apiv3.FieldProblem{Name: "color", Problem: "invalid_format"})
	}
	lower := strings.ToLower(raw)
	return repo, &lower, nil
}

// SetNetworkColor persists a repository's palette slot or custom hex color for the operator.
func (s *UIService) SetNetworkColor(ctx context.Context, actor domain.Actor, rawRepo string, slot *int, color *string) (SetNetworkColorResult, error) {
	userID, _, err := requireUIActor(actor)
	if err != nil {
		return SetNetworkColorResult{}, err
	}
	repo, normalizedColor, err := validateNetworkColorInput(rawRepo, slot, color)
	if err != nil {
		return SetNetworkColorResult{}, err
	}
	setBy := strings.TrimSpace(actor.UserLogin)
	if setBy == "" {
		setBy = "interface"
	}
	now := s.clock.Now().UTC()
	if slot != nil {
		err = s.repo.SetRepoColorSlot(ctx, userID, repo, *slot, setBy, now)
	} else {
		err = s.repo.SetRepoCustomColor(ctx, userID, repo, *normalizedColor, setBy, now, networkColorPaletteSize)
	}
	if err != nil {
		return SetNetworkColorResult{}, err
	}
	return SetNetworkColorResult{
		Repo:  repo,
		Slot:  slot,
		Color: normalizedColor,
	}, nil
}

// DismissJoinRequest deletes a visible join request without sending a decline breadcrumb.
func (s *UIService) DismissJoinRequest(ctx context.Context, actor domain.Actor, requestID int64) error {
	userID, _, err := requireUIActor(actor)
	if err != nil {
		return err
	}
	deleted, err := s.repo.DismissJoinRequest(ctx, requestID, userID)
	if err != nil {
		return err
	}
	if !deleted {
		return domain.NotFound(apiv3.CodeNotFound, "Join request not found.", "Verify request_id.")
	}
	return nil
}

// RejectJoinRequest deletes a visible join request and records a decline breadcrumb.
func (s *UIService) RejectJoinRequest(ctx context.Context, actor domain.Actor, requestID int64, reason string) (ports.RejectedJoinRequest, error) {
	userID, _, err := requireUIActor(actor)
	if err != nil {
		return ports.RejectedJoinRequest{}, err
	}
	trimmed := domain.TruncateRunes(strings.TrimSpace(reason), 200)
	res, err := s.repo.RejectJoinRequest(ctx, requestID, userID, trimmed)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return ports.RejectedJoinRequest{}, domain.NotFound(apiv3.CodeNotFound, "Join request not found.", "Verify request_id.")
		}
		return ports.RejectedJoinRequest{}, err
	}
	return res, nil
}
