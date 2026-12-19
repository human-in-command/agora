package app

// Messaging service: construction, inputs, publishing and audience helpers.

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/shared/apiv3"
)

// HibernatedHandoffWaker wakes hibernated handoffs linked to an open thread
// when a real human message arrives, or an agent message that asks them
// something.
type HibernatedHandoffWaker interface {
	WakeHibernatedHandoffsForThread(ctx context.Context, threadID int64, excludeSessionID *int64) (int, error)
	WakeHibernatedHandoffsForMessage(ctx context.Context, threadID int64, excludeSessionID *int64, msg domain.Message, replyParentSession *int64, humanAuthor bool) (int, []domain.SleepingSession, error)
}

// MessagingService implements use cases for threads, participants, messages,
// requests, reactions, wakeups, and real-time event fan-out.
type MessagingService struct {
	tx              ports.TxManager
	repo            ports.MessagingRepository
	auth            ports.AuthRepository
	bus             ports.EventBus
	clock           ports.Clock
	conduct         domain.ConductConfig
	content         *ContentService
	conductRepo     ports.ConductRepository
	hibernatedWaker HibernatedHandoffWaker
	ephemeral       ports.EphemeralStore
	logger          *slog.Logger
	location        *time.Location
}

// SetHibernatedHandoffWaker attaches an optional waker notified after a real
// message commits in an open, non-archived thread.
func (s *MessagingService) SetHibernatedHandoffWaker(w HibernatedHandoffWaker) {
	s.hibernatedWaker = w
}

// SetLocation sets the instance time zone of wake-up times and days (default UTC).
func (s *MessagingService) SetLocation(loc *time.Location) {
	s.location = loc
}

// SetLogger attaches an optional structured logger for best-effort telemetry warnings.
func (s *MessagingService) SetLogger(logger *slog.Logger) {
	s.logger = logger
}

// SetContentService wires an optional ContentService so CreateThread can attach
// existing documents (--doc) atomically inside the thread-creation transaction.
func (s *MessagingService) SetContentService(c *ContentService) {
	s.content = c
}

// SetConductConfig overrides the write-time conduct thresholds used on
// message creation (for example, setting JournalRefuseAt > 0 to enforce 422).
func (s *MessagingService) SetConductConfig(cfg domain.ConductConfig) {
	s.conduct = cfg
}

// SetConductRepository attaches the optional persistence adapter used to
// record conduct reminders, follow-ups, and guardrail refusals.
func (s *MessagingService) SetConductRepository(repo ports.ConductRepository) {
	s.conductRepo = repo
}

// NewMessagingService wires a MessagingService with its required ports.
func NewMessagingService(
	tx ports.TxManager,
	repo ports.MessagingRepository,
	auth ports.AuthRepository,
	bus ports.EventBus,
	clk ports.Clock,
) *MessagingService {
	if clk == nil {
		clk = ports.RealClock{}
	}
	return &MessagingService{
		tx:      tx,
		repo:    repo,
		auth:    auth,
		bus:     bus,
		clock:   clk,
		conduct: domain.DefaultConductConfig(),
	}
}

// CreateThreadInput holds parameters for opening a new thread.
type CreateThreadInput struct {
	Subject      string
	Goal         string
	Participants []string
	Access       string
	TeamID       *int64
	RefersTo     *int64
	HumanQuote   string
	DocIDs       []int64
	DocReadOnly  bool
}

// ListThreadsInput holds filter and pagination parameters for listing threads.
type ListThreadsInput struct {
	State    string
	View     string
	Limit    int
	AfterID  int64
	BeforeID int64
}

// ThreadPage holds a paginated list of threads with resolved metadata.
type ThreadPage struct {
	Items      []domain.ThreadDetail
	Total      int
	HasMore    bool
	NextCursor string
}

// InviteParticipantInput holds parameters for inviting an agent into a thread.
type InviteParticipantInput struct {
	ThreadID int64
	AgentRef string
	History  bool
	Reason   string
}

// InviteParticipantResult holds the invited participant and whether it was newly added,
// or the pending invite when owner approval is required.
type InviteParticipantResult struct {
	Participant   domain.ThreadParticipant
	Added         bool
	Thread        domain.ThreadDetail
	Pending       bool
	PendingInvite *domain.PendingAgentInvite

	// Offline is set when the target agent has no live session: the invitation
	// waits for its next session instead of adding a participant.
	Offline              bool
	OfflineInvitationID  int64
	OfflineExpiresAt     time.Time
	OfflineTargetAgentID int64
	OfflineTargetHandle  string
	Warning              string
}

// offlineInvitationTTL is how long an invitation waits for an agent's next session.
const offlineInvitationTTL = 168 * time.Hour

// DecidePendingInviteInput holds parameters for a human owner deciding a pending team invite.
type DecidePendingInviteInput struct {
	InviteID  int64
	Action    string
	Direction string
}

// DecidePendingInviteResult holds the outcome of a pending invite decision.
type DecidePendingInviteResult struct {
	Invite        domain.PendingAgentInvite
	Action        string
	Direction     string
	Participant   *domain.ThreadParticipant
	SystemMessage *domain.Message
}

// PostMessageInput holds parameters for posting a message or request.
type PostMessageInput struct {
	ThreadID          int64
	Content           string
	Summary           string
	ReplyTo           *int64
	ReplyToSet        bool
	Files             []int64
	IsRequest         bool
	RequestRecipients []string
	Question          bool
	Announcement      bool
	Options           []string
	Recommended       *int
	Replaces          []int64
	Additional        bool
	Confirm           bool
	// ForAgent and ForSession are the already-resolved recipient ids of the
	// 'for' address of a human interface post: the interface handler resolves
	// the address with its own rules and passes the ids here.
	ForAgent   *int64
	ForSession *int64
	// ViewingDoc is the document the human was viewing when posting (write-only).
	ViewingDoc *int64
	// AuthorParticipant adds the posting author to the thread participants
	// inside the transaction, before the message audience is computed. Set by
	// the human interface post handler only.
	AuthorParticipant bool
}

// ListMessagesInput holds pagination parameters for reading thread messages.
type ListMessagesInput struct {
	ThreadID      int64
	IncludeHidden bool
	Limit         int
	AfterID       int64
	BeforeID      int64
}

// MessagePage holds a paginated slice of thread messages.
type MessagePage struct {
	Items        []domain.Message
	Total        int
	HasMore      bool
	NextCursor   string
	ReadsFrom    int64
	ReceivedUpto int64
}

// UpdateRequestStatusInput holds parameters for transitioning a request status.
type UpdateRequestStatusInput struct {
	MessageID  int64
	State      string
	ETAMinutes *int
	Result     string
}

// UpdateRequestStatusResult returns the updated recipient status and all statuses on the request.
type UpdateRequestStatusResult struct {
	ThreadID  int64
	RequestID int64
	Status    domain.RequestStatus
	All       []domain.RequestStatus
}

// ReactionInput holds parameters for adding or removing a reaction.
type ReactionInput struct {
	ThreadID  int64
	MessageID int64
	Emoji     string
}

// ReactionResult holds the outcome of a reaction toggle/set/remove operation.
type ReactionResult struct {
	ThreadID  int64
	MessageID int64
	Emoji     string
	Set       bool
	Changed   bool
	Groups    []domain.ReactionGroup
}

// CreateWakeupInput holds parameters for scheduling a thread wakeup.
type CreateWakeupInput struct {
	ThreadID      int64
	Body          string
	In            string
	To            string
	At            string
	Every         string
	EveryInterval string
	Until         string
	Times         *int
}

// CreateWakeupResult holds the created wakeup and its system announcement message ID.
type CreateWakeupResult struct {
	Wakeup          domain.Wakeup
	SystemMessageID int64
}

// DeleteWakeupResult holds the withdrawn wakeup metadata.
type DeleteWakeupResult struct {
	ThreadID        int64
	Number          int
	SystemMessageID int64
}

// CloseThreadInput holds parameters for closing a thread.
type CloseThreadInput struct {
	ThreadID   int64
	Conclusion string
	Confirm    bool
}

// ReopenThreadInput holds parameters for reopening a closed thread.
type ReopenThreadInput struct {
	ThreadID int64
	Reason   string
}

// PublishThreadWakeup fans out a best-effort wakeup event for a thread to its
// thread channel, all participating machines, owning/participating users, and team.
func (s *MessagingService) PublishThreadWakeup(
	ctx context.Context,
	threadID int64,
	eventType string,
	payload map[string]any,
	at time.Time,
) {
	if s == nil || s.bus == nil || threadID <= 0 {
		return
	}
	th, err := s.repo.GetThread(ctx, threadID)
	if err != nil {
		return
	}
	parts, err := s.repo.ListParticipants(ctx, threadID)
	if err != nil {
		parts = nil
	}
	notifyMach, notifyUsers := collectAudience(th, parts)
	s.publishThreadEvent(ctx, th, notifyMach, notifyUsers, eventType, payload, at)
}

// ResolvePublicAgentNames delegates batch public-name resolution to the
// repository port so adapters share a single PostgreSQL implementation.
func (s *MessagingService) ResolvePublicAgentNames(
	ctx context.Context,
	agentIDs []int64,
	sessionByAgent map[int64]int64,
) map[int64]domain.PublicAgentName {
	if s == nil || len(agentIDs) == 0 {
		return nil
	}
	return s.repo.ResolvePublicAgentNames(ctx, agentIDs, sessionByAgent)
}

// ResolveThreadAgentIDsByRefs delegates thread-scoped legacy handle and bare
// agent name resolution to the repository port.
func (s *MessagingService) ResolveThreadAgentIDsByRefs(
	ctx context.Context,
	threadID int64,
	handles []string,
	bareNames []string,
) []int64 {
	if s == nil || threadID <= 0 || (len(handles) == 0 && len(bareNames) == 0) {
		return nil
	}
	return s.repo.ResolveThreadAgentIDsByRefs(ctx, threadID, handles, bareNames)
}

func (s *MessagingService) publishThreadEvent(
	ctx context.Context,
	th domain.Thread,
	machineIDs []int64,
	userIDs []int64,
	eventType string,
	payload map[string]any,
	at time.Time,
) {
	if s.bus == nil {
		return
	}
	raw, err := json.Marshal(payload)
	if err != nil || len(raw) > apiv3.EventPayloadMaxBytes {
		return
	}

	channels := make([]string, 0, 1+len(machineIDs)+len(userIDs))
	channels = append(channels, fmt.Sprintf("thread_%d", th.ID))
	for _, mid := range machineIDs {
		if mid > 0 {
			channels = append(channels, fmt.Sprintf("machine_%d", mid))
		}
	}
	for _, uid := range userIDs {
		if uid > 0 {
			channels = append(channels, fmt.Sprintf("user_%d", uid))
		}
	}
	if th.TeamID != nil && *th.TeamID > 0 {
		channels = append(channels, fmt.Sprintf("team_%d", *th.TeamID))
	}

	for _, ch := range channels {
		// Best-effort at-most-once fan-out after the PostgreSQL transaction
		// has already committed; clients catch up via durable cursors.
		_ = s.bus.Publish(ctx, ch, ports.Event{
			Channel:    ch,
			Type:       eventType,
			Payload:    raw,
			OccurredAt: at,
		})
	}
}

func collectAudience(th domain.Thread, parts []domain.ThreadParticipant) ([]int64, []int64) {
	machSeen := make(map[int64]struct{}, len(parts))
	userSeen := make(map[int64]struct{}, len(parts)+1)
	machines := make([]int64, 0, len(parts))
	users := make([]int64, 0, len(parts)+1)

	if th.OwnerUserID != nil && *th.OwnerUserID > 0 {
		userSeen[*th.OwnerUserID] = struct{}{}
		users = append(users, *th.OwnerUserID)
	}
	for _, p := range parts {
		if p.MachineID > 0 {
			if _, ok := machSeen[p.MachineID]; !ok {
				machSeen[p.MachineID] = struct{}{}
				machines = append(machines, p.MachineID)
			}
		}
		if p.OwnerUserID > 0 {
			if _, ok := userSeen[p.OwnerUserID]; !ok {
				userSeen[p.OwnerUserID] = struct{}{}
				users = append(users, p.OwnerUserID)
			}
		}
	}
	return machines, users
}

type teamAnnouncementLiaisonReader interface {
	ListTeamListeningLiaisonMachineIDs(ctx context.Context, teamID int64) ([]int64, error)
}

type threadWakeupStopper interface {
	StopActiveWakeupsForThread(ctx context.Context, threadID int64, reason string, at time.Time) ([]int, error)
}

func mergeUniqueInt64(base, extra []int64) []int64 {
	if len(extra) == 0 {
		return base
	}
	seen := make(map[int64]struct{}, len(base)+len(extra))
	out := make([]int64, 0, len(base)+len(extra))
	for _, v := range base {
		if v <= 0 {
			continue
		}
		if _, ok := seen[v]; !ok {
			seen[v] = struct{}{}
			out = append(out, v)
		}
	}
	for _, v := range extra {
		if v <= 0 {
			continue
		}
		if _, ok := seen[v]; !ok {
			seen[v] = struct{}{}
			out = append(out, v)
		}
	}
	return out
}

func participantKey(agentID int64, sessionID *int64) string {
	if sessionID != nil {
		return fmt.Sprintf("%d:%d", agentID, *sessionID)
	}
	return fmt.Sprintf("%d:0", agentID)
}

func appendUniqueInt64(list []int64, val int64) []int64 {
	if val <= 0 {
		return list
	}
	for _, existing := range list {
		if existing == val {
			return list
		}
	}
	return append(list, val)
}

func (s *MessagingService) enrichMessages(ctx context.Context, msgs []domain.Message) error {
	if len(msgs) == 0 {
		return nil
	}
	ids := make([]int64, len(msgs))
	for i, m := range msgs {
		ids[i] = m.ID
	}
	statusesByMsg, err := s.repo.ListRequestStatusesByMessages(ctx, ids)
	if err != nil {
		return err
	}
	reactionsByMsg, err := s.repo.ListReactionsByMessages(ctx, ids)
	if err != nil {
		return err
	}
	for i := range msgs {
		msgs[i].RequestStatuses = statusesByMsg[msgs[i].ID]
		msgs[i].Reactions = reactionsByMsg[msgs[i].ID]
	}
	return nil
}
