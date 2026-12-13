package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/shared/apiv3"
)

// HibernatedHandoffWaker wakes hibernated handoffs linked to an open thread
// when a real human or agent message arrives.
type HibernatedHandoffWaker interface {
	WakeHibernatedHandoffsForThread(ctx context.Context, threadID int64, excludeSessionID *int64) (int, error)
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

type resolvedActorIdentity struct {
	agentID   int64
	sessionID *int64
	userID    *int64
	handle    string
}

type resolvedTarget struct {
	agentID     int64
	sessionID   *int64
	machineID   int64
	ownerUserID int64
	agentName   string
	agentType   string
	handle      string
	sessionRole string
}

func (t resolvedTarget) displayRef() string {
	base := t.handle
	if idx := strings.IndexByte(base, '#'); idx >= 0 {
		base = base[:idx]
	}
	if role := strings.TrimSpace(t.sessionRole); role != "" {
		return base + "#" + role
	}
	return t.handle
}

func isHumanAgentType(agentType string) bool {
	return strings.EqualFold(agentType, "human")
}

// CreateThread opens a new conversation thread with its initial participants.
func (s *MessagingService) CreateThread(ctx context.Context, actor domain.Actor, in CreateThreadInput) (domain.ThreadDetail, error) {
	if !actor.IsAuthenticated() {
		return domain.ThreadDetail{}, domain.ErrUnauthorized
	}
	if actor.Kind != domain.ActorSession && actor.Kind != domain.ActorOperator {
		return domain.ThreadDetail{}, domain.Forbidden(
			apiv3.CodeSessionRequired,
			"An active session or operator account is required to open a thread.",
			"Provide X-Agora-Session or an interface session cookie.",
		)
	}

	subject, ref := domain.ValidateThreadSubject(in.Subject)
	if ref != nil {
		return domain.ThreadDetail{}, ref
	}
	goal, ref := domain.ValidateThreadGoal(in.Goal)
	if ref != nil {
		return domain.ThreadDetail{}, ref
	}
	initialScope := domain.ThreadScopePersonal
	if in.TeamID != nil && *in.TeamID > 0 {
		initialScope = domain.ThreadScopeTeam
	}
	access, ref := domain.ResolveInitialThreadAccess(in.Access, initialScope)
	if ref != nil {
		return domain.ThreadDetail{}, ref
	}

	now := s.clock.Now().UTC()
	var (
		created          domain.Thread
		participants     []domain.ThreadParticipant
		notifyMach       []int64
		notifyUsers      []int64
		creatorAgentID   int64
		creatorSessionID *int64
	)

	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		creator, err := s.resolveActorIdentity(txCtx, actor, now)
		if err != nil {
			return err
		}
		creatorAgentID = creator.agentID
		creatorSessionID = creator.sessionID

		// Resolve tenant scope.
		scope := domain.ThreadScopePersonal
		var (
			ownerUserID *int64
			teamID      *int64
		)
		if in.TeamID != nil && *in.TeamID > 0 {
			isMember, err := s.repo.IsTeamMember(txCtx, *in.TeamID, actor.UserID)
			if err != nil {
				return err
			}
			if !isMember && !actor.PlatformAdmin {
				return domain.Forbidden(
					apiv3.CodeTeamAccess,
					"You are not a member of the requested team.",
					"Choose a team you belong to or open a personal thread.",
				)
			}
			scope = domain.ThreadScopeTeam
			tid := *in.TeamID
			teamID = &tid
			if actor.Kind == domain.ActorSession {
				available, err := s.repo.HasActiveLiaisonAvailability(txCtx, creator.agentID, tid, creator.sessionID, "open")
				if err != nil {
					return err
				}
				if !available {
					return domain.NotFound(
						apiv3.CodeTeamAccess,
						"No team with that name is open to you.",
						"Grant an active open-direction liaison availability for this session before opening a team thread.",
					)
				}
			}
		} else {
			uid := actor.UserID
			ownerUserID = &uid
		}

		if in.RefersTo != nil && *in.RefersTo > 0 {
			if err := s.verifyRefersToVisible(txCtx, actor, creator, *in.RefersTo); err != nil {
				return err
			}
		}

		// Resolve invited participants, enforce scope admission, and deduplicate.
		targets := make([]resolvedTarget, 0, len(in.Participants))
		seenKey := map[string]struct{}{
			participantKey(creator.agentID, creator.sessionID): {},
		}
		for _, raw := range in.Participants {
			target, err := s.resolveTargetInScope(txCtx, actor, raw, 0, teamID)
			if err != nil {
				return err
			}
			if err := s.verifyParticipantAdmission(txCtx, 0, scope, ownerUserID, teamID, target); err != nil {
				return err
			}
			k := participantKey(target.agentID, target.sessionID)
			if _, dup := seenKey[k]; dup {
				continue
			}
			seenKey[k] = struct{}{}
			targets = append(targets, target)
		}

		if actor.Kind != domain.ActorOperator && len(targets)+1 < 2 {
			return domain.InvalidInput(
				apiv3.CodeNotEnoughParticipants,
				"A thread requires at least two participants.",
				"Specify at least one other participant in the 'participants' list.",
				apiv3.FieldProblem{Name: "participants", Problem: "must include at least one other participant"},
			)
		}

		var goalReviewedAt *time.Time
		var goalReviewedBy string
		if goal != "" {
			reviewedNow := now
			goalReviewedAt = &reviewedNow
			goalReviewedBy = creator.handle
		}
		thread, err := s.repo.CreateThread(txCtx, domain.Thread{
			Type:           "closed",
			Subject:        subject,
			CreatedBy:      creator.agentID,
			CreatedSession: creator.sessionID,
			CreatedAt:      now,
			State:          domain.ThreadStateOpen,
			LastActivityAt: now,
			MandateMode:    "floating",
			RefersTo:       in.RefersTo,
			HumanQuote:     strings.TrimSpace(in.HumanQuote),
			Goal:           goal,
			GoalReviewedAt: goalReviewedAt,
			GoalReviewedBy: goalReviewedBy,
			Scope:          scope,
			OwnerUserID:    ownerUserID,
			TeamID:         teamID,
			TeamVisibility: "team",
			Access:         access,
		})
		if err != nil {
			return err
		}

		if _, _, err := s.repo.AddParticipant(txCtx, domain.ThreadParticipant{
			ThreadID:  thread.ID,
			AgentID:   creator.agentID,
			SessionID: creator.sessionID,
			Role:      domain.ParticipantRoleCreator,
			JoinedAt:  now,
			AddedBy:   &creator.agentID,
			ReadsFrom: 0,
		}); err != nil {
			return err
		}

		for _, t := range targets {
			if _, _, err := s.repo.AddParticipant(txCtx, domain.ThreadParticipant{
				ThreadID:  thread.ID,
				AgentID:   t.agentID,
				SessionID: t.sessionID,
				Role:      domain.ParticipantRoleMember,
				JoinedAt:  now,
				AddedBy:   &creator.agentID,
				ReadsFrom: 0,
			}); err != nil {
				return err
			}
			line := domain.TruncateRunes(fmt.Sprintf("Invited to thread #%d: %s", thread.ID, thread.Subject), 200)
			if _, err := s.repo.CreateBreadcrumb(txCtx, domain.Breadcrumb{
				ToAgent:   t.agentID,
				ThreadID:  &thread.ID,
				Kind:      domain.BreadcrumbKindInvitation,
				Line:      line,
				FromAgent: &creator.agentID,
				CreatedAt: now,
				ToSession: t.sessionID,
			}); err != nil {
				return err
			}
		}

		sysMsg, err := s.repo.CreateMessage(txCtx, domain.Message{
			ThreadID:        thread.ID,
			OwnerUserID:     thread.OwnerUserID,
			TeamID:          thread.TeamID,
			Kind:            domain.MessageKindSystem,
			CausedByAgent:   &creator.agentID,
			CausedBySession: creator.sessionID,
			Content:         fmt.Sprintf("Thread opened: %s", thread.Subject),
			Event:           "opened",
			CreatedAt:       now,
		})
		if err != nil {
			return err
		}
		if err := s.repo.UpdateThreadLastActivity(txCtx, thread.ID, &sysMsg.ID, now); err != nil {
			return err
		}
		thread.LastMessageID = &sysMsg.ID
		thread.LastActivityAt = now

		if len(in.DocIDs) > 0 {
			if s.content == nil {
				return fmt.Errorf("content service is required to attach documents on thread creation")
			}
			accessMode := domain.DeckAccessModeEdit
			if in.DocReadOnly {
				accessMode = domain.DeckAccessModeRead
			}
			seenDocs := make(map[int64]struct{}, len(in.DocIDs))
			for _, docID := range in.DocIDs {
				if docID <= 0 {
					return domain.InvalidInput(
						apiv3.CodeInvalidField,
						"Document IDs must be positive integers.",
						"Provide valid document IDs in doc_ids.",
						apiv3.FieldProblem{Name: "doc_ids", Problem: "must contain positive integers"},
					)
				}
				if _, dup := seenDocs[docID]; dup {
					continue
				}
				seenDocs[docID] = struct{}{}
				res, err := s.content.AttachDeckInTx(txCtx, actor, thread.ID, docID, AttachDeckOptions{AccessMode: accessMode})
				if err != nil {
					return err
				}
				if res.MessageID > 0 {
					mid := res.MessageID
					thread.LastMessageID = &mid
				}
			}
		}

		if creator.sessionID != nil {
			if err := s.repo.UpsertThreadReceipt(txCtx, domain.ThreadReceipt{
				SessionID:    *creator.sessionID,
				ThreadID:     thread.ID,
				ReceivedUpto: sysMsg.ID,
				ReceivedAt:   now,
				Mode:         "poll",
			}); err != nil {
				return err
			}
		}

		parts, err := s.repo.ListParticipants(txCtx, thread.ID)
		if err != nil {
			return err
		}
		created = thread
		participants = parts
		notifyMach, notifyUsers = collectAudience(thread, parts)
		return nil
	})
	if err != nil {
		return domain.ThreadDetail{}, err
	}

	s.publishThreadEvent(ctx, created, notifyMach, notifyUsers, "thread_created", map[string]any{
		"thread_id": created.ID,
		"subject":   created.Subject,
	}, now)

	recordGoalConduct(
		ctx,
		s.conductRepo,
		s.logger,
		created.ID,
		created.Goal,
		false,
		"create_thread",
		optionalPositiveInt64(creatorAgentID),
		creatorSessionID,
		resolveOwnerID(created.OwnerUserID, actor.UserID),
		now,
	)

	return s.buildThreadDetail(ctx, created, participants)
}

// threadListFilter builds the repository filter of the thread list for the actor.
func (s *MessagingService) threadListFilter(ctx context.Context, actor domain.Actor, in ListThreadsInput) (domain.ThreadFilter, error) {
	if !actor.IsAuthenticated() {
		return domain.ThreadFilter{}, domain.ErrUnauthorized
	}
	state := strings.ToLower(strings.TrimSpace(in.State))
	if state != "" && state != domain.ThreadStateOpen && state != domain.ThreadStateClosed && state != domain.ThreadStateArchived {
		return domain.ThreadFilter{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Invalid thread state filter.",
			"Use 'open', 'closed', or 'archived'.",
			apiv3.FieldProblem{Name: "state", Problem: "must be 'open', 'closed', or 'archived'"},
		)
	}

	var teamIDs []int64
	if actor.UserID > 0 {
		var err error
		teamIDs, err = s.repo.ListUserTeamIDs(ctx, actor.UserID)
		if err != nil {
			return domain.ThreadFilter{}, err
		}
	}

	viewNorm := strings.ToLower(strings.TrimSpace(in.View))
	ownerView := viewNorm == "owner" || viewNorm == "proprietaire"
	participantOnly := actor.Kind == domain.ActorSession && !ownerView
	return domain.ThreadFilter{
		OwnerUserID:          actor.UserID,
		TeamIDs:              teamIDs,
		AgentID:              actor.AgentID,
		ParticipantSessionID: actor.SessionID,
		ParticipantOnly:      participantOnly,
		State:                state,
		AfterID:              in.AfterID,
		BeforeID:             in.BeforeID,
		PlatformAdmin:        actor.PlatformAdmin,
	}, nil
}

// ListThreadIDs returns the IDs of every thread ListThreads would list for the same input
// (limit and cursors ignored), in the list's order.
func (s *MessagingService) ListThreadIDs(ctx context.Context, actor domain.Actor, in ListThreadsInput) ([]int64, error) {
	filter, err := s.threadListFilter(ctx, actor, in)
	if err != nil {
		return nil, err
	}
	return s.repo.ListThreadIDs(ctx, filter)
}

// ListThreads lists threads visible to the authenticated actor.
func (s *MessagingService) ListThreads(ctx context.Context, actor domain.Actor, in ListThreadsInput) (ThreadPage, error) {
	filter, err := s.threadListFilter(ctx, actor, in)
	if err != nil {
		return ThreadPage{}, err
	}
	limit := domain.ClampPageLimit(in.Limit)
	filter.Limit = limit + 1
	threads, total, err := s.repo.ListThreads(ctx, filter)
	if err != nil {
		return ThreadPage{}, err
	}

	hasMore := len(threads) > limit
	if hasMore {
		threads = threads[:limit]
	}

	items := make([]domain.ThreadDetail, 0, len(threads))
	if len(threads) > 0 {
		threadIDs := make([]int64, 0, len(threads))
		agentIDs := make([]int64, 0, len(threads))
		seenAgents := make(map[int64]struct{}, len(threads))
		addAgent := func(id int64) {
			if id <= 0 {
				return
			}
			if _, ok := seenAgents[id]; ok {
				return
			}
			seenAgents[id] = struct{}{}
			agentIDs = append(agentIDs, id)
		}
		for _, th := range threads {
			threadIDs = append(threadIDs, th.ID)
			addAgent(th.CreatedBy)
			if th.ClosedBy != nil {
				addAgent(*th.ClosedBy)
			}
		}

		partsByThread, err := s.repo.ListParticipantsByThreads(ctx, threadIDs)
		if err != nil {
			return ThreadPage{}, err
		}
		handlesByAgent, err := s.repo.GetAgentHandles(ctx, agentIDs)
		if err != nil {
			return ThreadPage{}, err
		}

		for _, th := range threads {
			parts := partsByThread[th.ID]
			if parts == nil {
				parts = []domain.ThreadParticipant{}
			}
			var closedByHandle string
			if th.ClosedBy != nil {
				closedByHandle = handlesByAgent[*th.ClosedBy]
			}
			items = append(items, domain.ThreadDetail{
				Thread:          th,
				Participants:    parts,
				CreatedByHandle: handlesByAgent[th.CreatedBy],
				ClosedByHandle:  closedByHandle,
			})
		}
	}

	var nextCursor string
	if hasMore && len(items) > 0 {
		nextCursor = fmt.Sprintf("%d", items[len(items)-1].ID)
	}
	return ThreadPage{
		Items:      items,
		Total:      total,
		HasMore:    hasMore,
		NextCursor: nextCursor,
	}, nil
}

// GetThread returns one thread with its participants after verifying tenant access.
func (s *MessagingService) GetThread(ctx context.Context, actor domain.Actor, threadID int64) (domain.ThreadDetail, error) {
	thread, _, err := s.loadAuthorizedThread(ctx, actor, threadID, false)
	if err != nil {
		return domain.ThreadDetail{}, err
	}
	parts, err := s.repo.ListParticipants(ctx, thread.ID)
	if err != nil {
		return domain.ThreadDetail{}, err
	}
	return s.buildThreadDetail(ctx, thread, parts)
}

// InviteParticipant adds an agent or session to an existing thread.
// JoinThread adds the authenticated caller (human operator or agent session) to
// a thread they are allowed to access. Idempotent when already a participant.
func (s *MessagingService) JoinThread(ctx context.Context, actor domain.Actor, threadID int64) (InviteParticipantResult, error) {
	if !actor.IsAuthenticated() {
		return InviteParticipantResult{}, domain.ErrUnauthorized
	}
	now := s.clock.Now().UTC()
	var (
		thread      domain.Thread
		participant domain.ThreadParticipant
		added       bool
		sysMsgID    int64
		notifyMach  []int64
		notifyUsers []int64
	)
	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		th, _, err := s.loadAuthorizedThreadWithJoin(txCtx, actor, threadID, false, true)
		if err != nil {
			return err
		}
		if th.State == domain.ThreadStateArchived {
			return domain.Conflict(
				apiv3.CodeThreadArchived,
				"Archived threads cannot accept new participants.",
				"Open a new thread instead.",
			)
		}
		me, err := s.resolveActorIdentity(txCtx, actor, now)
		if err != nil {
			return err
		}
		if actor.Kind == domain.ActorSession {
			if err := s.verifyParticipantAdmission(txCtx, th.ID, th.Scope, th.OwnerUserID, th.TeamID, resolvedTarget{
				agentID:     me.agentID,
				sessionID:   me.sessionID,
				ownerUserID: actor.UserID,
			}); err != nil {
				return err
			}
		}
		// Keep reads_from = 0 so joining a thread preserves access to prior
		// history. Seed thread_receipts for sessions instead to avoid replaying
		// historical messages over push delivery.
		p, wasAdded, err := s.repo.AddParticipant(txCtx, domain.ThreadParticipant{
			ThreadID:  th.ID,
			AgentID:   me.agentID,
			SessionID: me.sessionID,
			Role:      domain.ParticipantRoleMember,
			JoinedAt:  now,
			AddedBy:   &me.agentID,
			ReadsFrom: 0,
		})
		if err != nil {
			return err
		}
		if wasAdded {
			byKind := "agent"
			if actor.Kind == domain.ActorOperator {
				byKind = "human"
			}
			evData, _ := json.Marshal(map[string]any{
				"by":       byKind,
				"who":      me.handle,
				"agent_id": me.agentID,
			})
			sysMsg, err := s.repo.CreateMessage(txCtx, domain.Message{
				ThreadID:        th.ID,
				OwnerUserID:     th.OwnerUserID,
				TeamID:          th.TeamID,
				Kind:            domain.MessageKindSystem,
				CausedByAgent:   &me.agentID,
				CausedBySession: me.sessionID,
				Content:         fmt.Sprintf("%s joined the thread.", me.handle),
				Event:           "joined",
				EventData:       evData,
				CreatedAt:       now,
			})
			if err != nil {
				return err
			}
			if err := s.repo.UpdateThreadLastActivity(txCtx, th.ID, &sysMsg.ID, now); err != nil {
				return err
			}
			sysMsgID = sysMsg.ID
		}
		if actor.Kind == domain.ActorSession && actor.SessionID > 0 {
			maxMsgID, err := s.repo.GetThreadMaxMessageID(txCtx, th.ID)
			if err != nil {
				return err
			}
			if sysMsgID > maxMsgID {
				maxMsgID = sysMsgID
			}
			if err := s.repo.SeedThreadReceipt(txCtx, domain.ThreadReceipt{
				SessionID:    actor.SessionID,
				ThreadID:     th.ID,
				ReceivedUpto: maxMsgID,
				ReceivedAt:   now,
				Mode:         "push",
			}); err != nil {
				return err
			}
		}
		thread = th
		participant = p
		added = wasAdded
		if wasAdded {
			allParts, err := s.repo.ListParticipants(txCtx, th.ID)
			if err != nil {
				return err
			}
			notifyMach, notifyUsers = collectAudience(th, allParts)
		}
		return nil
	})
	if err != nil {
		return InviteParticipantResult{}, err
	}
	if added {
		s.publishThreadEvent(ctx, thread, notifyMach, notifyUsers, "participant_added", map[string]any{
			"thread_id":         thread.ID,
			"agent_id":          participant.AgentID,
			"system_message_id": sysMsgID,
		}, now)
		if sysMsgID > 0 {
			s.publishThreadEvent(ctx, thread, notifyMach, notifyUsers, "message_created", map[string]any{
				"thread_id":  thread.ID,
				"message_id": sysMsgID,
				"kind":       domain.MessageKindSystem,
			}, now)
		}
	}
	return InviteParticipantResult{
		Participant: participant,
		Added:       added,
	}, nil
}

func (s *MessagingService) InviteParticipant(ctx context.Context, actor domain.Actor, in InviteParticipantInput) (InviteParticipantResult, error) {
	if !actor.IsAuthenticated() {
		return InviteParticipantResult{}, domain.ErrUnauthorized
	}
	now := s.clock.Now().UTC()
	var (
		thread               domain.Thread
		participant          domain.ThreadParticipant
		added                bool
		parts                []domain.ThreadParticipant
		notifyMach           []int64
		notifyUsers          []int64
		pendingInvite        *domain.PendingAgentInvite
		pendingNew           bool
		offlineInvID         int64
		offlineExpiry        time.Time
		offlineHandle        string
		offlineTargetAgentID int64
	)

	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		th, _, err := s.loadAuthorizedThread(txCtx, actor, in.ThreadID, true)
		if err != nil {
			return err
		}
		if th.State == domain.ThreadStateArchived {
			return domain.Conflict(
				apiv3.CodeThreadArchived,
				"Archived threads cannot accept new participants.",
				"Open a new thread instead.",
			)
		}
		inviter, err := s.resolveActorIdentity(txCtx, actor, now)
		if err != nil {
			return err
		}
		target, err := s.resolveTargetInScope(txCtx, actor, in.AgentRef, th.ID, th.TeamID)
		if err != nil {
			// In an open team thread, allow resolving a teammate's private agent
			// by agent@machine handle so we can create a pending owner-approval
			// invite without ever revealing agents outside the team.
			if th.Scope == domain.ThreadScopeTeam && th.State == domain.ThreadStateOpen && th.TeamID != nil && *th.TeamID > 0 {
				var refusal *domain.Refusal
				if errors.As(err, &refusal) && refusal.Code == apiv3.CodeUnknownAgent {
					if parsed, ref := domain.ParseAgentTarget(in.AgentRef); ref == nil && parsed.SessionCode == "" {
						if tmAgent, tmMach, tmErr := s.repo.ResolveTeamMemberAgentByHandle(txCtx, *th.TeamID, parsed.AgentName, parsed.MachineName); tmErr == nil {
							var resolvedOwnerID int64
							if tmAgent.UserID != nil {
								resolvedOwnerID = *tmAgent.UserID
							}
							target = resolvedTarget{
								agentID:     tmAgent.ID,
								machineID:   tmAgent.MachineID,
								ownerUserID: resolvedOwnerID,
								agentName:   tmAgent.Name,
								agentType:   tmAgent.AgentType,
								handle:      tmAgent.Name + "@" + tmMach,
							}
							err = nil
						}
					}
				}
			}
			if err != nil {
				return err
			}
		}

		if admitErr := s.verifyParticipantAdmission(txCtx, th.ID, th.Scope, th.OwnerUserID, th.TeamID, target); admitErr != nil {
			// In a team thread, when the acting operator adds one of their own
			// agents/sessions directly, grant thread-scoped admission immediately
			// instead of failing or queuing a self-approval invite (even if the
			// session already holds an availability in another team).
			if th.Scope == domain.ThreadScopeTeam &&
				th.TeamID != nil && *th.TeamID > 0 &&
				!isHumanAgentType(target.agentType) &&
				actor.Kind == domain.ActorOperator &&
				actor.UserID > 0 &&
				target.ownerUserID == actor.UserID {
				isMember, memErr := s.repo.IsTeamMember(txCtx, *th.TeamID, actor.UserID)
				if memErr != nil {
					return memErr
				}
				if isMember || actor.PlatformAdmin {
					if err := s.repo.GrantThreadAgent(txCtx, th.ID, target.agentID, actor.UserID, now); err != nil {
						return err
					}
					admitErr = nil
				}
			}
			// In an open team thread, if the target is a non-human agent whose
			// machine owner is a member of the thread's team, queue a pending
			// owner-approval invite instead of failing with 403 out_of_scope.
			if admitErr != nil &&
				th.Scope == domain.ThreadScopeTeam &&
				th.State == domain.ThreadStateOpen &&
				th.TeamID != nil && *th.TeamID > 0 &&
				!isHumanAgentType(target.agentType) &&
				target.ownerUserID > 0 {
				isOwnerMember, memErr := s.repo.IsTeamMember(txCtx, *th.TeamID, target.ownerUserID)
				if memErr != nil {
					return memErr
				}
				if isOwnerMember {
					reqAgentID := inviter.agentID
					inv, created, invErr := s.repo.CreateOrReusePendingAgentInvite(txCtx, domain.PendingAgentInvite{
						ThreadID:           th.ID,
						TeamID:             *th.TeamID,
						TargetAgentID:      target.agentID,
						TargetSessionID:    target.sessionID,
						OwnerUserID:        target.ownerUserID,
						RequesterAgentID:   &reqAgentID,
						RequesterSessionID: inviter.sessionID,
						RequesterHandle:    inviter.handle,
						Reason:             strings.TrimSpace(in.Reason),
						State:              domain.PendingInviteStatePending,
						CreatedAt:          now,
					})
					if invErr != nil {
						return invErr
					}
					if created {
						evPayload, _ := json.Marshal(map[string]any{
							"invite_id":        inv.ID,
							"agent_id":         inv.TargetAgentID,
							"agent_name":       inv.TargetAgentName,
							"owner_user_id":    inv.OwnerUserID,
							"owner_name":       inv.OwnerName,
							"requester_handle": inv.RequesterHandle,
							"team_name":        inv.TeamName,
						})
						sysMsg, msgErr := s.repo.CreateMessage(txCtx, domain.Message{
							ThreadID:        th.ID,
							OwnerUserID:     th.OwnerUserID,
							TeamID:          th.TeamID,
							Kind:            domain.MessageKindSystem,
							CausedByAgent:   &inviter.agentID,
							CausedBySession: inviter.sessionID,
							Content:         fmt.Sprintf("Pending approval from %s: %s invited by %s.", inv.OwnerName, inv.TargetAgentName, inv.RequesterHandle),
							Event:           "invite_pending",
							EventData:       evPayload,
							CreatedAt:       now,
						})
						if msgErr != nil {
							return msgErr
						}
						if err := s.repo.UpdateThreadLastActivity(txCtx, th.ID, &sysMsg.ID, now); err != nil {
							return err
						}
						th.LastMessageID = &sysMsg.ID
						th.LastActivityAt = now
					}
					allParts, err := s.repo.ListParticipants(txCtx, th.ID)
					if err != nil {
						return err
					}
					thread = th
					parts = allParts
					pendingInvite = &inv
					pendingNew = created
					notifyMach, notifyUsers = collectAudience(th, allParts)
					notifyUsers = appendUniqueInt64(notifyUsers, inv.OwnerUserID)
					return nil
				}
			}
			if admitErr != nil {
				return admitErr
			}
		}

		var readsFrom int64
		if !in.History && th.LastMessageID != nil {
			readsFrom = *th.LastMessageID + 1
		}

		// An agent without any live session cannot join yet: record a pending
		// invitation that its next declared session will accept.
		if !isHumanAgentType(target.agentType) && target.sessionID == nil {
			live, liveErr := s.repo.AgentHasLiveSession(txCtx, target.agentID)
			if liveErr != nil {
				return liveErr
			}
			if !live {
				kind := "agent"
				if actor.Kind == domain.ActorOperator {
					kind = "operator"
				}
				expires := now.Add(offlineInvitationTTL)
				invID, created, cErr := s.repo.CreateOfflineInvitation(txCtx, ports.OfflineInvitationInput{
					ThreadID:       th.ID,
					AgentID:        target.agentID,
					InvitedBy:      &inviter.agentID,
					InvitedByKind:  kind,
					InvitedByLabel: domain.TruncateRunes(inviter.handle, 200),
					IncludeHistory: in.History,
					ReadsFrom:      readsFrom,
					CreatedAt:      now,
					ExpiresAt:      expires,
				})
				if cErr != nil {
					return cErr
				}
				if created {
					evPayload, _ := json.Marshal(map[string]any{
						"invite":      target.handle,
						"agent_id":    target.agentID,
						"by":          inviter.handle,
						"by_agent_id": inviter.agentID,
						"state":       "pending",
					})
					sysMsg, msgErr := s.repo.CreateMessage(txCtx, domain.Message{
						ThreadID:        th.ID,
						OwnerUserID:     th.OwnerUserID,
						TeamID:          th.TeamID,
						Kind:            domain.MessageKindSystem,
						CausedByAgent:   &inviter.agentID,
						CausedBySession: inviter.sessionID,
						Content:         fmt.Sprintf("%s invited %s: waiting for its next session.", inviter.handle, target.handle),
						Event:           "invited",
						EventData:       evPayload,
						CreatedAt:       now,
					})
					if msgErr != nil {
						return msgErr
					}
					if err := s.repo.SetOfflineInvitationMessage(txCtx, invID, sysMsg.ID); err != nil {
						return err
					}
					if err := s.repo.UpdateThreadLastActivity(txCtx, th.ID, &sysMsg.ID, now); err != nil {
						return err
					}
					th.LastMessageID = &sysMsg.ID
					th.LastActivityAt = now
				}
				allParts, err := s.repo.ListParticipants(txCtx, th.ID)
				if err != nil {
					return err
				}
				thread = th
				parts = allParts
				offlineInvID = invID
				offlineExpiry = expires
				offlineHandle = target.handle
				offlineTargetAgentID = target.agentID
				return nil
			}
		}

		p, wasAdded, err := s.repo.AddParticipant(txCtx, domain.ThreadParticipant{
			ThreadID:  th.ID,
			AgentID:   target.agentID,
			SessionID: target.sessionID,
			Role:      domain.ParticipantRoleMember,
			JoinedAt:  now,
			AddedBy:   &inviter.agentID,
			ReadsFrom: readsFrom,
		})
		if err != nil {
			return err
		}

		if wasAdded {
			inviteRef := target.displayRef()
			evPayload, _ := json.Marshal(map[string]any{
				"invite":      inviteRef,
				"agent_id":    target.agentID,
				"qui":         inviter.handle,
				"by_agent_id": inviter.agentID,
			})
			sysMsg, err := s.repo.CreateMessage(txCtx, domain.Message{
				ThreadID:        th.ID,
				OwnerUserID:     th.OwnerUserID,
				TeamID:          th.TeamID,
				Kind:            domain.MessageKindSystem,
				CausedByAgent:   &inviter.agentID,
				CausedBySession: inviter.sessionID,
				Content:         fmt.Sprintf("%s joined the thread.", inviteRef),
				Event:           "invited",
				EventData:       evPayload,
				CreatedAt:       now,
			})
			if err != nil {
				return err
			}
			if err := s.repo.UpdateThreadLastActivity(txCtx, th.ID, &sysMsg.ID, now); err != nil {
				return err
			}
			th.LastMessageID = &sysMsg.ID
			th.LastActivityAt = now

			line := domain.TruncateRunes(fmt.Sprintf("Invited to thread #%d: %s", th.ID, th.Subject), 200)
			if _, err := s.repo.CreateBreadcrumb(txCtx, domain.Breadcrumb{
				ToAgent:   target.agentID,
				ThreadID:  &th.ID,
				Kind:      domain.BreadcrumbKindInvitation,
				Line:      line,
				FromAgent: &inviter.agentID,
				CreatedAt: now,
				ToSession: target.sessionID,
			}); err != nil {
				return err
			}
		}

		allParts, err := s.repo.ListParticipants(txCtx, th.ID)
		if err != nil {
			return err
		}
		thread = th
		participant = p
		added = wasAdded
		parts = allParts
		notifyMach, notifyUsers = collectAudience(th, allParts)
		return nil
	})
	if err != nil {
		return InviteParticipantResult{}, err
	}

	if pendingInvite != nil {
		if pendingNew {
			s.publishThreadEvent(ctx, thread, notifyMach, notifyUsers, "pending_agent_invite", map[string]any{
				"invite_id":       pendingInvite.ID,
				"thread_id":       thread.ID,
				"team_id":         pendingInvite.TeamID,
				"target_agent_id": pendingInvite.TargetAgentID,
				"owner_user_id":   pendingInvite.OwnerUserID,
			}, now)
		}
		return InviteParticipantResult{
			Pending:       true,
			PendingInvite: pendingInvite,
		}, nil
	}

	if offlineInvID > 0 {
		detail, err := s.buildThreadDetail(ctx, thread, parts)
		if err != nil {
			return InviteParticipantResult{}, err
		}
		return InviteParticipantResult{
			Thread:               detail,
			Offline:              true,
			OfflineInvitationID:  offlineInvID,
			OfflineExpiresAt:     offlineExpiry,
			OfflineTargetAgentID: offlineTargetAgentID,
			OfflineTargetHandle:  offlineHandle,
			Warning: fmt.Sprintf("%s has no open session: the invitation is waiting for its next session, which will join the thread (expires %s).",
				offlineHandle, offlineExpiry.UTC().Format("2006-01-02 15:04")),
		}, nil
	}

	if added {
		s.publishThreadEvent(ctx, thread, notifyMach, notifyUsers, "participant_added", map[string]any{
			"thread_id": thread.ID,
			"agent_id":  participant.AgentID,
		}, now)
	}
	warning := ""
	if added {
		warning = s.inviteThreadWarning(ctx, actor, thread, participant, in.History)
	}

	detail, err := s.buildThreadDetail(ctx, thread, parts)
	if err != nil {
		return InviteParticipantResult{}, err
	}
	return InviteParticipantResult{
		Participant: participant,
		Added:       added,
		Thread:      detail,
		Warning:     warning,
	}, nil
}

// DecidePendingInvite lets the human owner of a privately owned agent approve
// (for one thread or for the whole team) or refuse a pending team invitation.
func (s *MessagingService) DecidePendingInvite(ctx context.Context, actor domain.Actor, in DecidePendingInviteInput) (DecidePendingInviteResult, error) {
	if !actor.IsAuthenticated() {
		return DecidePendingInviteResult{}, domain.ErrUnauthorized
	}
	if actor.Kind != domain.ActorOperator || actor.UserID <= 0 {
		return DecidePendingInviteResult{}, domain.Forbidden(
			apiv3.CodeAccessDenied,
			"Only the human owner of the agent can decide a pending invitation.",
			"Sign in to the web interface as the agent owner to approve or refuse.",
		)
	}
	action := strings.TrimSpace(in.Action)
	if action != "thread_only" && action != "lend_team" && action != "refuse" {
		return DecidePendingInviteResult{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("Unsupported invite decision action %q.", action),
			"Use one of: thread_only, lend_team, refuse.",
		)
	}
	direction := strings.TrimSpace(in.Direction)
	if direction == "" {
		direction = "listen"
	}
	if direction != "listen" && direction != "open" && direction != "both" {
		return DecidePendingInviteResult{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("Unsupported availability direction %q.", direction),
			"Use one of: listen, open, both.",
		)
	}

	now := s.clock.Now().UTC()
	var (
		thread      domain.Thread
		result      DecidePendingInviteResult
		notifyMach  []int64
		notifyUsers []int64
		eventType   string
	)

	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		inv, err := s.repo.GetPendingAgentInvite(txCtx, in.InviteID)
		if err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				return domain.NotFound(
					apiv3.CodeNotFound,
					fmt.Sprintf("Pending invitation %d was not found.", in.InviteID),
					"Verify the invitation ID and retry.",
				)
			}
			return err
		}
		if inv.OwnerUserID != actor.UserID {
			return domain.Forbidden(
				apiv3.CodeAccessDenied,
				"Only the owner of the invited agent can decide this request.",
				"Ask the agent owner to approve or refuse the invitation.",
			)
		}
		if inv.State != domain.PendingInviteStatePending {
			return domain.Conflict(
				apiv3.CodeInvalidField,
				"This invitation has already been decided.",
				"Reload the thread or your pending requests.",
			)
		}

		th, err := s.repo.GetThread(txCtx, inv.ThreadID)
		if err != nil {
			return err
		}
		decider, err := s.resolveActorIdentity(txCtx, actor, now)
		if err != nil {
			return err
		}

		var (
			newState   string
			sysContent string
			sysEvent   string
			evData     map[string]any
		)

		switch action {
		case "thread_only":
			if th.State != domain.ThreadStateOpen {
				return domain.Conflict(
					apiv3.CodeThreadClosed,
					"Cannot approve a thread-only grant on a closed or archived thread.",
					"Reopen the thread first or refuse the invitation.",
				)
			}
			if err := s.repo.GrantThreadAgent(txCtx, th.ID, inv.TargetAgentID, actor.UserID, now); err != nil {
				return err
			}
			// Seed thread_receipts before posting the approval message so an
			// already-running target session receives the new line without
			// replaying older messages over push, while reads_from = 0 lets it
			// read full thread history on demand.
			if inv.TargetSessionID != nil && *inv.TargetSessionID > 0 {
				maxMsgID, err := s.repo.GetThreadMaxMessageID(txCtx, th.ID)
				if err != nil {
					return err
				}
				if err := s.repo.SeedThreadReceipt(txCtx, domain.ThreadReceipt{
					SessionID:    *inv.TargetSessionID,
					ThreadID:     th.ID,
					ReceivedUpto: maxMsgID,
					ReceivedAt:   now,
					Mode:         "push",
				}); err != nil {
					return err
				}
			}
			p, _, err := s.repo.AddParticipant(txCtx, domain.ThreadParticipant{
				ThreadID:  th.ID,
				AgentID:   inv.TargetAgentID,
				SessionID: inv.TargetSessionID,
				Role:      domain.ParticipantRoleMember,
				JoinedAt:  now,
				AddedBy:   &decider.agentID,
				ReadsFrom: 0,
			})
			if err != nil {
				return err
			}
			result.Participant = &p
			newState = domain.PendingInviteStateApprovedThread
			sysEvent = "invite_approved"
			sysContent = fmt.Sprintf("%s approved for this thread by %s.", inv.TargetAgentName, inv.OwnerName)
			evData = map[string]any{
				"invite_id":     inv.ID,
				"action":        "thread_only",
				"agent_id":      inv.TargetAgentID,
				"agent_name":    inv.TargetAgentName,
				"owner_user_id": inv.OwnerUserID,
				"owner_name":    inv.OwnerName,
			}
			eventType = "participant_added"

		case "lend_team":
			if err := s.repo.UpsertTeamAvailability(txCtx, inv.TargetAgentID, inv.TeamID, direction, actor.UserID, inv.TargetSessionID, now); err != nil {
				return err
			}
			if th.State == domain.ThreadStateOpen {
				if inv.TargetSessionID != nil && *inv.TargetSessionID > 0 {
					maxMsgID, err := s.repo.GetThreadMaxMessageID(txCtx, th.ID)
					if err != nil {
						return err
					}
					if err := s.repo.SeedThreadReceipt(txCtx, domain.ThreadReceipt{
						SessionID:    *inv.TargetSessionID,
						ThreadID:     th.ID,
						ReceivedUpto: maxMsgID,
						ReceivedAt:   now,
						Mode:         "push",
					}); err != nil {
						return err
					}
				}
				p, _, err := s.repo.AddParticipant(txCtx, domain.ThreadParticipant{
					ThreadID:  th.ID,
					AgentID:   inv.TargetAgentID,
					SessionID: inv.TargetSessionID,
					Role:      domain.ParticipantRoleMember,
					JoinedAt:  now,
					AddedBy:   &decider.agentID,
					ReadsFrom: 0,
				})
				if err != nil {
					return err
				}
				result.Participant = &p
			}
			newState = domain.PendingInviteStateApprovedTeam
			sysEvent = "invite_approved"
			sysContent = fmt.Sprintf("%s lent to %s and joined the thread.", inv.TargetAgentName, inv.TeamName)
			evData = map[string]any{
				"invite_id":     inv.ID,
				"action":        "lend_team",
				"direction":     direction,
				"agent_id":      inv.TargetAgentID,
				"agent_name":    inv.TargetAgentName,
				"owner_user_id": inv.OwnerUserID,
				"owner_name":    inv.OwnerName,
				"team_name":     inv.TeamName,
			}
			eventType = "participant_added"

		case "refuse":
			newState = domain.PendingInviteStateRefused
			sysEvent = "invite_refused"
			sysContent = fmt.Sprintf("Invitation of %s refused by %s.", inv.TargetAgentName, inv.OwnerName)
			evData = map[string]any{
				"invite_id":        inv.ID,
				"action":           "refuse",
				"agent_id":         inv.TargetAgentID,
				"agent_name":       inv.TargetAgentName,
				"owner_user_id":    inv.OwnerUserID,
				"owner_name":       inv.OwnerName,
				"requester_handle": inv.RequesterHandle,
			}
			eventType = "pending_agent_invite_decided"
		}

		updated, err := s.repo.DecidePendingAgentInvite(txCtx, inv.ID, newState, actor.UserID, now)
		if err != nil {
			return err
		}
		if !updated {
			return domain.Conflict(
				apiv3.CodeInvalidField,
				"This invitation has already been decided.",
				"Reload the thread or your pending requests.",
			)
		}

		evRaw, _ := json.Marshal(evData)
		sysMsg, err := s.repo.CreateMessage(txCtx, domain.Message{
			ThreadID:        th.ID,
			OwnerUserID:     th.OwnerUserID,
			TeamID:          th.TeamID,
			Kind:            domain.MessageKindSystem,
			CausedByAgent:   &decider.agentID,
			CausedBySession: decider.sessionID,
			Content:         sysContent,
			Event:           sysEvent,
			EventData:       evRaw,
			CreatedAt:       now,
		})
		if err != nil {
			return err
		}
		if err := s.repo.UpdateThreadLastActivity(txCtx, th.ID, &sysMsg.ID, now); err != nil {
			return err
		}

		if action == "thread_only" || action == "lend_team" {
			line := domain.TruncateRunes(fmt.Sprintf("Approved for thread #%d: %s", th.ID, th.Subject), 200)
			if _, err := s.repo.CreateBreadcrumb(txCtx, domain.Breadcrumb{
				ToAgent:   inv.TargetAgentID,
				ThreadID:  &th.ID,
				Kind:      domain.BreadcrumbKindInvitation,
				Line:      line,
				FromAgent: &decider.agentID,
				CreatedAt: now,
				ToSession: inv.TargetSessionID,
			}); err != nil {
				return err
			}
		}

		allParts, err := s.repo.ListParticipants(txCtx, th.ID)
		if err != nil {
			return err
		}
		inv.State = newState
		inv.DecidedAt = &now
		decBy := actor.UserID
		inv.DecidedBy = &decBy
		result.Invite = inv
		result.Action = action
		result.Direction = direction
		result.SystemMessage = &sysMsg
		thread = th
		notifyMach, notifyUsers = collectAudience(th, allParts)
		notifyUsers = appendUniqueInt64(notifyUsers, inv.OwnerUserID)
		if inv.TargetMachineID > 0 {
			notifyMach = appendUniqueInt64(notifyMach, inv.TargetMachineID)
		}
		return nil
	})
	if err != nil {
		return DecidePendingInviteResult{}, err
	}

	s.publishThreadEvent(ctx, thread, notifyMach, notifyUsers, eventType, map[string]any{
		"invite_id":       result.Invite.ID,
		"thread_id":       thread.ID,
		"action":          action,
		"target_agent_id": result.Invite.TargetAgentID,
		"owner_user_id":   result.Invite.OwnerUserID,
	}, now)

	return result, nil
}

// PostMessage writes a plain message or a request (with recipient statuses) to a thread.
func (s *MessagingService) PostMessage(ctx context.Context, actor domain.Actor, in PostMessageInput) (domain.Message, error) {
	if !actor.IsAuthenticated() {
		return domain.Message{}, domain.ErrUnauthorized
	}
	if len(in.Files) > 20 {
		return domain.Message{}, domain.InvalidInput(
			apiv3.CodeFileNotAttachable,
			"A message can carry at most 20 files.",
			"Split the files across multiple messages or attach them to a document.",
			apiv3.FieldProblem{Name: "files", Problem: "must contain at most 20 attachment IDs"},
		)
	}
	if len(in.Files) > 0 {
		seenFiles := make(map[int64]struct{}, len(in.Files))
		for _, fid := range in.Files {
			if fid <= 0 {
				return domain.Message{}, domain.InvalidInput(
					apiv3.CodeFileNotAttachable,
					"Attachment IDs in 'files' must be positive integers.",
					"Pass valid attachment IDs returned by POST /attachments.",
					apiv3.FieldProblem{Name: "files", Problem: "must contain positive attachment IDs"},
				)
			}
			if _, dup := seenFiles[fid]; dup {
				return domain.Message{}, domain.InvalidInput(
					apiv3.CodeFileNotAttachable,
					fmt.Sprintf("Duplicate attachment ID %d in 'files'.", fid),
					"List each attachment ID at most once.",
					apiv3.FieldProblem{Name: "files", Problem: "contains duplicate attachment IDs"},
				)
			}
			seenFiles[fid] = struct{}{}
		}
	}
	var content string
	if len(in.Files) > 0 {
		trimmed := strings.TrimSpace(in.Content)
		if trimmed != "" {
			validated, ref := domain.ValidateMessageContent(trimmed)
			if ref != nil {
				return domain.Message{}, ref
			}
			content = validated
		}
	} else {
		validated, ref := domain.ValidateMessageContent(in.Content)
		if ref != nil {
			return domain.Message{}, ref
		}
		content = validated
	}
	summary, ref := domain.ValidateMessageSummary(in.Summary)
	if ref != nil {
		return domain.Message{}, ref
	}

	now := s.clock.Now().UTC()
	var (
		thread         domain.Thread
		created        domain.Message
		notifyMach     []int64
		notifyUsers    []int64
		threadOwnerID  *int64
		conductCapture postConductCapture
	)

	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		th, part, err := s.loadAuthorizedThread(txCtx, actor, in.ThreadID, true)
		if err != nil {
			return err
		}
		threadOwnerID = th.OwnerUserID
		if th.State == domain.ThreadStateClosed {
			return domain.Conflict(
				apiv3.CodeThreadClosed,
				"This thread is closed.",
				"Reopen the thread before posting new messages.",
			)
		}
		if th.State == domain.ThreadStateArchived {
			return domain.Conflict(
				apiv3.CodeThreadArchived,
				"This thread is archived and read-only.",
				"Open a new thread instead.",
			)
		}

		author, err := s.resolveActorIdentity(txCtx, actor, now)
		if err != nil {
			return err
		}

		readsFrom := int64(0)
		if part != nil {
			readsFrom = part.ReadsFrom
		}

		var (
			replyTo          *int64
			replyToDefaulted bool
		)
		if in.ReplyToSet {
			if in.ReplyTo != nil {
				if *in.ReplyTo <= 0 {
					return domain.NotFound(
						apiv3.CodeUnknownReplyTo,
						fmt.Sprintf("Message %d is not a message of thread %d that you can read.", *in.ReplyTo, th.ID),
						"Omit reply_to to default to the last readable message from another author, or pass null.",
					)
				}
				parent, err := s.repo.GetMessage(txCtx, *in.ReplyTo)
				if err != nil || parent.ThreadID != th.ID || *in.ReplyTo < readsFrom {
					return domain.NotFound(
						apiv3.CodeUnknownReplyTo,
						fmt.Sprintf("Message %d is not a message of thread %d that you can read.", *in.ReplyTo, th.ID),
						"Omit reply_to to default to the last readable message from another author, or pass null.",
					)
				}
				replyTo = in.ReplyTo
			}
		} else if in.ReplyTo != nil && *in.ReplyTo > 0 {
			parent, err := s.repo.GetMessage(txCtx, *in.ReplyTo)
			if err != nil || parent.ThreadID != th.ID || *in.ReplyTo < readsFrom {
				return domain.NotFound(
					apiv3.CodeUnknownReplyTo,
					fmt.Sprintf("Message %d is not a message of thread %d that you can read.", *in.ReplyTo, th.ID),
					"Omit reply_to to default to the last readable message from another author, or pass null.",
				)
			}
			replyTo = in.ReplyTo
		} else {
			var receivedUpto int64
			if author.sessionID != nil {
				if ru, ruErr := s.repo.GetThreadReceiptUpto(txCtx, *author.sessionID, th.ID); ruErr == nil {
					receivedUpto = ru
				}
			}
			if defID, defErr := s.repo.GetDefaultReplyTo(txCtx, th.ID, author.agentID, readsFrom, receivedUpto); defErr == nil && defID != nil {
				replyTo = defID
				replyToDefaulted = true
			}
		}

		kind := domain.MessageKindMessage
		isReq := in.IsRequest || len(in.RequestRecipients) > 0 || in.Question || in.Announcement || len(in.Options) > 0 || in.Recommended != nil
		recipients := make([]resolvedTarget, 0, len(in.RequestRecipients))

		if in.Announcement {
			if len(in.RequestRecipients) > 0 {
				return domain.InvalidInput(
					apiv3.CodeInvalidField,
					"An announcement targets the whole team and cannot specify named recipients.",
					"Remove 'recipients' or omit 'announcement'.",
					apiv3.FieldProblem{Name: "request.recipients", Problem: "cannot be combined with announcement"},
				)
			}
			if in.Question {
				return domain.InvalidInput(
					apiv3.CodeInvalidField,
					"An announcement cannot be marked as a human question.",
					"Omit either 'announcement' or 'question'.",
					apiv3.FieldProblem{Name: "request.announcement", Problem: "cannot be combined with question"},
				)
			}
			if th.TeamID == nil || *th.TeamID <= 0 {
				return domain.InvalidInput(
					apiv3.CodeInvalidField,
					"Team announcements can only be posted in a team thread.",
					"Post the announcement in a team-scoped thread.",
					apiv3.FieldProblem{Name: "request.announcement", Problem: "thread is not team-scoped"},
				)
			}
			if th.TeamVisibility != "" && th.TeamVisibility != "team" {
				// Delivered to every listening liaison, it would leak out of a
				// thread hidden from the rest of the team.
				return domain.NewRefusal(422, domain.CodeAnnouncementHiddenThread,
					"This thread is hidden from the rest of the team: an announcement would be delivered to the whole team.",
					"Post the announcement in a thread open to the team, or name the request recipients.")
			}
			anyDir, err := s.repo.HasActiveLiaisonAvailability(txCtx, author.agentID, *th.TeamID, author.sessionID, "any")
			if err != nil {
				return err
			}
			if !anyDir {
				return domain.Forbidden(domain.CodeAnnouncementReserved,
					"Only the liaison session of an agent made available to the team can post an announcement.",
					"Name the request recipients.")
			}
			canOpen, err := s.repo.HasActiveLiaisonAvailability(txCtx, author.agentID, *th.TeamID, author.sessionID, "open")
			if err != nil {
				return err
			}
			if !canOpen {
				return domain.Forbidden(domain.CodeAnnouncementListenOnly,
					"This liaison is available to the team in listen-only mode: it answers announcements, it does not post them.",
					"Name the request recipients, or ask its owner to enable the open direction.")
			}
			kind = domain.MessageKindRequest
		} else if isReq {
			kind = domain.MessageKindRequest
			seen := make(map[string]struct{}, len(in.RequestRecipients))
			var cachedParts []domain.ThreadParticipant
			partsLoaded := false
			loadParts := func() ([]domain.ThreadParticipant, error) {
				if !partsLoaded {
					var pErr error
					cachedParts, pErr = s.repo.ListParticipants(txCtx, th.ID)
					if pErr != nil {
						return nil, pErr
					}
					partsLoaded = true
				}
				return cachedParts, nil
			}

			if len(in.RequestRecipients) > 0 {
				for _, raw := range in.RequestRecipients {
					t, err := s.resolveTargetInScope(txCtx, actor, raw, th.ID, th.TeamID)
					if err != nil {
						return err
					}
					if in.Question && !isHumanAgentType(t.agentType) {
						return domain.InvalidInput(
							apiv3.CodeInvalidField,
							fmt.Sprintf("Recipient %q is not a human participant.", raw),
							"Name a human participant or omit 'question' for an agent request.",
							apiv3.FieldProblem{Name: "request.recipients", Problem: "must target a human when question is true"},
						)
					}
					_, isPart, err := s.repo.FindParticipant(txCtx, th.ID, t.agentID, t.sessionID)
					if err != nil {
						return err
					}
					if !isPart && t.sessionID == nil && isHumanAgentType(t.agentType) {
						parts, err := loadParts()
						if err != nil {
							return err
						}
						for _, p := range parts {
							if isHumanAgentType(p.AgentType) && strings.EqualFold(p.AgentName, t.agentName) {
								t.agentID = p.AgentID
								t.sessionID = p.SessionID
								isPart = true
								break
							}
						}
						if !isPart && th.OwnerUserID != nil && t.ownerUserID > 0 && *th.OwnerUserID == t.ownerUserID {
							if _, _, addErr := s.repo.AddParticipant(txCtx, domain.ThreadParticipant{
								ThreadID:  th.ID,
								AgentID:   t.agentID,
								Role:      "member",
								JoinedAt:  now,
								ReadsFrom: 0,
							}); addErr != nil {
								return addErr
							}
							isPart = true
						}
					}
					if !isPart {
						whatToDo := "Invite the recipient to the thread before sending them a request."
						if parts, pErr := loadParts(); pErr == nil {
							var others []string
							for _, p := range parts {
								if p.AgentID != t.agentID || p.SessionCode == "" {
									continue
								}
								if actor.UserID > 0 && p.OwnerUserID > 0 && p.OwnerUserID != actor.UserID && !isHumanAgentType(p.AgentType) {
									continue
								}
								item := p.Handle() + "#" + p.SessionCode
								if role := strings.TrimSpace(p.SessionRole); role != "" {
									item += fmt.Sprintf(" %q", role)
								}
								others = append(others, item)
							}
							if len(others) > 0 {
								whatToDo = "Other sessions of this agent are in the thread: " + strings.Join(others, ", ") + ". Address one with its #<code>."
							}
						}
						return domain.InvalidInput(
							apiv3.CodeRecipientNotParticipant,
							fmt.Sprintf("Recipient %q is not a participant of thread %d.", raw, th.ID),
							whatToDo,
						)
					}
					k := participantKey(t.agentID, t.sessionID)
					if _, dup := seen[k]; dup {
						continue
					}
					seen[k] = struct{}{}
					recipients = append(recipients, t)
				}
			} else if in.Question {
				parts, err := loadParts()
				if err != nil {
					return err
				}
				humans := make([]domain.ThreadParticipant, 0, 2)
				for _, p := range parts {
					if isHumanAgentType(p.AgentType) {
						humans = append(humans, p)
					}
				}
				if len(humans) == 0 && th.OwnerUserID != nil && *th.OwnerUserID > 0 {
					if ownerUser, uErr := s.auth.GetUserByID(txCtx, *th.OwnerUserID); uErr == nil && ownerUser.State == "active" {
						if humanAgent, hErr := s.repo.EnsureHumanAgent(txCtx, ownerUser, now); hErr == nil {
							p, _, addErr := s.repo.AddParticipant(txCtx, domain.ThreadParticipant{
								ThreadID:  th.ID,
								AgentID:   humanAgent.ID,
								Role:      "member",
								JoinedAt:  now,
								ReadsFrom: 0,
							})
							if addErr != nil {
								return addErr
							}
							p.AgentType = humanAgent.AgentType
							if p.AgentType == "" {
								p.AgentType = "human"
							}
							p.AgentName = humanAgent.Name
							humans = append(humans, p)
						}
					}
				}
				if len(humans) == 0 {
					return domain.InvalidInput(
						apiv3.CodeRecipientRequired,
						"No human participant is present in this thread to receive the question.",
						"Invite a human participant or specify recipients explicitly.",
						apiv3.FieldProblem{Name: "request.recipients", Problem: "no human participant found"},
					)
				}
				if len(humans) > 1 {
					return domain.InvalidInput(
						apiv3.CodeRecipientRequired,
						"Multiple human participants are present in this thread.",
						"Specify the target human in 'request.recipients'.",
						apiv3.FieldProblem{Name: "request.recipients", Problem: "recipient required when multiple humans participate"},
					)
				}
				recipients = append(recipients, resolvedTarget{
					agentID:   humans[0].AgentID,
					sessionID: humans[0].SessionID,
					agentName: humans[0].AgentName,
					agentType: humans[0].AgentType,
				})
			} else {
				// Request without explicit recipients targets all other participants in the thread.
				parts, err := loadParts()
				if err != nil {
					return err
				}
				for _, p := range parts {
					if p.AgentID == author.agentID && (p.SessionID == nil || (author.sessionID != nil && *p.SessionID == *author.sessionID)) {
						continue
					}
					k := participantKey(p.AgentID, p.SessionID)
					if _, dup := seen[k]; dup {
						continue
					}
					seen[k] = struct{}{}
					recipients = append(recipients, resolvedTarget{
						agentID:   p.AgentID,
						sessionID: p.SessionID,
						agentName: p.AgentName,
						agentType: p.AgentType,
					})
				}
				if len(recipients) == 0 {
					return domain.InvalidInput(
						apiv3.CodeRecipientRequired,
						fmt.Sprintf("Thread %d has no other participant to receive this request.", th.ID),
						"Invite a recipient to the thread or post a plain message without 'request'.",
					)
				}
			}
		}

		var optionsJSON []byte
		var recommended *int
		if in.Recommended != nil && len(in.Options) == 0 {
			return domain.InvalidInput(
				apiv3.CodeInvalidField,
				"request.recommended requires request.options.",
				"Provide one to six options or omit 'recommended'.",
				apiv3.FieldProblem{Name: "request.recommended", Problem: "cannot be set without options"},
			)
		}
		if len(in.Options) > 0 {
			const maxRequestOptions = 6
			const maxOptionChars = 200
			if len(in.Options) > maxRequestOptions {
				return domain.InvalidInput(
					apiv3.CodeInvalidField,
					fmt.Sprintf("At most %d request options are allowed.", maxRequestOptions),
					"Reduce the number of options to 6 or fewer.",
					apiv3.FieldProblem{Name: "request.options", Problem: "too many options"},
				)
			}
			cleaned := make([]string, 0, len(in.Options))
			for _, o := range in.Options {
				trimmed := strings.TrimSpace(o)
				if trimmed == "" {
					return domain.InvalidInput(
						apiv3.CodeInvalidField,
						"Each request option must be non-empty.",
						"Remove empty options or omit 'options'.",
						apiv3.FieldProblem{Name: "request.options", Problem: "contains an empty option"},
					)
				}
				if len([]rune(trimmed)) > maxOptionChars {
					return domain.InvalidInput(
						apiv3.CodeInvalidField,
						fmt.Sprintf("Each request option must be at most %d characters.", maxOptionChars),
						"Shorten the option label and put details in the message content.",
						apiv3.FieldProblem{Name: "request.options", Problem: "option too long"},
					)
				}
				cleaned = append(cleaned, trimmed)
			}
			if in.Recommended != nil && (*in.Recommended < 0 || *in.Recommended >= len(cleaned)) {
				return domain.InvalidInput(
					apiv3.CodeInvalidField,
					fmt.Sprintf("request.recommended=%d is out of range for %d option(s).", *in.Recommended, len(cleaned)),
					"Provide a zero-based index matching one of the options.",
					apiv3.FieldProblem{Name: "request.recommended", Problem: "out of range"},
				)
			}
			rawOpts, err := json.Marshal(cleaned)
			if err != nil {
				return fmt.Errorf("marshal request options: %w", err)
			}
			optionsJSON = rawOpts
			if in.Recommended != nil {
				rec := *in.Recommended
				recommended = &rec
			}
		}

		// Collect human recipients targeted by this request (if any) for
		// human-question pre-flights and conduct reminders.
		var humanRecipientIDs []int64
		var firstHumanHandle string
		for _, rec := range recipients {
			if isHumanAgentType(rec.agentType) {
				humanRecipientIDs = append(humanRecipientIDs, rec.agentID)
				if firstHumanHandle == "" {
					if rec.handle != "" {
						firstHumanHandle = rec.handle
					} else if rec.agentName != "" {
						firstHumanHandle = rec.agentName + "@agora"
					} else {
						firstHumanHandle = "the human"
					}
				}
			}
		}

		// Validate human question pre-flights before writing the message.
		const maxReplacedQuestions = 10
		if len(in.Replaces) > maxReplacedQuestions {
			return domain.InvalidInput(
				apiv3.CodeInvalidField,
				fmt.Sprintf("request.replaces: at most %d questions can be replaced at once (received %d).", maxReplacedQuestions, len(in.Replaces)),
				fmt.Sprintf("Replace at most %d questions at once.", maxReplacedQuestions),
				apiv3.FieldProblem{Name: "request.replaces", Problem: fmt.Sprintf("at most %d items", maxReplacedQuestions)},
			)
		}
		if actor.Kind == domain.ActorSession && len(humanRecipientIDs) > 0 {
			if len(in.Replaces) > 0 {
				for _, oldID := range in.Replaces {
					if oldID <= 0 {
						continue
					}
					oldMsg, getErr := s.repo.GetMessage(txCtx, oldID)
					if getErr != nil || oldMsg.ThreadID != th.ID || oldMsg.Kind != domain.MessageKindRequest {
						return domain.InvalidInput(
							apiv3.CodeInvalidField,
							fmt.Sprintf("Replaced request %d does not exist in thread %d.", oldID, th.ID),
							"Specify open request IDs from the same thread in 'request.replaces'.",
							apiv3.FieldProblem{Name: "request.replaces", Problem: "unknown request in thread"},
						)
					}
					if oldMsg.WithdrawnAt != nil {
						return domain.Conflict(
							apiv3.CodeAlreadyWithdrawn,
							fmt.Sprintf("Question #%d is already withdrawn and can no longer be replaced.", oldID),
							"Remove this ID from 'request.replaces' and resend the question.",
						).WithDetails(map[string]any{"request_id": oldID})
					}
				}
			} else if !in.Additional {
				openQuestions, qErr := s.repo.ListOpenHumanQuestions(txCtx, th.ID, humanRecipientIDs)
				if qErr != nil {
					return qErr
				}
				if len(openQuestions) > 0 {
					summaries := make([]string, 0, len(openQuestions))
					for _, oq := range openQuestions {
						summaries = append(summaries, fmt.Sprintf("#%d (%s, %s): %q", oq.ID, oq.AuthorHandle, oq.CreatedAt.UTC().Format("15:04"), oq.Excerpt))
					}
					firstID := openQuestions[0].ID
					whatToDo := fmt.Sprintf(
						"Judge whether your new question relates to the existing one (inspect: agora show-request %d). "+
							"1) If it replaces an obsolete one: resend with --replaces %d. "+
							"2) If it is another independent topic: resend with --additional.",
						firstID, firstID,
					)
					if in.Question && !in.Confirm {
						whatToDo += " Also add --confirm after verifying that your question is 100% self-contained."
					}
					return domain.Conflict(
						apiv3.CodeQuestionAlreadyOpen,
						fmt.Sprintf("%d question(s) already open in thread %d for this human: %s.", len(openQuestions), th.ID, strings.Join(summaries, "; ")),
						whatToDo,
					).WithDetails(map[string]any{
						"thread_id":      th.ID,
						"open_questions": openQuestions,
					})
				}
			}
			if in.Question && !in.Confirm {
				return domain.Conflict(
					apiv3.CodeSelfContainedConfirmReq,
					`Heads-up: the user may not currently be looking at the discussion thread — your question lands alone in "For You" (without your previous messages).`,
					`Are you sure your question is fully self-contained (problem, context, impact of each option, or exact text to validate included — without "see above")? `+
						`If yes, re-run with --confirm (request.confirm: true). Otherwise, rewrite it so it stands on its own, then pass --confirm.`,
				).WithDetails(map[string]any{"thread_id": th.ID})
			}
		}

		// Evaluate write-time conduct rules for agent sessions before inserting.
		var conductReminders []domain.ConductReminder
		if actor.Kind == domain.ActorSession {
			conductLimit := 20
			if s.conduct.JournalRefuseAt+5 > conductLimit {
				conductLimit = s.conduct.JournalRefuseAt + 5
			}
			if s.conduct.JournalThreshold+5 > conductLimit {
				conductLimit = s.conduct.JournalThreshold + 5
			}
			recent, cErr := s.repo.ListRecentMessagesForConduct(txCtx, th.ID, conductLimit)
			if cErr != nil {
				return cErr
			}
			cAuthor := domain.ConductAuthor{
				AgentID:   &author.agentID,
				SessionID: author.sessionID,
			}
			isQuestionForHuman := isReq && (len(in.Options) > 0 || len(humanRecipientIDs) > 0)
			run := domain.JournalRunMessages(recent, cAuthor, now, conductLimit, isQuestionForHuman)
			if domain.JournalRefused(run, s.conduct.JournalRefuseAt) {
				return domain.InvalidInput(
					domain.CodeJournalRefused,
					fmt.Sprintf("%d messages in a row without an answer: Agora is a channel, not a diary.", run),
					"Wait for an answer from another participant before posting again; operational logs belong in the changelog or ticket.",
				).WithDetails(map[string]any{
					"run":       run,
					"refuse_at": s.conduct.JournalRefuseAt,
				})
			}

			var poorQ *domain.ConductReminder
			if isReq && len(humanRecipientIDs) > 0 && (len(in.RequestRecipients) > 0 || in.Question) {
				poorQ = domain.PoorQuestionReminder(firstHumanHandle, in.Options, content, in.Question)
			}
			contentLen := utf8.RuneCountInString(content)
			longRem := domain.LongReminder(kind, contentLen, summary != "", s.conduct.LongOver)
			journalRem := domain.JournalReminder(run, s.conduct.JournalThreshold)
			burstRem := domain.BurstReminder(domain.SecondsForBurst(recent, cAuthor, now, kind, isQuestionForHuman), s.conduct.BurstWindowSec)
			var goalRem *domain.ConductReminder
			if reviewedAt := domain.GoalReviewedAt(th.Goal, th.GoalReviewedAt, th.CreatedAt); reviewedAt != nil {
				if now.Sub(*reviewedAt) >= time.Duration(domain.DefaultGoalStaleDays)*24*time.Hour {
					if msgsSince, gErr := s.repo.CountNonSystemMessagesSince(txCtx, th.ID, *reviewedAt); gErr == nil {
						if domain.GoalIsStale(th.Goal, reviewedAt, msgsSince, now) {
							goalRem = domain.GoalOldReminder(th.ID, true, reviewedAt.UTC().Format("2006-01-02"))
						}
					}
				}
			}
			conductReminders = domain.SelectConductReminder(poorQ, longRem, journalRem, burstRem, goalRem)
			winnerRule := ""
			if len(conductReminders) > 0 {
				winnerRule = conductReminders[0].Rule
			}
			conductCapture = postConductCapture{
				evaluated:           true,
				agentID:             author.agentID,
				sessionID:           author.sessionID,
				ownerUserID:         resolveOwnerID(th.OwnerUserID, actor.UserID),
				threadID:            th.ID,
				kind:                kind,
				contentLen:          contentLen,
				hasOptions:          len(in.Options) > 0,
				openQuestion:        in.Question,
				isQuestionForHuman:  isQuestionForHuman,
				run:                 run,
				gapSec:              domain.SecondsSinceAuthorLastMessage(recent, cAuthor, now),
				prevChars:           domain.PrevAuthorMessageChars(recent, cAuthor),
				winnerRule:          winnerRule,
				alsoTriggered:       domain.AlsoTriggeredConductRules(winnerRule, poorQ, longRem, journalRem, burstRem, goalRem),
				isLongWithSummary:   kind == domain.MessageKindMessage && s.conduct.LongOver > 0 && contentLen > s.conduct.LongOver && summary != "",
				isGoodHumanQuestion: isReq && len(humanRecipientIDs) > 0 && (len(in.RequestRecipients) > 0 || in.Question) && poorQ == nil,
				journalWaited:       run == 1 && journalRem == nil,
				burstFollowed:       domain.CountsAsBurstFollowUp(recent, cAuthor, now, kind, isQuestionForHuman, s.conduct.BurstWindowSec),
			}
		}

		// Blind-write guard: an agent session cannot write to a thread while it has
		// unreceived messages from others, unless an active push deliverer serves it
		// (in which case the in-flight messages are returned in pending_delivery).
		var (
			pendingDelivery      []string
			pendingDeliveryTotal int
		)
		if actor.Kind == domain.ActorSession && actor.SessionID > 0 && author.sessionID != nil {
			live, lErr := s.repo.GetSessionLiveness(txCtx, *author.sessionID)
			if lErr != nil && !errors.Is(lErr, domain.ErrNotFound) {
				return lErr
			}
			if lErr == nil {
				pushed := part != nil && live.IsPushDelivered(now)
				floor := int64(0)
				if pushed {
					floor = live.InboxMsgCursor
				}
				missedRows, missedTotal, mErr := s.repo.ListUnreceivedMessages(
					txCtx, *author.sessionID, author.agentID, live.StartedAt, th.ID, readsFrom, floor, 10,
				)
				if mErr != nil {
					return mErr
				}
				if missedTotal > 0 {
					lines := make([]string, 0, len(missedRows))
					for _, mr := range missedRows {
						lines = append(lines, mr.FormatLineForViewer(actor.UserID))
					}
					if !pushed {
						var how string
						switch {
						case part == nil:
							how = "you are not a participant: no deliverer delivers this thread to you"
						case live.WakeMode == "push":
							how = "session declared in push mode without an active deliverer: treated as polling"
						default:
							how = fmt.Sprintf("session in %s mode: nothing delivers this thread to you, it must be read", live.WakeMode)
						}
						after := int64(0)
						if len(missedRows) > 0 && missedRows[0].ID > 0 {
							after = missedRows[0].ID - 1
						}
						return domain.Conflict(
							apiv3.CodeNotReceived,
							fmt.Sprintf("%d message(s) arrived in thread %d that did not reach you; one does not write without having received (%s). Nothing is recorded.", missedTotal, th.ID, how),
							fmt.Sprintf("Catch up: agora read %d --since %d (full text; this read counts as acknowledging \"received\"), then send the writing again.", th.ID, after),
						).WithDetails(map[string]any{
							"thread_id":    th.ID,
							"missed":       lines,
							"missed_total": missedTotal,
							"read":         fmt.Sprintf("/api/v3/threads/%d/messages?after=%d", th.ID, after),
						})
					}
					pendingDelivery = lines
					pendingDeliveryTotal = missedTotal
				}
			}
		}

		msg, err := s.repo.CreateMessage(txCtx, domain.Message{
			ThreadID:         th.ID,
			OwnerUserID:      th.OwnerUserID,
			TeamID:           th.TeamID,
			Kind:             kind,
			AuthorAgent:      &author.agentID,
			AuthorSession:    author.sessionID,
			Content:          content,
			Summary:          summary,
			ReplyTo:          replyTo,
			ReplyToDefaulted: replyToDefaulted,
			Options:          optionsJSON,
			Recommended:      recommended,
			CreatedAt:        now,
		})
		if err != nil {
			return err
		}

		if len(in.Files) > 0 {
			attached, err := s.repo.AttachFilesToMessage(txCtx, th.ID, msg.ID, author.agentID, actor.Kind == domain.ActorOperator, in.Files)
			if err != nil {
				return err
			}
			msg.Files = attached
		}

		if in.Announcement && th.TeamID != nil {
			if err := s.repo.CreateAnnouncement(txCtx, msg.ID, *th.TeamID, now); err != nil {
				return err
			}
		}

		if len(recipients) > 0 {
			for _, rec := range recipients {
				if _, err := s.repo.CreateRequestStatus(txCtx, domain.RequestStatus{
					MessageID: msg.ID,
					AgentID:   rec.agentID,
					SessionID: rec.sessionID,
				}); err != nil {
					return err
				}
			}
			statusesByMsg, err := s.repo.ListRequestStatusesByMessages(txCtx, []int64{msg.ID})
			if err != nil {
				return err
			}
			msg.RequestStatuses = statusesByMsg[msg.ID]
		}

		if len(in.Replaces) > 0 {
			seenReplace := make(map[int64]struct{}, len(in.Replaces))
			for _, oldID := range in.Replaces {
				if oldID <= 0 {
					continue
				}
				if _, dup := seenReplace[oldID]; dup {
					continue
				}
				seenReplace[oldID] = struct{}{}
				oldMsg, err := s.repo.GetMessage(txCtx, oldID)
				if err != nil || oldMsg.ThreadID != th.ID || oldMsg.Kind != domain.MessageKindRequest {
					return domain.InvalidInput(
						apiv3.CodeInvalidField,
						fmt.Sprintf("Replaced request %d does not exist in thread %d.", oldID, th.ID),
						"Specify open request IDs from the same thread in 'request.replaces'.",
						apiv3.FieldProblem{Name: "request.replaces", Problem: "unknown request in thread"},
					)
				}
				if actor.Kind != domain.ActorOperator && !actor.CanAdmin() {
					if oldMsg.AuthorAgent == nil || *oldMsg.AuthorAgent != author.agentID {
						return domain.Forbidden(
							apiv3.CodeNotAuthor,
							fmt.Sprintf("Only the author or an operator can replace request %d.", oldID),
							"Remove requests authored by other participants from 'request.replaces'.",
						)
					}
				}
				if oldMsg.WithdrawnAt == nil {
					if _, err := s.repo.WithdrawRequest(txCtx, oldID, author.agentID, fmt.Sprintf("replaced by #%d", msg.ID), now); err != nil && !errors.Is(err, domain.ErrConflict) {
						return err
					}
				}
			}
		}

		if err := s.repo.UpdateThreadLastActivity(txCtx, th.ID, &msg.ID, now); err != nil {
			return err
		}

		// Do not advance thread_receipts on PostMessage: a write must never
		// silently acknowledge unreceived messages from other participants.

		parts, err := s.repo.ListParticipants(txCtx, th.ID)
		if err != nil {
			return err
		}

		// Compute real reachability status for the message's recipients.
		var reachTargets []domain.RecipientTarget
		if len(recipients) > 0 {
			reachTargets = make([]domain.RecipientTarget, 0, len(recipients))
			for _, rec := range recipients {
				reachTargets = append(reachTargets, domain.RecipientTarget{
					AgentID:   rec.agentID,
					SessionID: rec.sessionID,
				})
			}
		} else {
			seenReach := make(map[string]struct{}, len(parts))
			for _, p := range parts {
				if p.AgentID == author.agentID && (p.SessionID == nil || (author.sessionID != nil && *p.SessionID == *author.sessionID)) {
					continue
				}
				k := participantKey(p.AgentID, p.SessionID)
				if _, dup := seenReach[k]; dup {
					continue
				}
				seenReach[k] = struct{}{}
				reachTargets = append(reachTargets, domain.RecipientTarget{
					AgentID:   p.AgentID,
					SessionID: p.SessionID,
				})
			}
		}
		if len(reachTargets) > 0 {
			if statuses, rErr := s.repo.ComputeRecipientsStatus(txCtx, reachTargets, now); rErr == nil {
				msg.RecipientsStatus = statuses
			}
		}
		msg.Reminders = conductReminders
		msg.PendingDelivery = pendingDelivery
		msg.PendingDeliveryTotal = pendingDeliveryTotal
		conductCapture.pendingDeliveryTotal = pendingDeliveryTotal

		thread = th
		created = msg
		notifyMach, notifyUsers = collectAudience(th, parts)
		if in.Announcement && th.TeamID != nil && *th.TeamID > 0 {
			if lReader, ok := s.repo.(teamAnnouncementLiaisonReader); ok {
				extraMachines, lErr := lReader.ListTeamListeningLiaisonMachineIDs(txCtx, *th.TeamID)
				if lErr != nil {
					return lErr
				}
				notifyMach = mergeUniqueInt64(notifyMach, extraMachines)
			}
		}
		return nil
	})
	if err != nil {
		recordConductGuardrailBlock(ctx, s.conductRepo, s.logger, actor, in.ThreadID, threadOwnerID, "post_message", now, err)
		return domain.Message{}, err
	}

	evType := "message_created"
	if created.Kind == domain.MessageKindRequest {
		evType = "request_created"
	}
	s.publishThreadEvent(ctx, thread, notifyMach, notifyUsers, evType, map[string]any{
		"thread_id":  thread.ID,
		"message_id": created.ID,
		"kind":       created.Kind,
	}, now)

	if s.hibernatedWaker != nil &&
		thread.State == domain.ThreadStateOpen &&
		thread.ArchivedAt == nil &&
		created.Kind != domain.MessageKindSystem {
		if _, wakeErr := s.hibernatedWaker.WakeHibernatedHandoffsForThread(ctx, thread.ID, created.AuthorSession); wakeErr != nil {
			logger := s.logger
			if logger == nil {
				logger = slog.Default()
			}
			logger.Warn("wake hibernated handoffs after message failed",
				slog.Int64("thread_id", thread.ID),
				slog.Int64("message_id", created.ID),
				slog.String("error", wakeErr.Error()),
			)
		}
	}

	recordPostMessageConduct(ctx, s.conductRepo, s.logger, conductCapture, now)

	return created, nil
}

// ListMessages reads paginated messages from a thread and updates the caller's read receipt.
func (s *MessagingService) ListMessages(ctx context.Context, actor domain.Actor, in ListMessagesInput) (MessagePage, error) {
	thread, part, err := s.loadAuthorizedThread(ctx, actor, in.ThreadID, false)
	if err != nil {
		return MessagePage{}, err
	}

	readsFrom := int64(0)
	if part != nil {
		readsFrom = part.ReadsFrom
	}
	limit := domain.ClampPageLimit(in.Limit)
	msgs, total, err := s.repo.ListMessages(ctx, domain.MessageFilter{
		ThreadID:      thread.ID,
		ReadsFrom:     readsFrom,
		IncludeHidden: in.IncludeHidden,
		Limit:         limit + 1,
		AfterID:       in.AfterID,
		BeforeID:      in.BeforeID,
	})
	if err != nil {
		return MessagePage{}, err
	}

	hasMore := len(msgs) > limit
	if hasMore {
		if in.BeforeID > 0 {
			msgs = msgs[len(msgs)-limit:]
		} else {
			msgs = msgs[:limit]
		}
	}

	if err := s.enrichMessages(ctx, msgs); err != nil {
		return MessagePage{}, err
	}

	var receivedUpto int64
	if len(msgs) > 0 && actor.Kind == domain.ActorSession && actor.SessionID > 0 && part != nil {
		now := s.clock.Now().UTC()
		live, lErr := s.repo.GetSessionLiveness(ctx, actor.SessionID)
		pushed := lErr == nil && live.IsPushDelivered(now)
		if !pushed {
			receivedUpto = msgs[len(msgs)-1].ID
			if err := s.repo.UpsertThreadReceipt(ctx, domain.ThreadReceipt{
				SessionID:    actor.SessionID,
				ThreadID:     thread.ID,
				ReceivedUpto: receivedUpto,
				ReceivedAt:   now,
				Mode:         "poll",
			}); err != nil {
				return MessagePage{}, err
			}
			var reqIDs []int64
			for _, m := range msgs {
				if m.Kind == domain.MessageKindRequest {
					reqIDs = append(reqIDs, m.ID)
				}
			}
			if len(reqIDs) > 0 {
				if err := s.repo.MarkRequestStatusesReceived(ctx, actor.AgentID, actor.SessionID, reqIDs, "poll", now); err != nil {
					return MessagePage{}, err
				}
			}
			if s.bus != nil {
				raw, _ := json.Marshal(map[string]any{
					"thread_id":     thread.ID,
					"session_id":    actor.SessionID,
					"received_upto": receivedUpto,
				})
				ev := ports.Event{
					Type:       "receipt.updated",
					Payload:    raw,
					OccurredAt: now,
				}
				if thread.OwnerUserID != nil && *thread.OwnerUserID > 0 {
					ch := fmt.Sprintf("user_%d", *thread.OwnerUserID)
					ev.Channel = ch
					_ = s.bus.Publish(ctx, ch, ev)
				}
				if thread.TeamID != nil && *thread.TeamID > 0 {
					ch := fmt.Sprintf("team_%d", *thread.TeamID)
					ev.Channel = ch
					_ = s.bus.Publish(ctx, ch, ev)
				}
			}
		}
	}

	var nextCursor string
	if hasMore && len(msgs) > 0 {
		if in.BeforeID > 0 {
			nextCursor = fmt.Sprintf("%d", msgs[0].ID)
		} else {
			nextCursor = fmt.Sprintf("%d", msgs[len(msgs)-1].ID)
		}
	}
	return MessagePage{
		Items:        msgs,
		Total:        total,
		HasMore:      hasMore,
		NextCursor:   nextCursor,
		ReadsFrom:    readsFrom,
		ReceivedUpto: receivedUpto,
	}, nil
}

// ListThreadRequests lists request messages in a thread filtered by state ("open" or "all").
func (s *MessagingService) ListThreadRequests(ctx context.Context, actor domain.Actor, threadID int64, state string, limit int, afterID, beforeID int64) (MessagePage, error) {
	thread, part, err := s.loadAuthorizedThread(ctx, actor, threadID, false)
	if err != nil {
		return MessagePage{}, err
	}
	readsFrom := int64(0)
	if part != nil {
		readsFrom = part.ReadsFrom
	}
	limit = domain.ClampPageLimit(limit)
	msgs, total, err := s.repo.ListThreadRequests(ctx, thread.ID, readsFrom, state, limit+1, afterID, beforeID)
	if err != nil {
		return MessagePage{}, err
	}
	hasMore := len(msgs) > limit
	if hasMore {
		if beforeID > 0 {
			msgs = msgs[len(msgs)-limit:]
		} else {
			msgs = msgs[:limit]
		}
	}
	if err := s.enrichMessages(ctx, msgs); err != nil {
		return MessagePage{}, err
	}
	var nextCursor string
	if hasMore && len(msgs) > 0 {
		if beforeID > 0 {
			nextCursor = fmt.Sprintf("%d", msgs[0].ID)
		} else {
			nextCursor = fmt.Sprintf("%d", msgs[len(msgs)-1].ID)
		}
	}
	return MessagePage{
		Items:      msgs,
		Total:      total,
		HasMore:    hasMore,
		NextCursor: nextCursor,
		ReadsFrom:  readsFrom,
	}, nil
}

// MyRequestPage is a paginated slice of requests targeting the caller.
type MyRequestPage struct {
	Items      []domain.MyRequestItem
	Total      int
	HasMore    bool
	NextCursor string
	AgentID    int64
	SessionID  *int64
}

// ListMyRequests lists request messages targeting the caller's session or whole agent
// across all threads within their scope, filtered by state ("open" or "all").
func (s *MessagingService) ListMyRequests(ctx context.Context, actor domain.Actor, state string, limit int, afterID, beforeID int64) (MyRequestPage, error) {
	if !actor.IsAuthenticated() {
		return MyRequestPage{}, domain.ErrUnauthorized
	}
	state = strings.TrimSpace(state)
	if state == "" {
		state = "open"
	}
	if state != "open" && state != "all" {
		return MyRequestPage{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Invalid request state filter.",
			"Use state=open or state=all.",
			apiv3.FieldProblem{Name: "state", Problem: "must be open or all"},
		)
	}

	id, err := s.resolveActorIdentity(ctx, actor, s.clock.Now().UTC())
	if err != nil {
		return MyRequestPage{}, err
	}

	var teamIDs []int64
	if actor.UserID > 0 {
		teamIDs, err = s.repo.ListUserTeamIDs(ctx, actor.UserID)
		if err != nil {
			return MyRequestPage{}, err
		}
	}

	limit = domain.ClampPageLimit(limit)
	items, total, err := s.repo.ListMyRequests(ctx, domain.MyRequestFilter{
		AgentID:       id.agentID,
		SessionID:     id.sessionID,
		OwnerUserID:   actor.UserID,
		TeamIDs:       teamIDs,
		PlatformAdmin: actor.CanAdmin(),
		State:         state,
		Limit:         limit + 1,
		AfterID:       afterID,
		BeforeID:      beforeID,
	})
	if err != nil {
		return MyRequestPage{}, err
	}

	hasMore := len(items) > limit
	if hasMore {
		if beforeID > 0 {
			items = items[len(items)-limit:]
		} else {
			items = items[:limit]
		}
	}

	if len(items) > 0 {
		msgs := make([]domain.Message, len(items))
		for i := range items {
			msgs[i] = items[i].Message
		}
		if err := s.enrichMessages(ctx, msgs); err != nil {
			return MyRequestPage{}, err
		}
		for i := range items {
			items[i].Message = msgs[i]
		}
	}

	var nextCursor string
	if hasMore && len(items) > 0 {
		if beforeID > 0 {
			nextCursor = fmt.Sprintf("%d", items[0].Message.ID)
		} else {
			nextCursor = fmt.Sprintf("%d", items[len(items)-1].Message.ID)
		}
	}

	return MyRequestPage{
		Items:      items,
		Total:      total,
		HasMore:    hasMore,
		NextCursor: nextCursor,
		AgentID:    id.agentID,
		SessionID:  id.sessionID,
	}, nil
}

// UpdateRequestStatus transitions the caller's request status to in_progress or done.
func (s *MessagingService) UpdateRequestStatus(ctx context.Context, actor domain.Actor, in UpdateRequestStatusInput) (UpdateRequestStatusResult, error) {
	if !actor.IsAuthenticated() {
		return UpdateRequestStatusResult{}, domain.ErrUnauthorized
	}
	now := s.clock.Now().UTC()
	var (
		thread      domain.Thread
		updated     domain.RequestStatus
		allStatuses []domain.RequestStatus
		notifyMach  []int64
		notifyUsers []int64
	)

	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		msg, err := s.repo.GetMessage(txCtx, in.MessageID)
		if err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				return domain.NotFound(
					apiv3.CodeNotFound,
					fmt.Sprintf("Request %d was not found.", in.MessageID),
					"Verify the request message ID and retry.",
				)
			}
			return err
		}
		if msg.Kind != domain.MessageKindRequest {
			return domain.InvalidInput(
				apiv3.CodeInvalidField,
				fmt.Sprintf("Message %d is not a request.", in.MessageID),
				"Provide the ID of a request message.",
			)
		}

		th, _, err := s.loadAuthorizedThread(txCtx, actor, msg.ThreadID, true)
		if err != nil {
			return err
		}
		ident, err := s.resolveActorIdentity(txCtx, actor, now)
		if err != nil {
			return err
		}

		current, err := s.repo.GetRequestStatusForActor(txCtx, msg.ID, ident.agentID, ident.sessionID)
		if err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				return domain.Forbidden(
					apiv3.CodeAccessDenied,
					"You are not a recipient of this request.",
					"Only designated recipients can update the status of a request.",
				)
			}
			return err
		}

		targetState, cleanResult, ref := domain.ValidateRequestTransition(current, in.State, in.Result, in.ETAMinutes)
		if ref != nil {
			return ref
		}

		var (
			startedAt *time.Time
			doneAt    *time.Time
			resultPtr *string
		)
		startedAt = &now
		if targetState == domain.RequestStateDone {
			doneAt = &now
			resultPtr = &cleanResult
		}

		upd, err := s.repo.UpdateRequestStatus(txCtx, current.ID, startedAt, in.ETAMinutes, doneAt, resultPtr)
		if err != nil {
			return err
		}
		upd.AgentName = current.AgentName
		upd.MachineName = current.MachineName
		upd.SessionCode = current.SessionCode

		byMsg, err := s.repo.ListRequestStatusesByMessages(txCtx, []int64{msg.ID})
		if err != nil {
			return err
		}
		parts, err := s.repo.ListParticipants(txCtx, th.ID)
		if err != nil {
			return err
		}

		thread = th
		updated = upd
		allStatuses = byMsg[msg.ID]
		notifyMach, notifyUsers = collectAudience(th, parts)
		return nil
	})
	if err != nil {
		return UpdateRequestStatusResult{}, err
	}

	s.publishThreadEvent(ctx, thread, notifyMach, notifyUsers, "request_status_changed", map[string]any{
		"thread_id":  thread.ID,
		"request_id": in.MessageID,
		"state":      updated.State(),
	}, now)

	return UpdateRequestStatusResult{
		ThreadID:  thread.ID,
		RequestID: in.MessageID,
		Status:    updated,
		All:       allStatuses,
	}, nil
}

// AddReaction adds an emoji reaction from the caller to a thread message.
func (s *MessagingService) AddReaction(ctx context.Context, actor domain.Actor, in ReactionInput) (ReactionResult, error) {
	return s.mutateReaction(ctx, actor, in, true)
}

// RemoveReaction removes an emoji reaction placed by the caller on a thread message.
func (s *MessagingService) RemoveReaction(ctx context.Context, actor domain.Actor, in ReactionInput) (ReactionResult, error) {
	return s.mutateReaction(ctx, actor, in, false)
}

func (s *MessagingService) mutateReaction(ctx context.Context, actor domain.Actor, in ReactionInput, add bool) (ReactionResult, error) {
	if !actor.IsAuthenticated() {
		return ReactionResult{}, domain.ErrUnauthorized
	}
	emoji, ref := domain.ValidateEmoji(in.Emoji)
	if ref != nil {
		return ReactionResult{}, ref
	}

	now := s.clock.Now().UTC()
	var (
		thread      domain.Thread
		changed     bool
		groups      []domain.ReactionGroup
		notifyMach  []int64
		notifyUsers []int64
	)

	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		th, _, err := s.loadAuthorizedThread(txCtx, actor, in.ThreadID, true)
		if err != nil {
			return err
		}
		msg, err := s.repo.GetMessage(txCtx, in.MessageID)
		if err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				return domain.NotFound(
					apiv3.CodeNotFound,
					fmt.Sprintf("Message %d was not found.", in.MessageID),
					"Verify the message ID and retry.",
				)
			}
			return err
		}
		if msg.ThreadID != th.ID {
			return domain.NotFound(
				apiv3.CodeNotFound,
				fmt.Sprintf("Message %d does not belong to thread %d.", in.MessageID, th.ID),
				"Verify the thread and message IDs.",
			)
		}
		if msg.AuthorAgent == nil || msg.Kind == domain.MessageKindSystem {
			return domain.Conflict(
				apiv3.RefusalCode("system_line"),
				fmt.Sprintf("Message %d in thread %d is a system line: reactions only apply to authored messages.", msg.ID, th.ID),
				"React to an agent or human message.",
			)
		}
		if msg.DeletedAt != nil {
			return domain.Conflict(
				apiv3.CodeMessageErased,
				fmt.Sprintf("Message %d in thread %d is deleted.", msg.ID, th.ID),
				"React to another message.",
			)
		}

		ident, err := s.resolveActorIdentity(txCtx, actor, now)
		if err != nil {
			return err
		}

		isOwnMsg := false
		if msg.AuthorSession != nil && ident.sessionID != nil {
			isOwnMsg = *msg.AuthorSession == *ident.sessionID
		} else if msg.AuthorSession == nil && msg.AuthorAgent != nil {
			isOwnMsg = *msg.AuthorAgent == ident.agentID
		}
		if actor.Kind == domain.ActorSession && ident.sessionID != nil && isOwnMsg {
			return domain.Conflict(
				apiv3.CodeOwnMessage,
				fmt.Sprintf("Message %d in thread %d is yours: reactions only apply to other participants' messages.", msg.ID, th.ID),
				"React to another participant's message.",
			)
		}

		if add {
			_, wasAdded, err := s.repo.AddReaction(txCtx, domain.Reaction{
				MessageID: msg.ID,
				ThreadID:  th.ID,
				UserID:    ident.userID,
				AgentID:   ident.agentID,
				SessionID: ident.sessionID,
				Emoji:     emoji,
				CreatedAt: now,
			})
			if err != nil {
				return err
			}
			changed = wasAdded
			if wasAdded && msg.AuthorAgent != nil && !isOwnMsg {
				line := domain.ReactionNotificationLine(ident.handle, emoji, msg.ID, msg.Content)
				if _, err := s.repo.CreateBreadcrumb(txCtx, domain.Breadcrumb{
					ToAgent:   *msg.AuthorAgent,
					ThreadID:  &th.ID,
					Kind:      domain.BreadcrumbKindReaction,
					Line:      line,
					FromAgent: &ident.agentID,
					CreatedAt: now,
					ToSession: msg.AuthorSession,
				}); err != nil {
					return err
				}
			}
		} else {
			removed, err := s.repo.RemoveReaction(txCtx, msg.ID, ident.userID, ident.sessionID, emoji)
			if err != nil {
				return err
			}
			changed = removed
		}

		byMsg, err := s.repo.ListReactionsByMessages(txCtx, []int64{msg.ID})
		if err != nil {
			return err
		}
		parts, err := s.repo.ListParticipants(txCtx, th.ID)
		if err != nil {
			return err
		}

		thread = th
		groups = domain.GroupReactions(byMsg[msg.ID], actor)
		notifyMach, notifyUsers = collectAudience(th, parts)
		return nil
	})
	if err != nil {
		return ReactionResult{}, err
	}

	if changed {
		s.publishThreadEvent(ctx, thread, notifyMach, notifyUsers, "reaction_changed", map[string]any{
			"thread_id":  thread.ID,
			"message_id": in.MessageID,
			"emoji":      emoji,
			"set":        add,
		}, now)
	}

	return ReactionResult{
		ThreadID:  thread.ID,
		MessageID: in.MessageID,
		Emoji:     emoji,
		Set:       add,
		Changed:   changed,
		Groups:    groups,
	}, nil
}

// CreateWakeup schedules a durable reminder on a thread.
func (s *MessagingService) CreateWakeup(ctx context.Context, actor domain.Actor, in CreateWakeupInput) (CreateWakeupResult, error) {
	if !actor.IsAuthenticated() {
		return CreateWakeupResult{}, domain.ErrUnauthorized
	}
	body, ref := domain.ValidateWakeupBody(in.Body)
	if ref != nil {
		return CreateWakeupResult{}, ref
	}
	now := s.clock.Now().UTC()
	sched, ref := domain.ParseWakeupScheduleSpec(domain.WakeupScheduleSpec{
		In:            in.In,
		To:            in.To,
		At:            in.At,
		Every:         in.Every,
		EveryInterval: in.EveryInterval,
		Until:         in.Until,
		Times:         in.Times,
		Location:      s.location,
	}, now)
	if ref != nil {
		return CreateWakeupResult{}, ref
	}
	firstFire := sched.FirstFireAt
	intervalSec := sched.IntervalSeconds
	endsAt := sched.EndsAt

	var (
		thread      domain.Thread
		created     domain.Wakeup
		sysMsgID    int64
		notifyMach  []int64
		notifyUsers []int64
	)

	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		th, _, err := s.loadAuthorizedThread(txCtx, actor, in.ThreadID, true)
		if err != nil {
			return err
		}
		if th.State == domain.ThreadStateClosed {
			return domain.Conflict(
				apiv3.CodeThreadClosed,
				"Cannot schedule a wakeup on a closed thread.",
				"Reopen the thread first.",
			)
		}
		if th.State == domain.ThreadStateArchived {
			return domain.Conflict(
				apiv3.CodeThreadArchived,
				"Cannot schedule a wakeup on an archived thread.",
				"Open a new thread instead.",
			)
		}

		ident, err := s.resolveActorIdentity(txCtx, actor, now)
		if err != nil {
			return err
		}

		nextFire := firstFire
		wk, err := s.repo.CreateWakeup(txCtx, domain.Wakeup{
			ThreadID:        th.ID,
			Body:            body,
			FirstFireAt:     firstFire,
			IntervalSeconds: intervalSec,
			Days:            sched.Days,
			EndsAt:          endsAt,
			NextFireAt:      &nextFire,
			SetByAgent:      ident.agentID,
			SetBySession:    ident.sessionID,
			SetAt:           now,
			State:           domain.WakeupStateActive,
		})
		if err != nil {
			return err
		}

		sysMsg, err := s.repo.CreateMessage(txCtx, domain.Message{
			ThreadID:        th.ID,
			OwnerUserID:     th.OwnerUserID,
			TeamID:          th.TeamID,
			Kind:            domain.MessageKindSystem,
			CausedByAgent:   &ident.agentID,
			CausedBySession: ident.sessionID,
			Content:         fmt.Sprintf("Wakeup #%d scheduled for %s.", wk.Number, wk.FirstFireAt.UTC().Format(time.RFC3339)),
			Event:           "wake",
			CreatedAt:       now,
		})
		if err != nil {
			return err
		}
		if err := s.repo.UpdateThreadLastActivity(txCtx, th.ID, &sysMsg.ID, now); err != nil {
			return err
		}

		parts, err := s.repo.ListParticipants(txCtx, th.ID)
		if err != nil {
			return err
		}
		thread = th
		created = wk
		sysMsgID = sysMsg.ID
		notifyMach, notifyUsers = collectAudience(th, parts)
		return nil
	})
	if err != nil {
		return CreateWakeupResult{}, err
	}

	s.publishThreadEvent(ctx, thread, notifyMach, notifyUsers, "wakeup_scheduled", map[string]any{
		"thread_id": thread.ID,
		"number":    created.Number,
	}, now)

	return CreateWakeupResult{
		Wakeup:          created,
		SystemMessageID: sysMsgID,
	}, nil
}

// ListWakeups returns active (or all) wakeups on a thread.
func (s *MessagingService) ListWakeups(ctx context.Context, actor domain.Actor, threadID int64, includeAll bool) ([]domain.Wakeup, error) {
	th, _, err := s.loadAuthorizedThread(ctx, actor, threadID, false)
	if err != nil {
		return nil, err
	}
	return s.repo.ListWakeups(ctx, th.ID, includeAll)
}

// DeleteWakeup withdraws an active wakeup by its thread-local number.
func (s *MessagingService) DeleteWakeup(ctx context.Context, actor domain.Actor, threadID int64, number int) (DeleteWakeupResult, error) {
	if !actor.IsAuthenticated() {
		return DeleteWakeupResult{}, domain.ErrUnauthorized
	}
	if number <= 0 {
		return DeleteWakeupResult{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Wakeup number must be a positive integer.",
			"Provide a valid wakeup number.",
			apiv3.FieldProblem{Name: "number", Problem: "must be a positive integer"},
		)
	}
	now := s.clock.Now().UTC()
	var (
		thread      domain.Thread
		sysMsgID    int64
		notifyMach  []int64
		notifyUsers []int64
	)

	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		th, _, err := s.loadAuthorizedThread(txCtx, actor, threadID, true)
		if err != nil {
			return err
		}
		ident, err := s.resolveActorIdentity(txCtx, actor, now)
		if err != nil {
			return err
		}

		if _, err := s.repo.WithdrawWakeup(txCtx, th.ID, number, "withdrawn", now); err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				return domain.NotFound(
					apiv3.CodeNotFound,
					fmt.Sprintf("Wakeup #%d was not found in thread %d.", number, th.ID),
					"List active wakeups to verify the wakeup number.",
				)
			}
			if errors.Is(err, domain.ErrConflict) {
				return domain.Conflict(
					apiv3.CodeWakeFinished,
					fmt.Sprintf("Wakeup #%d is already finished or withdrawn.", number),
					"No further action is needed.",
				)
			}
			return err
		}

		sysMsg, err := s.repo.CreateMessage(txCtx, domain.Message{
			ThreadID:        th.ID,
			OwnerUserID:     th.OwnerUserID,
			TeamID:          th.TeamID,
			Kind:            domain.MessageKindSystem,
			CausedByAgent:   &ident.agentID,
			CausedBySession: ident.sessionID,
			Content:         fmt.Sprintf("Wakeup #%d withdrawn.", number),
			Event:           "wake",
			CreatedAt:       now,
		})
		if err != nil {
			return err
		}
		if err := s.repo.UpdateThreadLastActivity(txCtx, th.ID, &sysMsg.ID, now); err != nil {
			return err
		}

		parts, err := s.repo.ListParticipants(txCtx, th.ID)
		if err != nil {
			return err
		}
		thread = th
		sysMsgID = sysMsg.ID
		notifyMach, notifyUsers = collectAudience(th, parts)
		return nil
	})
	if err != nil {
		return DeleteWakeupResult{}, err
	}

	s.publishThreadEvent(ctx, thread, notifyMach, notifyUsers, "wakeup_withdrawn", map[string]any{
		"thread_id": thread.ID,
		"number":    number,
	}, now)

	return DeleteWakeupResult{
		ThreadID:        thread.ID,
		Number:          number,
		SystemMessageID: sysMsgID,
	}, nil
}

// SetThreadGoal sets or updates a thread's goal. Resubmitting the unchanged
// goal is treated identically to ConfirmThreadGoal.
func (s *MessagingService) SetThreadGoal(
	ctx context.Context,
	actor domain.Actor,
	threadID int64,
	goal string,
	requireOperable bool,
) (domain.ThreadGoalResult, error) {
	return s.applyThreadGoal(ctx, actor, threadID, goal, false, requireOperable)
}

// ConfirmThreadGoal confirms that a thread's current goal still holds without
// rewriting its text, recording an attributed silent system line and resetting
// goal_reviewed_at without bumping last_activity_at.
func (s *MessagingService) ConfirmThreadGoal(
	ctx context.Context,
	actor domain.Actor,
	threadID int64,
	requireOperable bool,
) (domain.ThreadGoalResult, error) {
	return s.applyThreadGoal(ctx, actor, threadID, "", true, requireOperable)
}

// CountGoalMessagesSince returns the number of non-system, non-deleted,
// non-archived messages posted in threadID strictly after since.
func (s *MessagingService) CountGoalMessagesSince(ctx context.Context, threadID int64, since time.Time) (int, error) {
	return s.repo.CountNonSystemMessagesSince(ctx, threadID, since)
}

func (s *MessagingService) applyThreadGoal(
	ctx context.Context,
	actor domain.Actor,
	threadID int64,
	requestedGoal string,
	confirmOnly bool,
	requireOperable bool,
) (domain.ThreadGoalResult, error) {
	if !actor.IsAuthenticated() || actor.Kind == domain.ActorGateway {
		return domain.ThreadGoalResult{}, domain.ErrUnauthorized
	}
	if !confirmOnly {
		if _, err := domain.ValidateGoal(requestedGoal); err != nil {
			return domain.ThreadGoalResult{}, err
		}
	}

	now := s.clock.Now().UTC()
	var (
		res           domain.ThreadGoalResult
		th            domain.Thread
		notifyMach    []int64
		notifyUsers   []int64
		goalAgentID   *int64
		goalSessionID *int64
		goalOwnerID   *int64
	)

	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		if err := s.repo.LockThread(txCtx, threadID); err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				return domain.NotFound(
					apiv3.CodeNotFound,
					fmt.Sprintf("Thread %d was not found.", threadID),
					"Verify the thread ID and retry.",
				)
			}
			return err
		}
		loaded, _, err := s.loadAuthorizedThread(txCtx, actor, threadID, true)
		if err != nil {
			return err
		}
		if requireOperable && actor.Kind == domain.ActorOperator && !actor.PlatformAdmin {
			operable := false
			switch loaded.Scope {
			case domain.ThreadScopePersonal:
				operable = loaded.OwnerUserID != nil && *loaded.OwnerUserID == actor.UserID
			case domain.ThreadScopeTeam:
				if loaded.TeamID != nil && *loaded.TeamID > 0 {
					isMember, mErr := s.repo.IsTeamMember(txCtx, *loaded.TeamID, actor.UserID)
					if mErr != nil {
						return mErr
					}
					operable = isMember
				}
			}
			if !operable {
				return domain.Forbidden(
					apiv3.CodeThreadNotOperable,
					fmt.Sprintf("Thread %d is not yours: closing, renaming, setting the goal or reopening is reserved to its owner (personal thread) or to the members of its team (team thread).", loaded.ID),
					"Ask its owner or a member of its team.",
				).WithDetails(map[string]any{"thread_id": loaded.ID})
			}
		}
		if loaded.State == domain.ThreadStateArchived {
			return domain.Conflict(
				apiv3.CodeThreadArchived,
				"Archived threads cannot be modified.",
				"Choose an active thread.",
			)
		}

		decision, err := domain.DecideGoalUpdate(loaded.ID, loaded.Goal, requestedGoal, confirmOnly)
		if err != nil {
			return err
		}

		ident, err := s.resolveActorIdentity(txCtx, actor, now)
		if err != nil {
			return err
		}
		authorHandle := strings.TrimSpace(ident.handle)
		var causedByAgent *int64
		if ident.agentID > 0 {
			aid := ident.agentID
			causedByAgent = &aid
		}

		evData := map[string]any{
			"goal": decision.TargetGoal,
			"but":  decision.TargetGoal,
		}
		if authorHandle != "" {
			evData["qui"] = authorHandle
		}
		content := "Thread goal set: " + decision.TargetGoal
		if decision.Confirmed {
			evData["confirmed"] = true
			if authorHandle != "" {
				content = fmt.Sprintf("Thread goal confirmed by %s: %s", authorHandle, decision.TargetGoal)
			} else {
				content = "Thread goal confirmed: " + decision.TargetGoal
			}
		} else if decision.OldGoal != "" {
			evData["ancien"] = decision.OldGoal
			evData["old"] = decision.OldGoal
		}
		rawEventData, err := json.Marshal(evData)
		if err != nil {
			return fmt.Errorf("marshal goal event data: %w", err)
		}

		sysMsgID, err := s.repo.ApplyThreadGoal(txCtx, ports.ApplyThreadGoalInput{
			ThreadID:         loaded.ID,
			OwnerUserID:      loaded.OwnerUserID,
			TeamID:           loaded.TeamID,
			Goal:             decision.TargetGoal,
			Confirmed:        decision.Confirmed,
			ReviewedAt:       now,
			ReviewedBy:       authorHandle,
			CausedByAgent:    causedByAgent,
			CausedBySession:  ident.sessionID,
			SystemContent:    content,
			SystemEventData:  rawEventData,
			BumpLastActivity: !decision.Confirmed,
		})
		if err != nil {
			return err
		}

		parts, err := s.repo.ListParticipants(txCtx, loaded.ID)
		if err != nil {
			return err
		}
		notifyMach, notifyUsers = collectAudience(loaded, parts)
		th = loaded
		goalAgentID = causedByAgent
		goalSessionID = ident.sessionID
		goalOwnerID = resolveOwnerID(loaded.OwnerUserID, actor.UserID)
		res = domain.ThreadGoalResult{
			ThreadID:        loaded.ID,
			Subject:         loaded.Subject,
			State:           loaded.State,
			Goal:            decision.TargetGoal,
			Confirmed:       decision.Confirmed,
			ReviewedAt:      now,
			ReviewedBy:      authorHandle,
			SystemMessageID: sysMsgID,
		}
		return nil
	})
	if err != nil {
		return domain.ThreadGoalResult{}, err
	}

	s.publishThreadEvent(ctx, th, notifyMach, notifyUsers, "message.created", map[string]any{
		"thread_id":  res.ThreadID,
		"message_id": res.SystemMessageID,
	}, now)

	origin := "set_goal"
	if res.Confirmed {
		origin = "confirm_goal"
	}
	recordGoalConduct(ctx, s.conductRepo, s.logger, res.ThreadID, res.Goal, res.Confirmed, origin, goalAgentID, goalSessionID, goalOwnerID, now)
	return res, nil
}

// CloseThread closes an open thread with a conclusion, enforcing pre-flight
// confirmation when open requests remain.
func (s *MessagingService) CloseThread(ctx context.Context, actor domain.Actor, in CloseThreadInput) (domain.ThreadDetail, error) {
	if !actor.IsAuthenticated() {
		return domain.ThreadDetail{}, domain.ErrUnauthorized
	}
	now := s.clock.Now().UTC()
	var (
		closed        domain.Thread
		parts         []domain.ThreadParticipant
		notifyMach    []int64
		notifyUsers   []int64
		threadOwnerID *int64
	)

	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		if err := s.repo.LockThread(txCtx, in.ThreadID); err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				return domain.NotFound(
					apiv3.CodeNotFound,
					fmt.Sprintf("Thread %d was not found.", in.ThreadID),
					"Verify the thread ID and retry.",
				)
			}
			return err
		}
		th, _, err := s.loadAuthorizedThread(txCtx, actor, in.ThreadID, true)
		if err != nil {
			return err
		}
		threadOwnerID = th.OwnerUserID
		pending, err := s.repo.CountPendingRequests(txCtx, th.ID)
		if err != nil {
			return err
		}
		conclusion, ref := domain.ValidateThreadClose(th, in.Conclusion, in.Confirm, pending)
		if ref != nil {
			return ref
		}

		ident, err := s.resolveActorIdentity(txCtx, actor, now)
		if err != nil {
			return err
		}

		reason := "voluntary"
		if actor.Kind == domain.ActorOperator {
			reason = "operator"
		}
		updated, err := s.repo.CloseThread(txCtx, th.ID, ident.agentID, reason, conclusion, now)
		if err != nil {
			return err
		}
		var revokedBy *int64
		if actor.UserID > 0 {
			uid := actor.UserID
			revokedBy = &uid
		}
		if err := s.repo.RevokeThreadAgentGrants(txCtx, th.ID, revokedBy, now); err != nil {
			return err
		}
		if err := s.repo.CancelPendingAgentInvitesForThread(txCtx, th.ID, now); err != nil {
			return err
		}
		if stopper, ok := s.repo.(threadWakeupStopper); ok {
			stoppedNumbers, err := stopper.StopActiveWakeupsForThread(txCtx, th.ID, "thread_closed", now)
			if err != nil {
				return err
			}
			for _, num := range stoppedNumbers {
				evData, _ := json.Marshal(map[string]any{
					"what":   "stopped",
					"n":      num,
					"reason": "thread_closed",
				})
				if _, err := s.repo.CreateMessage(txCtx, domain.Message{
					ThreadID:        th.ID,
					OwnerUserID:     th.OwnerUserID,
					TeamID:          th.TeamID,
					Kind:            domain.MessageKindSystem,
					CausedByAgent:   &ident.agentID,
					CausedBySession: ident.sessionID,
					Content:         fmt.Sprintf("Wake-up #%d stopped (thread_closed).", num),
					Event:           "wake",
					EventData:       evData,
					CreatedAt:       now,
				}); err != nil {
					return err
				}
			}
		}

		sysMsg, err := s.repo.CreateMessage(txCtx, domain.Message{
			ThreadID:        th.ID,
			OwnerUserID:     th.OwnerUserID,
			TeamID:          th.TeamID,
			Kind:            domain.MessageKindSystem,
			CausedByAgent:   &ident.agentID,
			CausedBySession: ident.sessionID,
			Content:         fmt.Sprintf("Thread closed: %s", conclusion),
			Event:           "closed",
			CreatedAt:       now,
		})
		if err != nil {
			return err
		}
		if err := s.repo.UpdateThreadLastActivity(txCtx, th.ID, &sysMsg.ID, now); err != nil {
			return err
		}
		updated.LastMessageID = &sysMsg.ID

		if _, err := s.repo.CreateDecision(txCtx, domain.Decision{
			ThreadID:    th.ID,
			Kind:        "close",
			Text:        conclusion,
			SaidByHuman: actor.Kind == domain.ActorOperator,
			AuthorAgent: &ident.agentID,
			SessionID:   ident.sessionID,
			MessageID:   &sysMsg.ID,
			CreatedAt:   now,
		}); err != nil {
			return err
		}

		allParts, err := s.repo.ListParticipants(txCtx, th.ID)
		if err != nil {
			return err
		}
		closed = updated
		parts = allParts
		notifyMach, notifyUsers = collectAudience(updated, allParts)
		return nil
	})
	if err != nil {
		recordConductGuardrailBlock(ctx, s.conductRepo, s.logger, actor, in.ThreadID, threadOwnerID, "close_thread", now, err)
		return domain.ThreadDetail{}, err
	}

	s.publishThreadEvent(ctx, closed, notifyMach, notifyUsers, "thread_state_changed", map[string]any{
		"thread_id": closed.ID,
		"state":     closed.State,
	}, now)

	return s.buildThreadDetail(ctx, closed, parts)
}

// ReopenThread reopens a closed thread.
func (s *MessagingService) ReopenThread(ctx context.Context, actor domain.Actor, in ReopenThreadInput) (domain.ThreadDetail, error) {
	if !actor.IsAuthenticated() {
		return domain.ThreadDetail{}, domain.ErrUnauthorized
	}
	now := s.clock.Now().UTC()
	var (
		reopened    domain.Thread
		parts       []domain.ThreadParticipant
		notifyMach  []int64
		notifyUsers []int64
	)

	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		if err := s.repo.LockThread(txCtx, in.ThreadID); err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				return domain.NotFound(
					apiv3.CodeNotFound,
					fmt.Sprintf("Thread %d was not found.", in.ThreadID),
					"Verify the thread ID and retry.",
				)
			}
			return err
		}
		th, _, err := s.loadAuthorizedThread(txCtx, actor, in.ThreadID, true)
		if err != nil {
			return err
		}
		reason, ref := domain.ValidateThreadReopen(th, in.Reason)
		if ref != nil {
			return ref
		}
		ident, err := s.resolveActorIdentity(txCtx, actor, now)
		if err != nil {
			return err
		}

		updated, err := s.repo.ReopenThread(txCtx, th.ID, now)
		if err != nil {
			return err
		}

		content := "Thread reopened."
		if reason != "" {
			content = fmt.Sprintf("Thread reopened: %s", reason)
		}
		sysMsg, err := s.repo.CreateMessage(txCtx, domain.Message{
			ThreadID:        th.ID,
			OwnerUserID:     th.OwnerUserID,
			TeamID:          th.TeamID,
			Kind:            domain.MessageKindSystem,
			CausedByAgent:   &ident.agentID,
			CausedBySession: ident.sessionID,
			Content:         content,
			Event:           "reopened",
			CreatedAt:       now,
		})
		if err != nil {
			return err
		}
		if err := s.repo.UpdateThreadLastActivity(txCtx, th.ID, &sysMsg.ID, now); err != nil {
			return err
		}
		updated.LastMessageID = &sysMsg.ID

		decisionText := reason
		if decisionText == "" {
			decisionText = "Thread reopened"
		}
		if _, err := s.repo.CreateDecision(txCtx, domain.Decision{
			ThreadID:    th.ID,
			Kind:        "reopen",
			Text:        decisionText,
			SaidByHuman: actor.Kind == domain.ActorOperator,
			AuthorAgent: &ident.agentID,
			SessionID:   ident.sessionID,
			MessageID:   &sysMsg.ID,
			CreatedAt:   now,
		}); err != nil {
			return err
		}

		allParts, err := s.repo.ListParticipants(txCtx, th.ID)
		if err != nil {
			return err
		}
		reopened = updated
		parts = allParts
		notifyMach, notifyUsers = collectAudience(updated, allParts)
		return nil
	})
	if err != nil {
		return domain.ThreadDetail{}, err
	}

	s.publishThreadEvent(ctx, reopened, notifyMach, notifyUsers, "thread_state_changed", map[string]any{
		"thread_id": reopened.ID,
		"state":     reopened.State,
	}, now)

	return s.buildThreadDetail(ctx, reopened, parts)
}

// CanReadThread reports whether actor may read threadID under the exact
// authorization rule of MessagingService (participant or free-access thread in
// scope for sessions; visible personal/team membership for operators). Access
// refusals return (false, nil); unexpected storage errors are propagated so
// callers fail closed.
func (s *MessagingService) CanReadThread(ctx context.Context, actor domain.Actor, threadID int64) (bool, error) {
	_, _, err := s.loadAuthorizedThreadWithJoin(ctx, actor, threadID, false, true)
	if err == nil {
		return true, nil
	}
	var ref *domain.Refusal
	if errors.As(err, &ref) ||
		errors.Is(err, domain.ErrNotFound) ||
		errors.Is(err, domain.ErrForbidden) ||
		errors.Is(err, domain.ErrUnauthorized) {
		return false, nil
	}
	return false, err
}

func (s *MessagingService) loadAuthorizedThread(ctx context.Context, actor domain.Actor, threadID int64, requireWrite bool) (domain.Thread, *domain.ThreadParticipant, error) {
	return s.loadAuthorizedThreadWithJoin(ctx, actor, threadID, requireWrite, false)
}

func (s *MessagingService) loadAuthorizedThreadWithJoin(ctx context.Context, actor domain.Actor, threadID int64, requireWrite bool, allowFreeJoin bool) (domain.Thread, *domain.ThreadParticipant, error) {
	if !actor.IsAuthenticated() {
		return domain.Thread{}, nil, domain.ErrUnauthorized
	}
	th, err := s.repo.GetThread(ctx, threadID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.Thread{}, nil, domain.NotFound(
				apiv3.CodeNotFound,
				fmt.Sprintf("Thread %d was not found.", threadID),
				"Verify the thread ID and retry.",
			)
		}
		return domain.Thread{}, nil, err
	}

	// Gateway actors are strictly scoped to their bound thread.
	if actor.Kind == domain.ActorGateway {
		if actor.GatewayThreadID != th.ID {
			return domain.Thread{}, nil, domain.Forbidden(
				apiv3.CodeOutOfScope,
				"This gateway credential is not authorized for this thread.",
				"Use the thread associated with your gateway token.",
			)
		}
		return th, nil, nil
	}

	// Multi-org / multi-tenant scope enforcement.
	// Personal threads are strictly private to their owner.
	// Team threads with team_visibility='participants' are strictly hidden from
	// non-participating team members and non-participating liaisons (404 no enumeration).
	// Rule 12 grants owners visibility only for admitted participations.
	notFoundErr := func() error {
		return domain.NotFound(
			apiv3.CodeNotFound,
			fmt.Sprintf("Thread %d was not found.", threadID),
			"Verify the thread ID and retry.",
		)
	}

	var part *domain.ThreadParticipant
	if actor.Kind == domain.ActorSession {
		var admitted bool
		switch th.Scope {
		case domain.ThreadScopePersonal:
			admitted = th.OwnerUserID != nil && *th.OwnerUserID == actor.UserID
		case domain.ThreadScopeTeam:
			if th.TeamID != nil && *th.TeamID > 0 && actor.AgentID > 0 {
				if actor.SessionID > 0 {
					sid := actor.SessionID
					ok, err := s.repo.HasActiveLiaisonAvailability(ctx, actor.AgentID, *th.TeamID, &sid, "any")
					if err != nil {
						return domain.Thread{}, nil, err
					}
					admitted = ok
				}
				if !admitted {
					ok, err := s.repo.HasActiveThreadAgentGrant(ctx, th.ID, actor.AgentID)
					if err != nil {
						return domain.Thread{}, nil, err
					}
					admitted = ok
				}
			}
		}
		if !admitted {
			return domain.Thread{}, nil, notFoundErr()
		}

		if actor.AgentID > 0 {
			sid := actor.SessionID
			p, found, err := s.repo.FindParticipant(ctx, th.ID, actor.AgentID, &sid)
			if err != nil {
				return domain.Thread{}, nil, err
			}
			if found {
				part = &p
			}
		}
		if part == nil {
			if th.Scope == domain.ThreadScopeTeam && th.TeamVisibility == "participants" {
				return domain.Thread{}, nil, notFoundErr()
			}
			if !allowFreeJoin || th.Access != domain.ThreadAccessFree {
				return domain.Thread{}, nil, domain.Forbidden(
					apiv3.CodeNotParticipant,
					fmt.Sprintf("You are not a participant of thread %d.", th.ID),
					"Ask a participant to invite you or join the thread first.",
				)
			}
		}
		return th, part, nil
	}

	var sees bool
	switch th.Scope {
	case domain.ThreadScopePersonal:
		sees = th.OwnerUserID != nil && *th.OwnerUserID == actor.UserID
	case domain.ThreadScopeTeam:
		if th.TeamID != nil && *th.TeamID > 0 && actor.UserID > 0 {
			if th.TeamVisibility != "participants" {
				if actor.PlatformAdmin {
					sees = true
				} else {
					isMember, err := s.repo.IsTeamMember(ctx, *th.TeamID, actor.UserID)
					if err != nil {
						return domain.Thread{}, nil, err
					}
					sees = isMember
				}
			}
			if !sees {
				isHumanPart, err := s.repo.UserIsHumanParticipantInThread(ctx, th.ID, actor.UserID)
				if err != nil {
					return domain.Thread{}, nil, err
				}
				sees = isHumanPart
			}
			if !sees {
				hasAdmittedAgent, err := s.repo.UserHasAdmittedAgentInThread(ctx, th.ID, actor.UserID)
				if err != nil {
					return domain.Thread{}, nil, err
				}
				sees = hasAdmittedAgent
			}
		}
	default:
		sees = actor.PlatformAdmin
	}

	if !sees {
		return domain.Thread{}, nil, notFoundErr()
	}
	if requireWrite && actor.Kind == domain.ActorMachine {
		return domain.Thread{}, nil, domain.Forbidden(
			apiv3.CodeSessionRequired,
			"An active session header is required to write in a thread.",
			"Provide X-Agora-Session alongside X-Agora-Token.",
		)
	}

	return th, part, nil
}

func (s *MessagingService) resolveActorIdentity(ctx context.Context, actor domain.Actor, now time.Time) (resolvedActorIdentity, error) {
	switch actor.Kind {
	case domain.ActorSession:
		if actor.AgentID <= 0 || actor.SessionID <= 0 {
			return resolvedActorIdentity{}, domain.Forbidden(
				apiv3.CodeSessionRequired,
				"A valid session is required for this operation.",
				"Declare a session and pass X-Agora-Session.",
			)
		}
		sid := actor.SessionID
		return resolvedActorIdentity{
			agentID:   actor.AgentID,
			sessionID: &sid,
			handle:    actor.Handle(),
		}, nil
	case domain.ActorOperator:
		if s.auth == nil || actor.UserID <= 0 {
			return resolvedActorIdentity{}, domain.ErrUnauthorized
		}
		user, err := s.auth.GetUserByID(ctx, actor.UserID)
		if err != nil {
			return resolvedActorIdentity{}, err
		}
		agent, err := s.repo.EnsureHumanAgent(ctx, user, now)
		if err != nil {
			return resolvedActorIdentity{}, err
		}
		uid := user.ID
		return resolvedActorIdentity{
			agentID: agent.ID,
			userID:  &uid,
			handle:  user.Login + "@agora",
		}, nil
	default:
		return resolvedActorIdentity{}, domain.Forbidden(
			apiv3.CodeSessionRequired,
			"An active session or operator account is required for this operation.",
			"Provide X-Agora-Session or an interface session cookie.",
		)
	}
}

func (s *MessagingService) verifyParticipantAdmission(
	ctx context.Context,
	threadID int64,
	scope string,
	ownerUserID *int64,
	teamID *int64,
	target resolvedTarget,
) error {
	switch scope {
	case domain.ThreadScopeTeam:
		if teamID == nil || *teamID <= 0 {
			return domain.Forbidden(
				apiv3.CodeOutOfScope,
				"Team thread is missing a valid team scope.",
				"Select a valid team for this thread.",
			)
		}
		if isHumanAgentType(target.agentType) {
			if target.ownerUserID <= 0 {
				return domain.Forbidden(
					apiv3.CodeOutOfScope,
					"This user is not a member of the thread's team.",
					"Only members of the team can participate in a team thread.",
				)
			}
			isMember, err := s.repo.IsTeamMember(ctx, *teamID, target.ownerUserID)
			if err != nil {
				return err
			}
			if !isMember {
				return domain.Forbidden(
					apiv3.CodeOutOfScope,
					"This user is not a member of the thread's team.",
					"Only members of the team can participate in a team thread.",
				)
			}
			return nil
		}
		var available bool
		if target.sessionID != nil && *target.sessionID > 0 {
			var err error
			available, err = s.repo.HasActiveLiaisonAvailability(ctx, target.agentID, *teamID, target.sessionID, "listen")
			if err != nil {
				return err
			}
		} else {
			lsid, _, _, ended, found, err := s.repo.GetActiveListeningLiaison(ctx, target.agentID, *teamID)
			if err != nil {
				return err
			}
			if found && lsid == nil && !ended {
				available = true
			}
		}
		if !available && threadID > 0 {
			var err error
			available, err = s.repo.HasActiveThreadAgentGrant(ctx, threadID, target.agentID)
			if err != nil {
				return err
			}
		}
		if !available {
			return domain.Forbidden(
				apiv3.CodeOutOfScope,
				"This agent does not have an active availability for this team.",
				"Grant an active team availability for this agent before adding it to a team thread.",
			)
		}
		return nil

	case domain.ThreadScopePersonal:
		if ownerUserID == nil || target.ownerUserID != *ownerUserID {
			return domain.Forbidden(
				apiv3.CodeOutOfScope,
				"Only agents owned by the thread owner can participate in a personal thread.",
				"Open a team thread to collaborate with teammates or their available agents.",
			)
		}
		return nil
	}
	return nil
}

func (s *MessagingService) resolveTargetInScope(ctx context.Context, actor domain.Actor, raw string, threadID int64, teamID *int64) (resolvedTarget, error) {
	base := strings.TrimSpace(raw)
	if idx := strings.IndexByte(base, '#'); idx >= 0 {
		base = strings.TrimSpace(base[:idx])
	}
	if agentID, ok := domain.ParsePublicAgentRef(base); ok {
		if threadID <= 0 {
			return resolvedTarget{}, domain.NotFound(
				apiv3.CodeUnknownAgent,
				fmt.Sprintf("No declared identity matches %q.", raw),
				"Use agent:<id> only for a participant of the current thread, or dispo:<n> for a team availability.",
			)
		}
		parts, err := s.repo.ListParticipants(ctx, threadID)
		if err != nil {
			return resolvedTarget{}, err
		}
		var matched *domain.ThreadParticipant
		for i := range parts {
			if parts[i].AgentID != agentID {
				continue
			}
			if matched == nil || (matched.SessionID == nil && parts[i].SessionID != nil) {
				p := parts[i]
				matched = &p
			}
		}
		if matched == nil {
			return resolvedTarget{}, domain.NotFound(
				apiv3.CodeUnknownAgent,
				fmt.Sprintf("No declared identity matches %q.", raw),
				"Check the participant reference in this thread.",
			)
		}
		return resolvedTarget{
			agentID:     matched.AgentID,
			sessionID:   matched.SessionID,
			machineID:   matched.MachineID,
			ownerUserID: matched.OwnerUserID,
			agentName:   matched.AgentName,
			agentType:   matched.AgentType,
			handle:      matched.Ref(),
			sessionRole: matched.SessionRole,
		}, nil
	}
	if strings.HasPrefix(strings.ToLower(base), "dispo:") {
		idStr := strings.TrimSpace(base[len("dispo:"):])
		availID, parseErr := strconv.ParseInt(idStr, 10, 64)
		if parseErr != nil || availID <= 0 || teamID == nil || *teamID <= 0 {
			return resolvedTarget{}, domain.NotFound(
				apiv3.CodeUnknownAgent,
				fmt.Sprintf("No declared identity matches %q.", raw),
				"Check the agent handle or dispo:<n> reference.",
			)
		}
		agent, machineName, lsid, sCode, sRole, ended, err := s.repo.ResolveTeamAvailabilityByID(ctx, availID, *teamID)
		if err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				return resolvedTarget{}, domain.NotFound(
					apiv3.CodeUnknownAgent,
					fmt.Sprintf("No declared identity matches %q.", raw),
					"Check the agent handle or dispo:<n> reference.",
				)
			}
			return resolvedTarget{}, err
		}
		if lsid == nil || *lsid <= 0 || ended {
			return resolvedTarget{}, domain.Conflict(
				"liaison_absente",
				"This agent's liaison session is not open: it cannot join the thread.",
				"Ask its owner to restart its liaison session.",
			)
		}
		var ownerUID int64
		if agent.UserID != nil {
			ownerUID = *agent.UserID
		}
		handle := agent.Name + "@" + machineName
		if sCode != "" {
			handle += "#" + sCode
		}
		return resolvedTarget{
			agentID:     agent.ID,
			sessionID:   lsid,
			machineID:   agent.MachineID,
			ownerUserID: ownerUID,
			agentName:   agent.Name,
			agentType:   agent.AgentType,
			handle:      handle,
			sessionRole: sRole,
		}, nil
	}

	target, err := s.resolveTarget(ctx, actor, raw)
	if err != nil {
		return resolvedTarget{}, err
	}
	if teamID != nil && *teamID > 0 && !isHumanAgentType(target.agentType) && target.sessionID == nil {
		lsid, sCode, sRole, ended, found, lErr := s.repo.GetActiveListeningLiaison(ctx, target.agentID, *teamID)
		if lErr != nil {
			return resolvedTarget{}, lErr
		}
		if found && lsid != nil && *lsid > 0 {
			if ended {
				return resolvedTarget{}, domain.Conflict(
					"liaison_absente",
					"This agent's liaison session is not open: it cannot join the thread.",
					"Ask its owner to restart its liaison session.",
				)
			}
			target.sessionID = lsid
			target.sessionRole = sRole
			if sCode != "" {
				target.handle = target.handle + "#" + sCode
			}
		}
	}
	return target, nil
}

func (s *MessagingService) resolveTarget(ctx context.Context, actor domain.Actor, raw string) (resolvedTarget, error) {
	parsed, ref := domain.ParseAgentTarget(raw)
	if ref != nil {
		return resolvedTarget{}, ref
	}

	if parsed.SessionCode != "" {
		sess, err := s.repo.ResolveSessionByCode(ctx, actor.UserID, parsed.SessionCode)
		if err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				return resolvedTarget{}, domain.NotFound(
					apiv3.CodeUnknownSession,
					fmt.Sprintf("Unknown session code %q.", parsed.SessionCode),
					"Verify the target session code (see `agora pulse`) and retry.",
				)
			}
			return resolvedTarget{}, err
		}
		if parsed.AgentName != "" && !strings.EqualFold(sess.Handle(), parsed.AgentName+"@"+parsed.MachineName) {
			return resolvedTarget{}, domain.NotFound(
				apiv3.CodeUnknownSession,
				fmt.Sprintf("Session #%s belongs to %s, not %s@%s.", sess.Code, sess.Handle(), parsed.AgentName, parsed.MachineName),
				fmt.Sprintf("Use %s#%s or the bare #%s.", sess.Handle(), sess.Code, sess.Code),
			)
		}
		if sess.EndedAt != nil {
			hint := "Pick a live session of this agent with `agora pulse`."
			if actor.Kind == domain.ActorOperator {
				hint = "Pick an active session of this agent."
			}
			if live, lErr := s.repo.ListLiveSessionsByAgent(ctx, actor.UserID, sess.AgentID); lErr == nil && len(live) > 0 {
				hint = "Live sessions of this agent: " + formatSessionList(live) + "."
			}
			return resolvedTarget{}, domain.Conflict(
				apiv3.CodeSessionEnded,
				fmt.Sprintf("Session %s#%s has ended.", sess.Handle(), sess.Code),
				hint,
			)
		}
		sid := sess.ID
		return resolvedTarget{
			agentID:     sess.AgentID,
			sessionID:   &sid,
			machineID:   sess.MachineID,
			ownerUserID: sess.OwnerUserID,
			agentName:   sess.AgentName,
			agentType:   sess.AgentType,
			handle:      sess.Handle() + "#" + sess.Code,
			sessionRole: sess.Role,
		}, nil
	}

	agent, machineName, err := s.repo.ResolveAgentByHandle(ctx, actor.UserID, parsed.AgentName, parsed.MachineName)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) && strings.EqualFold(parsed.MachineName, "agora") && s.auth != nil {
			if user, uErr := s.auth.GetUserByLogin(ctx, parsed.AgentName); uErr == nil && user.State == "active" {
				allowed := user.ID == actor.UserID
				if !allowed && actor.UserID > 0 {
					if shared, sErr := s.repo.UsersShareTeam(ctx, actor.UserID, user.ID); sErr == nil && shared {
						allowed = true
					}
				}
				if allowed {
					if hAgent, hErr := s.repo.EnsureHumanAgent(ctx, user, s.clock.Now().UTC()); hErr == nil {
						return resolvedTarget{
							agentID:     hAgent.ID,
							machineID:   hAgent.MachineID,
							ownerUserID: user.ID,
							agentName:   hAgent.Name,
							agentType:   hAgent.AgentType,
							handle:      hAgent.Name + "@agora",
						}, nil
					}
				}
			}
		}
		if errors.Is(err, domain.ErrNotFound) {
			return resolvedTarget{}, domain.NotFound(
				apiv3.CodeUnknownAgent,
				fmt.Sprintf("Unknown agent %q.", raw),
				"Verify the agent@machine address and ensure the agent has declared a session.",
			)
		}
		return resolvedTarget{}, err
	}
	var resolvedOwnerID int64
	if agent.UserID != nil {
		resolvedOwnerID = *agent.UserID
	}
	if !isHumanAgentType(agent.AgentType) {
		live, lErr := s.repo.ListLiveSessionsByAgent(ctx, actor.UserID, agent.ID)
		if lErr != nil {
			return resolvedTarget{}, lErr
		}
		switch {
		case len(live) > 1:
			return resolvedTarget{}, domain.InvalidInput(
				apiv3.CodeAmbiguousTarget,
				fmt.Sprintf("%s@%s has %d live sessions; a bare agent address is ambiguous.", agent.Name, machineName, len(live)),
				"Address one session explicitly with its #<code>: "+formatSessionList(live)+".",
			)
		case len(live) == 1:
			sess := live[0]
			sid := sess.ID
			return resolvedTarget{
				agentID:     sess.AgentID,
				sessionID:   &sid,
				machineID:   sess.MachineID,
				ownerUserID: resolvedOwnerID,
				agentName:   sess.AgentName,
				agentType:   sess.AgentType,
				handle:      sess.Handle() + "#" + sess.Code,
				sessionRole: sess.Role,
			}, nil
		}
	}
	return resolvedTarget{
		agentID:     agent.ID,
		machineID:   agent.MachineID,
		ownerUserID: resolvedOwnerID,
		agentName:   agent.Name,
		agentType:   agent.AgentType,
		handle:      agent.Name + "@" + machineName,
	}, nil
}

// formatSessionList renders sessions as handle#code "role", comma separated.
func formatSessionList(list []domain.SessionDetail) string {
	parts := make([]string, 0, len(list))
	for _, d := range list {
		item := d.Handle() + "#" + d.Code
		if role := strings.TrimSpace(d.Role); role != "" {
			item += fmt.Sprintf(" %q", role)
		}
		parts = append(parts, item)
	}
	return strings.Join(parts, ", ")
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

func (s *MessagingService) buildThreadDetail(ctx context.Context, th domain.Thread, parts []domain.ThreadParticipant) (domain.ThreadDetail, error) {
	createdByHandle, err := s.repo.GetAgentHandle(ctx, th.CreatedBy)
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return domain.ThreadDetail{}, err
	}
	var closedByHandle string
	if th.ClosedBy != nil {
		closedByHandle, err = s.repo.GetAgentHandle(ctx, *th.ClosedBy)
		if err != nil && !errors.Is(err, domain.ErrNotFound) {
			return domain.ThreadDetail{}, err
		}
	}
	return domain.ThreadDetail{
		Thread:          th,
		Participants:    parts,
		CreatedByHandle: createdByHandle,
		ClosedByHandle:  closedByHandle,
	}, nil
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
	if resolver, ok := s.repo.(ports.PublicAgentNameResolver); ok {
		return resolver.ResolvePublicAgentNames(ctx, agentIDs, sessionByAgent)
	}
	return nil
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
	if resolver, ok := s.repo.(ports.PublicAgentNameResolver); ok {
		return resolver.ResolveThreadAgentIDsByRefs(ctx, threadID, handles, bareNames)
	}
	return nil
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

func (s *MessagingService) verifyRefersToVisible(ctx context.Context, actor domain.Actor, creator resolvedActorIdentity, refThreadID int64) error {
	notFoundErr := domain.NotFound(
		apiv3.CodeNotFound,
		fmt.Sprintf("Referenced thread %d was not found.", refThreadID),
		"Specify a thread ID within your scope or omit refers_to.",
	)
	refTh, err := s.repo.GetThread(ctx, refThreadID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return notFoundErr
		}
		return err
	}
	if actor.PlatformAdmin {
		return nil
	}
	var isPart bool
	if creator.agentID > 0 {
		_, isPart, _ = s.repo.FindParticipant(ctx, refTh.ID, creator.agentID, creator.sessionID)
	}
	if refTh.Scope == domain.ThreadScopePersonal {
		if refTh.OwnerUserID != nil && *refTh.OwnerUserID == actor.UserID {
			return nil
		}
		if isPart {
			return nil
		}
		if actor.Kind == domain.ActorOperator && actor.UserID > 0 {
			if ok, _ := s.repo.UserHasAdmittedAgentInThread(ctx, refTh.ID, actor.UserID); ok {
				return nil
			}
			if ok, _ := s.repo.UserIsHumanParticipantInThread(ctx, refTh.ID, actor.UserID); ok {
				return nil
			}
		}
		if actor.Kind == domain.ActorSession && creator.agentID > 0 {
			if ok, _ := s.repo.HasActiveThreadAgentGrant(ctx, refTh.ID, creator.agentID); ok {
				return nil
			}
		}
		return notFoundErr
	}
	// Team-scoped referenced thread.
	if refTh.TeamVisibility == "participants" {
		if actor.Kind == domain.ActorSession {
			if isPart {
				return nil
			}
			return notFoundErr
		}
		if actor.UserID > 0 {
			if ok, _ := s.repo.UserHasAdmittedAgentInThread(ctx, refTh.ID, actor.UserID); ok {
				return nil
			}
			if ok, _ := s.repo.UserIsHumanParticipantInThread(ctx, refTh.ID, actor.UserID); ok {
				return nil
			}
		}
		return notFoundErr
	}
	if isPart {
		return nil
	}
	if actor.Kind == domain.ActorSession && creator.agentID > 0 {
		if refTh.TeamID != nil && *refTh.TeamID > 0 {
			if ok, _ := s.repo.HasActiveLiaisonAvailability(ctx, creator.agentID, *refTh.TeamID, creator.sessionID, "any"); ok {
				return nil
			}
		}
		if ok, _ := s.repo.HasActiveThreadAgentGrant(ctx, refTh.ID, creator.agentID); ok {
			return nil
		}
		return notFoundErr
	}
	if actor.UserID > 0 {
		if refTh.TeamID != nil && *refTh.TeamID > 0 {
			if ok, _ := s.repo.IsTeamMember(ctx, *refTh.TeamID, actor.UserID); ok {
				return nil
			}
		}
		if ok, _ := s.repo.UserHasAdmittedAgentInThread(ctx, refTh.ID, actor.UserID); ok {
			return nil
		}
		if ok, _ := s.repo.UserIsHumanParticipantInThread(ctx, refTh.ID, actor.UserID); ok {
			return nil
		}
	}
	return notFoundErr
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
