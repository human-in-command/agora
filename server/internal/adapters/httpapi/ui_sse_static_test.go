package httpapi

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"go.uber.org/goleak"

	"odea/server/internal/app"
	"odea/server/internal/domain"
	"odea/server/internal/ports"
	"odea/shared/apiv3"
)

// -- Lightweight in-memory fakes for UI, Auth, and EventBus tests ------------

type noopTxManager struct{}

func (noopTxManager) WithinTx(ctx context.Context, fn func(context.Context) error) error {
	return fn(ctx)
}

func (noopTxManager) WithinTxOptions(ctx context.Context, _ ports.TxOptions, fn func(context.Context) error) error {
	return fn(ctx)
}

type fakeAuthRepo struct {
	sessions map[string]struct {
		sess domain.UISession
		user domain.User
	}
}

func (f *fakeAuthRepo) CountUsers(context.Context) (int64, error) { return 1, nil }
func (f *fakeAuthRepo) CreateUser(context.Context, domain.User) (domain.User, error) {
	return domain.User{}, domain.ErrNotFound
}
func (f *fakeAuthRepo) GetUserByID(context.Context, int64) (domain.User, error) {
	return domain.User{}, domain.ErrNotFound
}
func (f *fakeAuthRepo) GetUserByLogin(context.Context, string) (domain.User, error) {
	return domain.User{}, domain.ErrNotFound
}
func (f *fakeAuthRepo) GetUserByEmail(context.Context, string) (domain.User, error) {
	return domain.User{}, domain.ErrNotFound
}
func (f *fakeAuthRepo) GetSoleActiveUser(context.Context) (domain.User, error) {
	return domain.User{}, domain.ErrNotFound
}
func (f *fakeAuthRepo) CreateOrganization(context.Context, string) (domain.Organization, error) {
	return domain.Organization{}, domain.ErrNotFound
}
func (f *fakeAuthRepo) CreateMembership(context.Context, int64, int64, string) error { return nil }
func (f *fakeAuthRepo) CreateTeam(context.Context, int64, string, bool) (domain.Team, error) {
	return domain.Team{}, domain.ErrNotFound
}
func (f *fakeAuthRepo) AddTeamMember(context.Context, int64, int64) error         { return nil }
func (f *fakeAuthRepo) UpsertCodeAuthFactor(context.Context, int64, []byte) error { return nil }
func (f *fakeAuthRepo) GetCodeAuthFactor(context.Context, int64) ([]byte, error) {
	return nil, domain.ErrNotFound
}
func (f *fakeAuthRepo) CreateUISession(context.Context, domain.UISession) error { return nil }
func (f *fakeAuthRepo) DeleteUISessionByTokenHash(_ context.Context, tokenHash string) error {
	delete(f.sessions, tokenHash)
	return nil
}
func (f *fakeAuthRepo) RecordUILogin(context.Context, *int64, bool, string, string, string, string) error {
	return nil
}

func (f *fakeAuthRepo) GetUISessionByTokenHash(_ context.Context, tokenHash string) (domain.UISession, domain.User, error) {
	entry, ok := f.sessions[tokenHash]
	if !ok {
		return domain.UISession{}, domain.User{}, domain.ErrNotFound
	}
	return entry.sess, entry.user, nil
}

type fakeMachineRepo struct {
	tokens map[string]struct {
		machine domain.Machine
		tok     domain.MachineToken
		user    domain.User
	}
}

func (f *fakeMachineRepo) GetMachineByTokenHash(_ context.Context, tokenHash string) (domain.Machine, domain.MachineToken, domain.User, error) {
	entry, ok := f.tokens[tokenHash]
	if !ok {
		return domain.Machine{}, domain.MachineToken{}, domain.User{}, domain.ErrNotFound
	}
	return entry.machine, entry.tok, entry.user, nil
}
func (f *fakeMachineRepo) TouchMachineToken(context.Context, int64, string, time.Time) error {
	return nil
}
func (f *fakeMachineRepo) GetMachineByOwnerAndName(context.Context, int64, string) (domain.Machine, error) {
	return domain.Machine{}, domain.ErrNotFound
}
func (f *fakeMachineRepo) CreateMachine(context.Context, domain.Machine) (domain.Machine, error) {
	return domain.Machine{}, domain.ErrNotFound
}
func (f *fakeMachineRepo) ListMachines(context.Context, int64, bool) ([]domain.Machine, error) {
	return nil, nil
}
func (f *fakeMachineRepo) CreateEnrollment(context.Context, domain.Enrollment) (domain.Enrollment, error) {
	return domain.Enrollment{}, domain.ErrNotFound
}
func (f *fakeMachineRepo) GetEnrollmentByUserCode(context.Context, string) (domain.Enrollment, error) {
	return domain.Enrollment{}, domain.ErrNotFound
}
func (f *fakeMachineRepo) GetEnrollmentByDeviceCodeHash(context.Context, string) (domain.Enrollment, error) {
	return domain.Enrollment{}, domain.ErrNotFound
}
func (f *fakeMachineRepo) ApproveEnrollment(context.Context, int64, int64, string, time.Time) (domain.Enrollment, error) {
	return domain.Enrollment{}, domain.ErrNotFound
}
func (f *fakeMachineRepo) DenyEnrollment(context.Context, int64, string, string, time.Time) (domain.Enrollment, error) {
	return domain.Enrollment{}, domain.ErrNotFound
}
func (f *fakeMachineRepo) MarkEnrollmentDelivered(context.Context, int64, time.Time) error {
	return nil
}
func (f *fakeMachineRepo) TouchEnrollmentPoll(context.Context, int64, time.Time) error { return nil }
func (f *fakeMachineRepo) RevokeActiveMachineTokens(context.Context, int64, string, string, time.Time) error {
	return nil
}
func (f *fakeMachineRepo) CreateMachineToken(context.Context, domain.MachineToken) (domain.MachineToken, error) {
	return domain.MachineToken{}, domain.ErrNotFound
}
func (f *fakeMachineRepo) IsMachineTokenActive(context.Context, int64, int64) (bool, error) {
	return false, nil
}
func (f *fakeMachineRepo) HasActiveMachineToken(context.Context, int64) (bool, error) {
	return false, nil
}
func (f *fakeMachineRepo) ApproveEnrollmentWithOptions(context.Context, int64, int64, string, bool, string, time.Time) (domain.Enrollment, error) {
	return domain.Enrollment{}, domain.ErrNotFound
}
func (f *fakeMachineRepo) EndMachineSessions(context.Context, int64, apiv3.SessionEndReason, time.Time) (int64, error) {
	return 0, nil
}
func (f *fakeMachineRepo) LockMachineReturn(context.Context, int64) (domain.MachineReturn, error) {
	return domain.MachineReturn{}, nil
}
func (f *fakeMachineRepo) BringMachineBack(context.Context, int64, time.Time) error {
	return nil
}

type fakeUIRepo struct {
	profile  ports.UIUserProfile
	forYou   ports.UIForYouData
	counts   ports.UIOverviewCounts
	graph    ports.UINetworkGraph
	activity []ports.UIActivityEntry
}

func (f *fakeUIRepo) GetUserProfile(context.Context, int64) (ports.UIUserProfile, error) {
	return f.profile, nil
}
func (f *fakeUIRepo) GetForYou(context.Context, int64, bool, time.Time) (ports.UIForYouData, error) {
	return f.forYou, nil
}
func (f *fakeUIRepo) GetOverviewCounts(context.Context, int64, time.Time) (ports.UIOverviewCounts, error) {
	return f.counts, nil
}
func (f *fakeUIRepo) GetNetworkGraph(context.Context, int64, time.Time, time.Time) (ports.UINetworkGraph, error) {
	return f.graph, nil
}
func (f *fakeUIRepo) ListActivity(context.Context, int64, bool, ports.UIActivityFilter) ([]ports.UIActivityEntry, error) {
	return f.activity, nil
}
func (f *fakeUIRepo) TeamContextTagsByIDs(context.Context, []int64) (map[int64][]string, error) {
	return nil, nil
}
func (f *fakeUIRepo) GetToolAccountKeyAndProvider(context.Context, int64, int64) (string, string, error) {
	return "", "", nil
}
func (f *fakeUIRepo) GetToolAccountProvider(context.Context, int64, int64) (string, error) {
	return "", nil
}
func (f *fakeUIRepo) AttachToolAccountAlias(context.Context, ports.AttachToolAccountParams) (string, error) {
	return "ui", nil
}
func (f *fakeUIRepo) DetachToolAccountAlias(context.Context, int64, int64, string) error {
	return nil
}
func (f *fakeUIRepo) ToolAccountExists(context.Context, int64, int64) (bool, error) {
	return false, nil
}
func (f *fakeUIRepo) SetToolAccountChoice(context.Context, int64, string, string, time.Time, string) error {
	return nil
}
func (f *fakeUIRepo) GetToolAccountCandidate(context.Context, int64, int64) (domain.ToolAccount, error) {
	return domain.ToolAccount{}, nil
}
func (f *fakeUIRepo) ListParallelToolAccounts(context.Context, int64, int64, string) ([]domain.ToolAccount, error) {
	return nil, nil
}
func (f *fakeUIRepo) UpdateToolAccountPreferredTool(context.Context, int64, int64, string) error {
	return nil
}
func (f *fakeUIRepo) SetToolAccountBillingTier(context.Context, ports.SetToolAccountBillingTierParams) (ports.SetToolAccountBillingTierResult, error) {
	return ports.SetToolAccountBillingTierResult{}, nil
}
func (f *fakeUIRepo) SetProviderSuspendedChoice(context.Context, ports.SetProviderSuspendedParams) error {
	return nil
}
func (f *fakeUIRepo) GetOwnedMachine(context.Context, int64, int64) (domain.Machine, error) {
	return domain.Machine{}, domain.ErrNotFound
}
func (f *fakeUIRepo) RevokeMachine(context.Context, int64, time.Time, string, string) (int64, error) {
	return 0, nil
}
func (f *fakeUIRepo) WithdrawMachine(context.Context, int64, time.Time, string, string) (int64, error) {
	return 0, nil
}
func (f *fakeUIRepo) MergeMachine(context.Context, int64, int64, time.Time, string, string) (int64, error) {
	return 0, nil
}
func (f *fakeUIRepo) GetOwnedToolAccountKey(context.Context, int64, int64) (string, error) {
	return "", domain.ErrNotFound
}
func (f *fakeUIRepo) UpsertInventoryChoice(context.Context, int64, string, string, string, time.Time, string) error {
	return nil
}
func (f *fakeUIRepo) SetIgnoredRepository(context.Context, int64, string, bool, time.Time, string) error {
	return nil
}
func (f *fakeUIRepo) ListOpenThreadPermissions(context.Context, int64, int64, time.Time) ([]ports.ThreadPermissionRow, error) {
	return nil, nil
}
func (f *fakeUIRepo) ListOpenThreadSessionIDs(context.Context, int64) (map[int64]struct{}, error) {
	return nil, nil
}
func (f *fakeUIRepo) EnsureReconnectTable(context.Context) error {
	return nil
}
func (f *fakeUIRepo) OwnedActiveMachineExists(context.Context, int64, int64) (bool, error) {
	return false, nil
}
func (f *fakeUIRepo) CreateReconnectStream(context.Context, ports.CreateReconnectStreamParams) error {
	return nil
}
func (f *fakeUIRepo) GetReconnectStream(context.Context, string, int64) (ports.ReconnectStreamView, error) {
	return ports.ReconnectStreamView{}, domain.ErrNotFound
}
func (f *fakeUIRepo) GetSessionForCompact(context.Context, int64) (ports.CompactSessionRow, error) {
	return ports.CompactSessionRow{}, domain.ErrNotFound
}
func (f *fakeUIRepo) FindOpenCompactAction(context.Context, int64) (*ports.CompactActionRow, error) {
	return nil, nil
}
func (f *fakeUIRepo) CreateCompactAction(context.Context, ports.CreateCompactActionParams) (int64, error) {
	return 0, nil
}
func (f *fakeUIRepo) PinThread(context.Context, int64, int64, time.Time) (bool, error) {
	return false, nil
}
func (f *fakeUIRepo) SetThreadPinMark(context.Context, int64, int64, string, *string, time.Time) (time.Time, error) {
	return time.Time{}, nil
}
func (f *fakeUIRepo) UnpinThread(context.Context, int64, int64) error {
	return nil
}
func (f *fakeUIRepo) UpdateThreadAccess(context.Context, int64, string) error {
	return nil
}
func (f *fakeUIRepo) IsAgentThreadParticipant(context.Context, int64, int64) (bool, error) {
	return false, nil
}
func (f *fakeUIRepo) OpenThreadToTeam(context.Context, int64) error {
	return nil
}
func (f *fakeUIRepo) SetRepoColorSlot(context.Context, int64, string, int, string, time.Time) error {
	return nil
}
func (f *fakeUIRepo) SetRepoCustomColor(context.Context, int64, string, string, string, time.Time, int) error {
	return nil
}
func (f *fakeUIRepo) DismissJoinRequest(context.Context, int64, int64) (bool, error) {
	return false, nil
}
func (f *fakeUIRepo) RejectJoinRequest(context.Context, int64, int64, string) (ports.RejectedJoinRequest, error) {
	return ports.RejectedJoinRequest{}, domain.ErrNotFound
}
func (f *fakeUIRepo) ListLaunchInventoryChoices(context.Context, int64) ([]ports.LaunchInventoryChoice, error) {
	return nil, nil
}
func (f *fakeUIRepo) ListSuspendedProviders(context.Context, int64) (map[string]bool, error) {
	return nil, nil
}
func (f *fakeUIRepo) ListLaunchInstallations(context.Context, int64) ([]ports.LaunchInstallationRow, error) {
	return nil, nil
}
func (f *fakeUIRepo) ListLaunchMachines(context.Context, int64) ([]ports.LaunchMachineRow, error) {
	return nil, nil
}
func (f *fakeUIRepo) UserHasAnyThread(context.Context, int64) (bool, error) {
	return false, nil
}

func (f *fakeUIRepo) FindParticipatingHumanForErase(context.Context, int64, int64) (int64, string, error) {
	return 0, "", nil
}
func (f *fakeUIRepo) EraseDocumentTx(context.Context, ports.EraseDocumentParams) (ports.EraseDocumentResult, error) {
	return ports.EraseDocumentResult{}, nil
}
func (f *fakeUIRepo) LoadAttachmentForErase(context.Context, int64, int64) (ports.EraseAttachmentRow, error) {
	return ports.EraseAttachmentRow{}, nil
}
func (f *fakeUIRepo) MarkAttachmentErasedTx(context.Context, ports.MarkAttachmentErasedParams) error {
	return nil
}
func (f *fakeUIRepo) EraseMessageTx(context.Context, ports.EraseMessageParams) (ports.EraseMessageResult, error) {
	return ports.EraseMessageResult{}, nil
}
func (f *fakeUIRepo) GetInvitationPreviewByHash(context.Context, string) (ports.InvitationPreviewRow, error) {
	return ports.InvitationPreviewRow{}, domain.ErrNotFound
}
func (f *fakeUIRepo) ListUserDisplayNames(context.Context) ([]string, error) {
	return nil, nil
}
func (f *fakeUIRepo) GetInvitationStatusByHash(context.Context, string) (ports.InvitationStatusRow, error) {
	return ports.InvitationStatusRow{}, domain.ErrNotFound
}
func (f *fakeUIRepo) AcceptInvitationTx(
	context.Context,
	ports.AcceptInvitationTxParams,
	func(ports.LockedInvitationRow) error,
	func(ports.LockedInvitationRow, func(string) (bool, error), func() ([]ports.ExistingUserIdentity, error)) (ports.ResolvedInvitationNewUser, error),
) (ports.AcceptInvitationTxResult, error) {
	return ports.AcceptInvitationTxResult{}, nil
}
func (f *fakeUIRepo) GetOrgRights(context.Context, int64, int64) (ports.UIOrgRights, error) {
	return ports.UIOrgRights{}, nil
}
func (f *fakeUIRepo) IsUserPlatformAdmin(context.Context, int64) (bool, error) {
	return false, nil
}
func (f *fakeUIRepo) CreateOrganizationTx(context.Context, ports.CreateOrganizationTxParams) (ports.CreateOrganizationTxResult, error) {
	return ports.CreateOrganizationTxResult{}, nil
}
func (f *fakeUIRepo) RenameOrganizationTx(context.Context, ports.RenameOrganizationTxParams) error {
	return nil
}
func (f *fakeUIRepo) TeamBelongsToOrg(context.Context, int64, int64) (bool, error) {
	return false, nil
}
func (f *fakeUIRepo) CreateInvitationTx(context.Context, ports.CreateInvitationTxParams) (int64, error) {
	return 0, nil
}
func (f *fakeUIRepo) RevokeInvitationTx(context.Context, int64, int64, int64, time.Time, func(ports.RevokeInvitationRow) error) error {
	return nil
}
func (f *fakeUIRepo) CreateTeamTx(context.Context, ports.CreateTeamTxParams) (int64, error) {
	return 0, nil
}
func (f *fakeUIRepo) GetTeamSummary(context.Context, int64) (ports.UITeamSummary, error) {
	return ports.UITeamSummary{}, domain.ErrNotFound
}
func (f *fakeUIRepo) DeleteTeamTx(context.Context, int64, int64, int64, string, time.Time) (ports.DeleteTeamTxResult, error) {
	return ports.DeleteTeamTxResult{}, nil
}
func (f *fakeUIRepo) GetOrgMemberByLogin(context.Context, int64, string) (ports.UIOrgMemberRow, error) {
	return ports.UIOrgMemberRow{}, domain.ErrNotFound
}
func (f *fakeUIRepo) GetUserLoginByID(context.Context, int64) (string, error) {
	return "", nil
}
func (f *fakeUIRepo) AddTeamMemberTx(context.Context, int64, int64, int64, string, time.Time) error {
	return nil
}
func (f *fakeUIRepo) RemoveTeamMemberTx(context.Context, ports.RemoveTeamMemberTxParams) ([]int64, error) {
	return []int64{}, nil
}
func (f *fakeUIRepo) OrgDepartureTx(context.Context, ports.OrgDepartureTxParams) ([]int64, error) {
	return []int64{}, nil
}
func (f *fakeUIRepo) GetOrgAccountStateTarget(context.Context, int64, string) (ports.UIOrgAccountStateRow, error) {
	return ports.UIOrgAccountStateRow{}, domain.ErrNotFound
}
func (f *fakeUIRepo) SetOrgAccountStateTx(context.Context, ports.SetOrgAccountStateTxParams) error {
	return nil
}
func (f *fakeUIRepo) GetAvailabilityByID(context.Context, int64, int64) (ports.UIAvailabilityRow, error) {
	return ports.UIAvailabilityRow{}, domain.ErrNotFound
}
func (f *fakeUIRepo) ListAvailabilitiesByUser(context.Context, int64) ([]ports.UIAvailabilityRow, error) {
	return []ports.UIAvailabilityRow{}, nil
}
func (f *fakeUIRepo) GetAvailabilityActivityScope(context.Context, int64, int64) (ports.UIAvailabilityScopeRow, error) {
	return ports.UIAvailabilityScopeRow{}, domain.ErrNotFound
}
func (f *fakeUIRepo) ListTeamAnnouncementTakes(context.Context, int64) ([]ports.UIAnnouncementTakeRow, error) {
	return []ports.UIAnnouncementTakeRow{}, nil
}
func (f *fakeUIRepo) ListTeamAnnouncements(context.Context, int64) ([]ports.UIAnnouncementRow, error) {
	return []ports.UIAnnouncementRow{}, nil
}
func (f *fakeUIRepo) GetTeamMembershipForAgents(context.Context, int64, int64) (ports.UITeamMembershipView, error) {
	return ports.UITeamMembershipView{}, domain.ErrNotFound
}
func (f *fakeUIRepo) ListActiveTeamAgents(context.Context, int64, time.Time) ([]ports.UITeamAgentRow, error) {
	return []ports.UITeamAgentRow{}, nil
}
func (f *fakeUIRepo) ResolveOwnedAgentByID(context.Context, int64, int64) (ports.UIOwnedAgentRow, error) {
	return ports.UIOwnedAgentRow{}, domain.ErrNotFound
}
func (f *fakeUIRepo) ResolveOwnedAgentByHandle(context.Context, int64, string, string) (ports.UIOwnedAgentRow, error) {
	return ports.UIOwnedAgentRow{}, domain.ErrNotFound
}
func (f *fakeUIRepo) ListOpenSessionsForAgent(context.Context, int64) ([]ports.UIOpenAgentSessionRow, error) {
	return []ports.UIOpenAgentSessionRow{}, nil
}
func (f *fakeUIRepo) IsLiaisonSessionConflicting(context.Context, int64, int64) (bool, error) {
	return false, nil
}
func (f *fakeUIRepo) HasActiveAvailability(context.Context, int64, int64) (bool, error) {
	return false, nil
}
func (f *fakeUIRepo) GetAvailabilityForMutation(context.Context, int64, int64) (ports.UIAvailabilityMutationRow, error) {
	return ports.UIAvailabilityMutationRow{}, domain.ErrNotFound
}
func (f *fakeUIRepo) GetLiaisonLaunchContext(context.Context, int64, int64, int64) (ports.UILiaisonLaunchContextRow, error) {
	return ports.UILiaisonLaunchContextRow{}, domain.ErrNotFound
}
func (f *fakeUIRepo) CreateAvailabilityTx(context.Context, ports.CreateAvailabilityTxParams) (int64, error) {
	return 0, nil
}
func (f *fakeUIRepo) UpdateAvailabilityTx(context.Context, ports.UpdateAvailabilityTxParams) error {
	return nil
}
func (f *fakeUIRepo) RevokeAvailabilityTx(context.Context, ports.RevokeAvailabilityTxParams) ([]int64, error) {
	return []int64{}, nil
}
func (f *fakeUIRepo) GetOpenSessionCode(context.Context, int64) (string, bool, error) {
	return "", false, nil
}
func (f *fakeUIRepo) SetMachineLaunchesElsewhereTx(context.Context, int64, int64, bool, time.Time) (bool, error) {
	return false, nil
}

type memEventBus struct {
	mu   sync.Mutex
	subs map[string]map[*memSub]struct{}
}

type memSub struct {
	bus      *memEventBus
	channels []string
	ch       chan ports.Event
	once     sync.Once
}

func newMemEventBus() *memEventBus {
	return &memEventBus{subs: make(map[string]map[*memSub]struct{})}
}

func (b *memEventBus) Publish(_ context.Context, channel string, ev ports.Event) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if ev.Channel == "" {
		ev.Channel = channel
	}
	for sub := range b.subs[channel] {
		select {
		case sub.ch <- ev:
		default:
		}
	}
	return nil
}

func (b *memEventBus) Subscribe(_ context.Context, channels ...string) (ports.Subscription, error) {
	sub := &memSub{
		bus:      b,
		channels: append([]string(nil), channels...),
		ch:       make(chan ports.Event, 16),
	}
	b.mu.Lock()
	for _, ch := range channels {
		if b.subs[ch] == nil {
			b.subs[ch] = make(map[*memSub]struct{})
		}
		b.subs[ch][sub] = struct{}{}
	}
	b.mu.Unlock()
	return sub, nil
}

func (s *memSub) Events() <-chan ports.Event { return s.ch }

func (s *memSub) Close() error {
	s.once.Do(func() {
		s.bus.mu.Lock()
		for _, ch := range s.channels {
			delete(s.bus.subs[ch], s)
			if len(s.bus.subs[ch]) == 0 {
				delete(s.bus.subs, ch)
			}
		}
		s.bus.mu.Unlock()
		close(s.ch)
	})
	return nil
}

func sha256Hex(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func newUITestSetup(t *testing.T, staticDir string, heartbeat time.Duration) (http.Handler, *memEventBus, string, string) {
	t.Helper()
	now := time.Date(2026, 12, 1, 16, 0, 0, 0, time.UTC)
	clk := ports.NewFakeClock(now)

	const (
		cookieToken  = "test-ui-cookie-token"
		machineToken = "test-machine-token"
	)
	operatorUser := domain.User{
		ID:            42,
		Login:         "operator",
		DisplayName:   "Operator One",
		Email:         "operator@example.test",
		PlatformAdmin: true,
		State:         "active",
		CreatedAt:     now.Add(-24 * time.Hour),
	}

	authRepo := &fakeAuthRepo{
		sessions: map[string]struct {
			sess domain.UISession
			user domain.User
		}{
			sha256Hex(cookieToken): {
				sess: domain.UISession{
					TokenHash: sha256Hex(cookieToken),
					UserID:    operatorUser.ID,
					CreatedAt: now.Add(-1 * time.Hour),
					ExpiresAt: now.Add(24 * time.Hour),
				},
				user: operatorUser,
			},
		},
	}

	machineRepo := &fakeMachineRepo{
		tokens: map[string]struct {
			machine domain.Machine
			tok     domain.MachineToken
			user    domain.User
		}{
			sha256Hex(machineToken): {
				machine: domain.Machine{
					ID:          7,
					OwnerUserID: operatorUser.ID,
					Name:        "worker-host",
					Kind:        "machine",
					IsOperator:  false,
				},
				tok: domain.MachineToken{
					ID:        1,
					MachineID: 7,
					TokenHash: sha256Hex(machineToken),
				},
				user: operatorUser,
			},
		},
	}

	threshold := 400000
	recOpt := 1
	baseVer := 1
	newVer := 2
	objID := int64(99)
	uiRepo := &fakeUIRepo{
		profile: ports.UIUserProfile{
			User:                    operatorUser,
			Display:                 "large",
			AutoSuccessor:           true,
			AutoSuccessorThreshold:  &threshold,
			AutoSwitchOnUnavailable: false,
			WakeupsPaused:           false,
			Organizations: []ports.UIOrganizationMembership{
				{ID: 1, Name: "Acme", Role: "owner", State: "active"},
			},
		},
		forYou: ports.UIForYouData{
			PendingRequests: []ports.UIPendingRequest{
				{
					MessageID:     101,
					ThreadID:      10,
					ThreadSubject: "Release checklist",
					AuthorHandle:  "builder@worker-host",
					Content:       "Approve release?",
					Summary:       "Release approval",
					Options:       []byte(`["Approve","Hold"]`),
					Recommended:   &recOpt,
					CreatedAt:     now.Add(-5 * time.Minute),
				},
			},
			PendingEnrollments: []domain.Enrollment{
				{
					ID:              5,
					UserCode:        "ABC123",
					MachineName:     "new-box",
					Kind:            "machine",
					State:           "pending",
					RequestedAt:     now.Add(-2 * time.Minute),
					ExpiresAt:       now.Add(10 * time.Minute),
					IntervalSeconds: 5,
				},
			},
			ProjectAlerts: []ports.UIProjectAlert{
				{
					ID:             3,
					RepositoryID:   8,
					RepositoryKey:  "acme/app",
					RepositoryName: "app",
					Kind:           "human_version_modified",
					BaseVersion:    &baseVer,
					NewVersion:     &newVer,
					ActorLabel:     "builder@worker-host",
					Reason:         "Updated deploy port",
					CreatedAt:      now.Add(-10 * time.Minute),
				},
			},
			UnseenHandoffs: []ports.UIUnseenHandoff{
				{
					ID:          12,
					SessionID:   55,
					SessionCode: "abcde",
					State:       "abandoned",
					TriggerKind: "auto",
					Reason:      "timeout",
					RequestedAt: now.Add(-15 * time.Minute),
				},
			},
			Drifts: []ports.UIProjectDrift{
				{
					ID:             14,
					RepositoryID:   8,
					RepositoryKey:  "acme/app",
					RepositoryName: "app",
					MachineID:      7,
					MachineName:    "worker-host",
					Kind:           "port",
					Subject:        "8080",
					Summary:        "Port 8080 drifted",
					DetectedAt:     now.Add(-3 * time.Minute),
				},
			},
		},
		counts: ports.UIOverviewCounts{
			OpenThreads:    4,
			ActiveSessions: 6,
			OnlineMachines: 2,
			OpenRequests:   1,
			Projects:       3,
		},
		graph: ports.UINetworkGraph{
			Machines: []ports.UINetworkMachine{
				{ID: 7, Name: "worker-host", Kind: "machine", Online: true, ActiveSessions: 1},
			},
			Sessions: []ports.UINetworkSession{
				{ID: 55, Code: "abcde", Handle: "builder@worker-host", AgentName: "builder", AgentType: "codex", MachineID: 7, MachineName: "worker-host", Repo: "app", Role: "Builder", LastSeenAt: now},
			},
			Threads: []ports.UINetworkThread{
				{ID: 10, Subject: "Release checklist", State: "open", MessageCount: 12, LastActivityAt: now},
			},
			Links: []ports.UINetworkLink{
				{SourceType: "machine", SourceID: 7, TargetType: "session", TargetID: 55, Kind: "runs", Weight: 1},
				{SourceType: "session", SourceID: 55, TargetType: "thread", TargetID: 10, Kind: "participates", Weight: 5},
			},
		},
		activity: []ports.UIActivityEntry{
			{
				ID:          1,
				At:          now.Add(-1 * time.Minute),
				ActorKind:   "user",
				ActorUserID: &operatorUser.ID,
				Action:      "thread.open",
				ObjectType:  "thread",
				ObjectID:    &objID,
				Details:     []byte(`{"subject":"Release checklist"}`),
			},
		},
	}

	bus := newMemEventBus()
	authSvc := app.NewAuthService(noopTxManager{}, authRepo, machineRepo, nil, nil, clk)
	uiSvc := app.NewUIService(uiRepo, clk, "test-v3")
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))

	handler := NewRouter(Dependencies{
		Version:              "test-v3",
		Clock:                clk,
		Logger:               logger,
		Auth:                 authSvc,
		UI:                   uiSvc,
		EventBus:             bus,
		SSEHeartbeatInterval: heartbeat,
		StaticDir:            staticDir,
	})
	return handler, bus, cookieToken, machineToken
}

func TestUIViewsAndSelfDoc(t *testing.T) {
	t.Parallel()

	handler, _, cookieToken, machineToken := newUITestSetup(t, "", 0)

	doReq := func(method, path string, withCookie bool, withMachine bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, nil)
		req.RemoteAddr = "127.0.0.1:1234"
		if withCookie {
			req.AddCookie(&http.Cookie{Name: "odea_interface", Value: cookieToken})
			req.Header.Set("X-Odea-Interface", "1")
		}
		if withMachine {
			req.Header.Set("X-Odea-Token", machineToken)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	t.Run("unauthenticated requests to UI views return 401", func(t *testing.T) {
		for _, p := range []string{
			"/api/v3/ui/me",
			"/api/v3/ui/for-you",
			"/api/v3/ui/overview",
			"/api/v3/ui/network",
			"/api/v3/ui/activity",
			"/api/v3/ui/events",
		} {
			rec := doReq(http.MethodGet, p, false, false)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("GET %s without auth = %d, want 401", p, rec.Code)
			}
		}
	})

	t.Run("non-operator machine token is forbidden on UI views", func(t *testing.T) {
		rec := doReq(http.MethodGet, "/api/v3/ui/me", false, true)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("GET /api/v3/ui/me as non-operator machine = %d, want 403", rec.Code)
		}
		recSSE := doReq(http.MethodGet, "/api/v3/ui/events", false, true)
		if recSSE.Code != http.StatusForbidden {
			t.Fatalf("GET /api/v3/ui/events as non-operator machine = %d, want 403", recSSE.Code)
		}
	})

	t.Run("GET /api/v3/ui/me returns user, organization, admin, preferences", func(t *testing.T) {
		rec := doReq(http.MethodGet, "/api/v3/ui/me", true, false)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
		}
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if body["platform_admin"] != true {
			t.Fatalf("platform_admin = %v, want true", body["platform_admin"])
		}
		org, _ := body["organization"].(map[string]any)
		if org["name"] != "Acme" {
			t.Fatalf("organization = %v, want Acme", org)
		}
		prefs, _ := body["preferences"].(map[string]any)
		if prefs["display"] != "large" || prefs["auto_successor"] != true || prefs["wakeups_paused"] != false {
			t.Fatalf("preferences = %v", prefs)
		}
	})

	t.Run("GET /api/v3/ui/for-you aggregates all pending buckets and badge", func(t *testing.T) {
		rec := doReq(http.MethodGet, "/api/v3/ui/for-you", true, false)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
		}
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if int(body["badge"].(float64)) != 3 {
			t.Fatalf("badge = %v, want 3", body["badge"])
		}
		for _, key := range []string{"questions", "enrollments", "project_alerts"} {
			items, ok := body[key].([]any)
			if !ok || len(items) != 1 {
				t.Fatalf("%s = %v, want 1 item", key, body[key])
			}
		}
	})

	t.Run("GET /api/v3/ui/overview returns counters and validates window_h", func(t *testing.T) {
		rec := doReq(http.MethodGet, "/api/v3/ui/overview?window_h=24", true, false)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
		}
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode: %v", err)
		}
		win, ok := body["window"].(map[string]any)
		if !ok {
			t.Fatalf("missing window object in overview: %v", body)
		}
		if int(win["h"].(float64)) != 24 {
			t.Fatalf("unexpected window.h: %v", win["h"])
		}

		bad := doReq(http.MethodGet, "/api/v3/ui/overview?window_h=-1", true, false)
		if bad.Code != http.StatusUnprocessableEntity {
			t.Fatalf("negative window_h status = %d, want 422", bad.Code)
		}
	})

	t.Run("GET /api/v3/ui/network returns machines, sessions, threads, links", func(t *testing.T) {
		rec := doReq(http.MethodGet, "/api/v3/ui/network", true, false)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
		}
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if len(body["machines"].([]any)) != 1 || len(body["sessions"].([]any)) != 1 ||
			len(body["threads"].([]any)) != 1 || len(body["links"].([]any)) != 2 {
			t.Fatalf("unexpected network graph: %v", body)
		}
	})

	t.Run("GET /api/v3/ui/activity supports filters and validates since", func(t *testing.T) {
		rec := doReq(http.MethodGet, "/api/v3/ui/activity?action=thread.open&limit=10", true, false)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
		}
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if int(body["count"].(float64)) != 1 {
			t.Fatalf("count = %v, want 1", body["count"])
		}

		bad := doReq(http.MethodGet, "/api/v3/ui/activity?since=not-a-timestamp", true, false)
		if bad.Code != http.StatusUnprocessableEntity {
			t.Fatalf("bad since status = %d, want 422", bad.Code)
		}
	})

	t.Run("GET /api/v3/selfdoc and /api/v3/ui/selfdoc expose capabilities and routes", func(t *testing.T) {
		for _, p := range []string{"/api/v3/selfdoc", "/api/v3/ui/selfdoc"} {
			rec := doReq(http.MethodGet, p, true, false)
			if rec.Code != http.StatusOK {
				t.Fatalf("GET %s status = %d, body = %s", p, rec.Code, rec.Body.String())
			}
			var body map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("decode %s: %v", p, err)
			}
			if body["version"] != "test-v3" || body["api_version"] != "v3" {
				t.Fatalf("unexpected selfdoc metadata: %v", body)
			}
			caps := body["capabilities"].(map[string]any)
			if caps["sse_ui_events"] != true {
				t.Fatalf("expected sse_ui_events=true in %v", caps)
			}
		}
	})
}

func TestUIEventsSSEIntegration(t *testing.T) {
	defer goleak.VerifyNone(t,
		goleak.IgnoreTopFunction("net/http.(*persistConn).writeLoop"),
		goleak.IgnoreTopFunction("net/http.(*persistConn).readLoop"),
	)

	handler, bus, cookieToken, _ := newUITestSetup(t, "", 40*time.Millisecond)

	// Start a real HTTP server with a short WriteTimeout (80ms) to verify that
	// DisableWriteDeadline exempts the SSE stream from being severed.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	srv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 2 * time.Second,
		WriteTimeout:      80 * time.Millisecond,
	}
	srvDone := make(chan struct{})
	go func() {
		defer close(srvDone)
		_ = srv.Serve(ln)
	}()
	defer func() {
		shutCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
		<-srvDone
	}()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+ln.Addr().String()+"/api/v3/ui/events", nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.AddCookie(&http.Cookie{Name: "odea_interface", Value: cookieToken})

	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("SSE connect failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("SSE status = %d, want 200", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("Content-Type = %q, want text/event-stream", ct)
	}
	if cc := resp.Header.Get("Cache-Control"); cc != "no-cache" {
		t.Fatalf("Cache-Control = %q, want no-cache", cc)
	}
	if xab := resp.Header.Get("X-Accel-Buffering"); xab != "no" {
		t.Fatalf("X-Accel-Buffering = %q, want no", xab)
	}

	reader := bufio.NewReader(resp.Body)
	readLine := func() string {
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Fatalf("read SSE line: %v", err)
		}
		return strings.TrimRight(line, "\r\n")
	}

	// 1. Expect initial connected frame.
	if evLine := readLine(); evLine != "event: connected" {
		t.Fatalf("first line = %q, want 'event: connected'", evLine)
	}
	dataLine := readLine()
	if !strings.HasPrefix(dataLine, "data: ") {
		t.Fatalf("second line = %q, want 'data: ...'", dataLine)
	}
	if sep := readLine(); sep != "" {
		t.Fatalf("expected blank separator after connected, got %q", sep)
	}

	// 2. Wait for at least one heartbeat past WriteTimeout (80ms) to confirm
	//    the stream stays open beyond the server's default WriteTimeout.
	seenPing := false
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		line := readLine()
		if line == ": ping" {
			_ = readLine() // trailing blank line
			seenPing = true
			break
		}
	}
	if !seenPing {
		t.Fatal("did not receive SSE heartbeat ': ping'")
	}

	// 3. Publish a change event on the user's EventBus channel and verify delivery.
	pubPayload := []byte(`{"thread_id":10,"message_id":102}`)
	if err := bus.Publish(context.Background(), UIUserEventChannel(42), ports.Event{
		Type:       "message.created",
		Payload:    pubPayload,
		OccurredAt: time.Date(2026, 12, 1, 16, 1, 0, 0, time.UTC),
	}); err != nil {
		t.Fatalf("publish event: %v", err)
	}

	// Read until we see event: odea.change (ignoring any intervening : ping).
	for {
		line := readLine()
		if line == ": ping" || line == "" {
			continue
		}
		if line != "event: odea.change" {
			t.Fatalf("unexpected SSE line = %q, want 'event: odea.change'", line)
		}
		evData := readLine()
		if !strings.HasPrefix(evData, "data: ") {
			t.Fatalf("expected data line, got %q", evData)
		}
		var parsed map[string]any
		if err := json.Unmarshal([]byte(strings.TrimPrefix(evData, "data: ")), &parsed); err != nil {
			t.Fatalf("unmarshal SSE event data: %v", err)
		}
		if parsed["type"] != "message.created" || parsed["channel"] != "user_42" {
			t.Fatalf("unexpected SSE change envelope: %v", parsed)
		}
		inner := parsed["payload"].(map[string]any)
		if int(inner["thread_id"].(float64)) != 10 || int(inner["message_id"].(float64)) != 102 {
			t.Fatalf("unexpected inner payload: %v", inner)
		}
		break
	}

	// 4. Cancel client context and close body; goleak.VerifyNone checks clean exit.
	cancel()
	_ = resp.Body.Close()
}

func TestStaticFileServingAndAPI404Preservation(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<!doctype html><title>Odea</title>"), 0o600); err != nil {
		t.Fatalf("write index.html: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "js"), 0o700); err != nil {
		t.Fatalf("mkdir js: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "js", "app.js"), []byte("console.log('agora');"), 0o600); err != nil {
		t.Fatalf("write app.js: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "pwa"), 0o700); err != nil {
		t.Fatalf("mkdir pwa: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "pwa", "sw.js"), []byte("// sw"), 0o600); err != nil {
		t.Fatalf("write sw.js: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "pwa", "icons"), 0o700); err != nil {
		t.Fatalf("mkdir pwa/icons: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "pwa", "icons", "favicon-32.png"), []byte("png"), 0o600); err != nil {
		t.Fatalf("write favicon-32.png: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "passerelle"), 0o700); err != nil {
		t.Fatalf("mkdir passerelle: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "passerelle", "index.html"), []byte("<!doctype html><title>Guest</title>"), 0o600); err != nil {
		t.Fatalf("write passerelle/index.html: %v", err)
	}

	handler, _, cookieToken, _ := newUITestSetup(t, dir, 0)

	for _, uiPath := range []string{
		"/", "/ui", "/threads", "/threads/42", "/projects", "/projects/12",
		"/documents", "/network", "/usage", "/sessions", "/subscriptions",
		"/machines", "/people", "/logins",
	} {
		req := httptest.NewRequest(http.MethodGet, uiPath, nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s status = %d, want 200", uiPath, rec.Code)
		}
		if !strings.Contains(rec.Header().Get("Content-Type"), "text/html") {
			t.Fatalf("GET %s Content-Type = %q, want text/html", uiPath, rec.Header().Get("Content-Type"))
		}
		if !strings.Contains(rec.Body.String(), "<title>Odea</title>") {
			t.Fatalf("GET %s unexpected body: %q", uiPath, rec.Body.String())
		}
	}

	t.Run("serves guest gateway page and favicon", func(t *testing.T) {
		for _, p := range []string{"/guest", "/guest/", "/passerelle", "/passerelle/"} {
			req := httptest.NewRequest(http.MethodGet, p, nil)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "<title>Guest</title>") {
				t.Fatalf("GET %s = %d %q", p, rec.Code, rec.Body.String())
			}
			if rec.Header().Get("X-Robots-Tag") != "noindex, nofollow" {
				t.Fatalf("GET %s X-Robots-Tag = %q", p, rec.Header().Get("X-Robots-Tag"))
			}
		}
		favReq := httptest.NewRequest(http.MethodGet, "/favicon.ico", nil)
		favRec := httptest.NewRecorder()
		handler.ServeHTTP(favRec, favReq)
		if favRec.Code != http.StatusOK || favRec.Header().Get("Content-Type") != "image/png" {
			t.Fatalf("GET /favicon.ico = %d ct=%q", favRec.Code, favRec.Header().Get("Content-Type"))
		}
	})

	t.Run("redirects legacy screen paths with 307", func(t *testing.T) {
		cases := map[string]string{
			"/fils/42":          "/threads/42",
			"/fils/42/fichiers": "/threads/42/files",
			"/reseau":           "/network",
			"/consommation":     "/usage",
			"/pour-toi":         "/",
			"/teams":            "/people",
			"/equipes":          "/people",
			"/teams/42":         "/people/42",
		}
		for from, want := range cases {
			req := httptest.NewRequest(http.MethodGet, from, nil)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusTemporaryRedirect || rec.Header().Get("Location") != want {
				t.Fatalf("GET %s = %d loc=%q, want 307 %q", from, rec.Code, rec.Header().Get("Location"), want)
			}
		}
	})

	t.Run("serves /static/js/app.js and /sw.js", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/static/js/app.js", nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "agora") {
			t.Fatalf("GET /static/js/app.js = %d %q", rec.Code, rec.Body.String())
		}

		swReq := httptest.NewRequest(http.MethodGet, "/sw.js", nil)
		swRec := httptest.NewRecorder()
		handler.ServeHTTP(swRec, swReq)
		if swRec.Code != http.StatusOK || !strings.Contains(swRec.Body.String(), "// sw") {
			t.Fatalf("GET /sw.js = %d %q", swRec.Code, swRec.Body.String())
		}
	})

	t.Run("serves /api/v3/ui/version with modules and stylesheets", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v3/ui/version", nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /api/v3/ui/version = %d %q", rec.Code, rec.Body.String())
		}
		if rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("Cache-Control = %q, want no-store", rec.Header().Get("Cache-Control"))
		}
		var payload struct {
			Version     string   `json:"version"`
			Stylesheets []string `json:"stylesheets"`
			Modules     []string `json:"modules"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
			t.Fatalf("decode ui/version: %v", err)
		}
		if payload.Version == "" {
			t.Fatal("expected non-empty ui version")
		}
		if len(payload.Modules) != 1 || payload.Modules[0] != "/static/js/app.js" {
			t.Fatalf("modules = %v, want [/static/js/app.js]", payload.Modules)
		}
	})

	t.Run("preserves 404 JSON envelope on unknown /api/v3/* routes", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v3/unknown-endpoint", nil)
		req.RemoteAddr = "127.0.0.1:1234"
		req.AddCookie(&http.Cookie{Name: "odea_interface", Value: cookieToken})
		req.Header.Set("X-Odea-Interface", "1")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404", rec.Code)
		}
		if !strings.Contains(rec.Header().Get("Content-Type"), "application/json") {
			t.Fatalf("Content-Type = %q, want application/json", rec.Header().Get("Content-Type"))
		}
		if strings.Contains(rec.Body.String(), "<title>Odea</title>") {
			t.Fatal("API route must never fall back to index.html")
		}
	})
}
