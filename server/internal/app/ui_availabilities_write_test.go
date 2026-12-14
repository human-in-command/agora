package app

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/shared/apiv3"
)

type stubUIAvailabilitiesWriteRepo struct {
	ports.UIRepository
	agentRow           ports.UIOwnedAgentRow
	agentErr           error
	membershipView     ports.UITeamMembershipView
	membershipErr      error
	hasActive          bool
	openSessions       []ports.UIOpenAgentSessionRow
	liaisonConflict    bool
	launchCtx          ports.UILiaisonLaunchContextRow
	launchCtxErr       error
	createdID          int64
	mutationRow        ports.UIAvailabilityMutationRow
	mutationErr        error
	revokeThreads      []int64
	revokeErr          error
	openSessionCode    string
	openSessionActive  bool
	machineScopeFound  bool
	lastCreateParams   ports.CreateAvailabilityTxParams
	lastUpdateParams   ports.UpdateAvailabilityTxParams
	lastRevokeParams   ports.RevokeAvailabilityTxParams
	lastMachineScopeTo bool
}

var _ ports.UIAvailabilitiesWriteRepository = (*stubUIAvailabilitiesWriteRepo)(nil)

func (s *stubUIAvailabilitiesWriteRepo) ResolveOwnedAgentByID(context.Context, int64, int64) (ports.UIOwnedAgentRow, error) {
	return s.agentRow, s.agentErr
}
func (s *stubUIAvailabilitiesWriteRepo) ResolveOwnedAgentByHandle(context.Context, int64, string, string) (ports.UIOwnedAgentRow, error) {
	return s.agentRow, s.agentErr
}
func (s *stubUIAvailabilitiesWriteRepo) GetTeamMembershipForAgents(context.Context, int64, int64) (ports.UITeamMembershipView, error) {
	return s.membershipView, s.membershipErr
}
func (s *stubUIAvailabilitiesWriteRepo) ListOpenSessionsForAgent(context.Context, int64) ([]ports.UIOpenAgentSessionRow, error) {
	return s.openSessions, nil
}
func (s *stubUIAvailabilitiesWriteRepo) IsLiaisonSessionConflicting(context.Context, int64, int64) (bool, error) {
	return s.liaisonConflict, nil
}
func (s *stubUIAvailabilitiesWriteRepo) HasActiveAvailability(context.Context, int64, int64) (bool, error) {
	return s.hasActive, nil
}
func (s *stubUIAvailabilitiesWriteRepo) GetAvailabilityForMutation(context.Context, int64, int64) (ports.UIAvailabilityMutationRow, error) {
	return s.mutationRow, s.mutationErr
}
func (s *stubUIAvailabilitiesWriteRepo) GetLiaisonLaunchContext(context.Context, int64, int64, int64) (ports.UILiaisonLaunchContextRow, error) {
	return s.launchCtx, s.launchCtxErr
}
func (s *stubUIAvailabilitiesWriteRepo) CreateAvailabilityTx(_ context.Context, p ports.CreateAvailabilityTxParams) (int64, error) {
	s.lastCreateParams = p
	return s.createdID, nil
}
func (s *stubUIAvailabilitiesWriteRepo) UpdateAvailabilityTx(_ context.Context, p ports.UpdateAvailabilityTxParams) error {
	s.lastUpdateParams = p
	return nil
}
func (s *stubUIAvailabilitiesWriteRepo) RevokeAvailabilityTx(_ context.Context, p ports.RevokeAvailabilityTxParams) ([]int64, error) {
	s.lastRevokeParams = p
	return s.revokeThreads, s.revokeErr
}
func (s *stubUIAvailabilitiesWriteRepo) GetOpenSessionCode(context.Context, int64) (string, bool, error) {
	return s.openSessionCode, s.openSessionActive, nil
}
func (s *stubUIAvailabilitiesWriteRepo) SetMachineLaunchesElsewhereTx(_ context.Context, _ int64, _ int64, allow bool, _ time.Time) (bool, error) {
	s.lastMachineScopeTo = allow
	return s.machineScopeFound, nil
}

func assertAvailWriteRefusal(t *testing.T, err error, wantStatus int, wantCode apiv3.RefusalCode) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected refusal %d/%s, got nil", wantStatus, wantCode)
	}
	var ref *domain.Refusal
	if !errors.As(err, &ref) {
		t.Fatalf("expected *domain.Refusal, got %T (%v)", err, err)
	}
	if ref.HTTPStatus() != wantStatus || ref.Code != wantCode {
		t.Fatalf("got refusal %d/%s, want %d/%s", ref.HTTPStatus(), ref.Code, wantStatus, wantCode)
	}
}

func TestCreateAvailabilityValidationAndConflicts(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	ctx := context.Background()

	repo := &stubUIAvailabilitiesWriteRepo{
		agentRow:       ports.UIOwnedAgentRow{ID: 10, Name: "coder", MachineName: "box"},
		membershipView: ports.UITeamMembershipView{TeamName: "Core", OrgName: "Acme"},
	}
	svc := NewUIService(repo, ports.NewFakeClock(now), "test")

	_, err := svc.CreateAvailability(ctx, CreateAvailabilityInput{ActorUserID: 1, AgentRef: "coder@box", TeamID: 0})
	assertAvailWriteRefusal(t, err, 404, apiv3.CodeUnknownTeam)

	repo.agentErr = domain.ErrNotFound
	_, err = svc.CreateAvailability(ctx, CreateAvailabilityInput{ActorUserID: 1, AgentRef: "coder@box", TeamID: 3})
	assertAvailWriteRefusal(t, err, 404, apiv3.CodeUnknownAgent)
	repo.agentErr = nil

	repo.membershipErr = domain.ErrNotFound
	_, err = svc.CreateAvailability(ctx, CreateAvailabilityInput{ActorUserID: 1, AgentRef: "coder@box", TeamID: 3})
	assertAvailWriteRefusal(t, err, 404, apiv3.CodeUnknownTeam)
	repo.membershipErr = nil

	_, err = svc.CreateAvailability(ctx, CreateAvailabilityInput{ActorUserID: 1, AgentRef: "coder@box", TeamID: 3, Direction: "sideways"})
	assertAvailWriteRefusal(t, err, 422, apiv3.CodeInvalidField)

	past := now.Add(-time.Minute).Format(time.RFC3339)
	_, err = svc.CreateAvailability(ctx, CreateAvailabilityInput{ActorUserID: 1, AgentRef: "coder@box", TeamID: 3, ExpiresAt: &past})
	assertAvailWriteRefusal(t, err, 422, apiv3.CodeInvalidField)

	repo.hasActive = true
	_, err = svc.CreateAvailability(ctx, CreateAvailabilityInput{ActorUserID: 1, AgentRef: "coder@box", TeamID: 3})
	assertAvailWriteRefusal(t, err, 409, apiv3.RefusalCode("availability_exists"))
	repo.hasActive = false

	repo.openSessions = []ports.UIOpenAgentSessionRow{{ID: 99, Code: "abc12", Role: "liaison"}}
	repo.liaisonConflict = true
	_, err = svc.CreateAvailability(ctx, CreateAvailabilityInput{
		ActorUserID: 1, AgentRef: "coder@box", TeamID: 3, LiaisonMode: "designate", SessionRef: "abc12",
	})
	assertAvailWriteRefusal(t, err, 409, apiv3.RefusalCode("already_liaison"))
	repo.liaisonConflict = false

	_, err = svc.CreateAvailability(ctx, CreateAvailabilityInput{
		ActorUserID: 1, AgentRef: "coder@box", TeamID: 3, LiaisonMode: "launch", OrchestrationEnabled: false,
	})
	assertAvailWriteRefusal(t, err, 409, apiv3.CodeActionsDisabled)

	retired := now.Add(-time.Hour)
	repo.launchCtx = ports.UILiaisonLaunchContextRow{MachineName: "box", MachineRetiredAt: &retired}
	_, err = svc.CreateAvailability(ctx, CreateAvailabilityInput{
		ActorUserID: 1, AgentRef: "coder@box", TeamID: 3, LiaisonMode: "launch", OrchestrationEnabled: true,
	})
	assertAvailWriteRefusal(t, err, 409, apiv3.CodeMachineRetired)
}

func TestCreateAvailabilityHappyPaths(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	ctx := context.Background()

	repo := &stubUIAvailabilitiesWriteRepo{
		agentRow:       ports.UIOwnedAgentRow{ID: 10, Name: "coder", MachineName: "box"},
		membershipView: ports.UITeamMembershipView{TeamName: "Core Platform!", OrgName: "Acme"},
		openSessions:   []ports.UIOpenAgentSessionRow{{ID: 99, Code: "abc12", Role: "dev"}},
		createdID:      55,
		launchCtx: ports.UILiaisonLaunchContextRow{
			AgentName: "coder", AgentType: "codex", AgentRepo: "org/repo",
			MachineName: "box", TeamName: "Core Platform!", OrgName: "Acme", OwnerDisplayName: "Alice",
		},
	}
	svc := NewUIService(repo, ports.NewFakeClock(now), "test")

	res, err := svc.CreateAvailability(ctx, CreateAvailabilityInput{
		ActorUserID: 1, AgentRef: "coder@box", TeamID: 3, Direction: "both",
		LiaisonMode: "designate", SessionRef: "abc12",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.AvailabilityID != 55 || res.LaunchPrep != nil || repo.lastCreateParams.LiaisonSessionID == nil || *repo.lastCreateParams.LiaisonSessionID != 99 {
		t.Fatalf("unexpected designate result: %+v / %+v", res, repo.lastCreateParams)
	}

	res, err = svc.CreateAvailability(ctx, CreateAvailabilityInput{
		ActorUserID: 1, AgentRef: "10", TeamID: 3, Direction: "listen",
		LiaisonMode: "launch", Model: "gpt-5", OrchestrationEnabled: true,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.LaunchPrep == nil || res.LaunchPrep.Role != "liaison-core-platform" || !strings.Contains(res.LaunchPrep.Brief, "Core Platform! (Acme)") {
		t.Fatalf("unexpected launch prep: %+v", res.LaunchPrep)
	}
}

func TestPatchRevokeAndMachineScope(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	ctx := context.Background()
	sid := int64(77)

	repo := &stubUIAvailabilitiesWriteRepo{mutationErr: domain.ErrNotFound}
	svc := NewUIService(repo, ports.NewFakeClock(now), "test")

	_, err := svc.PatchAvailability(ctx, PatchAvailabilityInput{ActorUserID: 1, AvailabilityID: 12})
	assertAvailWriteRefusal(t, err, 404, apiv3.CodeNotFound)

	_, err = svc.RevokeAvailability(ctx, 1, 12)
	assertAvailWriteRefusal(t, err, 404, apiv3.CodeNotFound)

	repo.mutationErr = nil
	repo.mutationRow = ports.UIAvailabilityMutationRow{AgentID: 10, TeamID: 3, Direction: "listen", LiaisonSessionID: &sid}
	repo.openSessions = []ports.UIOpenAgentSessionRow{{ID: 88, Code: "xyz99", Role: "liaison"}}
	future := now.Add(time.Hour).Format(time.RFC3339)

	patchRes, err := svc.PatchAvailability(ctx, PatchAvailabilityInput{
		ActorUserID: 1, AvailabilityID: 12, HasDirection: true, Direction: "open",
		HasExpiresAt: true, ExpiresAt: &future, HasLiaison: true, LiaisonMode: "designate", SessionRef: "88",
	})
	if err != nil || patchRes.AvailabilityID != 12 || repo.lastUpdateParams.Direction != "open" || *repo.lastUpdateParams.LiaisonSessionID != 88 {
		t.Fatalf("unexpected patch result: %+v err=%v params=%+v", patchRes, err, repo.lastUpdateParams)
	}

	repo.revokeThreads = []int64{101, 102}
	repo.openSessionCode = "lia01"
	repo.openSessionActive = true
	revRes, err := svc.RevokeAvailability(ctx, 1, 12)
	if err != nil || len(revRes.ThreadsLeft) != 2 || revRes.StopLiaison == nil || revRes.StopLiaison.Code != "lia01" {
		t.Fatalf("unexpected revoke result: %+v err=%v", revRes, err)
	}

	err = svc.SetMachineLaunchesElsewhere(ctx, 1, 5, true)
	assertAvailWriteRefusal(t, err, 404, apiv3.CodeNotFound)

	repo.machineScopeFound = true
	if err := svc.SetMachineLaunchesElsewhere(ctx, 1, 5, true); err != nil || !repo.lastMachineScopeTo {
		t.Fatalf("unexpected machine scope error: %v", err)
	}
}
