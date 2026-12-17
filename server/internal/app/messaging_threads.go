package app

// Thread creation, listing and detail.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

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
	subject, goal, access, err := validateCreateThreadInput(in)
	if err != nil {
		return domain.ThreadDetail{}, err
	}
	now := s.clock.Now().UTC()
	created, participants, notifyMach, notifyUsers, creatorAgentID, creatorSessionID, err := s.createThreadInTx(ctx, actor, in, subject, goal, access, now)
	if err != nil {
		return domain.ThreadDetail{}, err
	}
	s.publishThreadEvent(ctx, created, notifyMach, notifyUsers, "thread_created", map[string]any{
		"thread_id": created.ID,
		"subject":   created.Subject,
	}, now)
	s.wakeHibernatedForOpenThread(ctx, created, creatorSessionID, "thread_created", 0)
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

// validateCreateThreadInput validates subject, goal and initial access.
func validateCreateThreadInput(in CreateThreadInput) (string, string, string, error) {
	subject, ref := domain.ValidateThreadSubject(in.Subject)
	if ref != nil {
		return "", "", "", ref
	}
	goal, ref := domain.ValidateThreadGoal(in.Goal)
	if ref != nil {
		return "", "", "", ref
	}
	initialScope := domain.ThreadScopePersonal
	if in.TeamID != nil && *in.TeamID > 0 {
		initialScope = domain.ThreadScopeTeam
	}
	access, ref := domain.ResolveInitialThreadAccess(in.Access, initialScope)
	if ref != nil {
		return "", "", "", ref
	}
	return subject, goal, access, nil
}

// createThreadCreated holds the result of the creation transaction.
type createThreadCreated struct {
	thread           domain.Thread
	participants     []domain.ThreadParticipant
	notifyMach       []int64
	notifyUsers      []int64
	creatorAgentID   int64
	creatorSessionID *int64
}

// createThreadInTx creates the thread and its initial participants in one transaction.
func (s *MessagingService) createThreadInTx(ctx context.Context, actor domain.Actor, in CreateThreadInput, subject, goal, access string, now time.Time) (domain.Thread, []domain.ThreadParticipant, []int64, []int64, int64, *int64, error) {
	var createdOut createThreadCreated
	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		creator, err := s.resolveActorIdentity(txCtx, actor, now)
		if err != nil {
			return err
		}
		createdOut.creatorAgentID = creator.agentID
		createdOut.creatorSessionID = creator.sessionID
		scope, ownerUserID, teamID, err := s.resolveCreatedThreadScope(txCtx, actor, in, creator)
		if err != nil {
			return err
		}
		if in.RefersTo != nil && *in.RefersTo > 0 {
			if err := s.verifyRefersToVisible(txCtx, actor, creator, *in.RefersTo); err != nil {
				return err
			}
		}
		targets, err := s.resolveCreateThreadTargets(txCtx, actor, in, creator, scope, ownerUserID, teamID)
		if err != nil {
			return err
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
		if err := s.addCreateThreadParticipants(txCtx, thread, creator, targets, now); err != nil {
			return err
		}
		sysMsg, err := s.openCreateThreadSystemMessage(txCtx, thread, creator, now)
		if err != nil {
			return err
		}
		thread.LastMessageID = &sysMsg.ID
		thread.LastActivityAt = now
		thread, err = s.finishCreateThreadInTx(txCtx, actor, thread, creator, sysMsg, in, now)
		if err != nil {
			return err
		}
		parts, err := s.repo.ListParticipants(txCtx, thread.ID)
		if err != nil {
			return err
		}
		createdOut.thread = thread
		createdOut.participants = parts
		createdOut.notifyMach, createdOut.notifyUsers = collectAudience(thread, parts)
		return nil
	})
	if err != nil {
		return domain.Thread{}, nil, nil, nil, 0, nil, err
	}
	return createdOut.thread, createdOut.participants, createdOut.notifyMach, createdOut.notifyUsers, createdOut.creatorAgentID, createdOut.creatorSessionID, nil
}

// finishCreateThreadInTx attaches documents and seeds the creator receipt.
func (s *MessagingService) finishCreateThreadInTx(txCtx context.Context, actor domain.Actor, thread domain.Thread, creator resolvedActorIdentity, sysMsg domain.Message, in CreateThreadInput, now time.Time) (domain.Thread, error) {
	lastDocMsgID, err := s.attachCreateThreadDocuments(txCtx, actor, thread, in)
	if err != nil {
		return thread, err
	}
	if lastDocMsgID > 0 {
		mid := lastDocMsgID
		thread.LastMessageID = &mid
	}
	if creator.sessionID == nil {
		return thread, nil
	}
	if err := s.repo.UpsertThreadReceipt(txCtx, domain.ThreadReceipt{
		SessionID:    *creator.sessionID,
		ThreadID:     thread.ID,
		ReceivedUpto: sysMsg.ID,
		ReceivedAt:   now,
		Mode:         "poll",
	}); err != nil {
		return thread, err
	}
	return thread, nil
}

// resolveCreatedThreadScope resolves the tenant scope of a new thread.
func (s *MessagingService) resolveCreatedThreadScope(txCtx context.Context, actor domain.Actor, in CreateThreadInput, creator resolvedActorIdentity) (string, *int64, *int64, error) {
	if in.TeamID != nil && *in.TeamID > 0 {
		isMember, err := s.repo.IsTeamMember(txCtx, *in.TeamID, actor.UserID)
		if err != nil {
			return "", nil, nil, err
		}
		if !isMember && !actor.PlatformAdmin {
			return "", nil, nil, domain.Forbidden(
				apiv3.CodeTeamAccess,
				"You are not a member of the requested team.",
				"Choose a team you belong to or open a personal thread.",
			)
		}
		tid := *in.TeamID
		if actor.Kind == domain.ActorSession {
			available, err := s.repo.HasActiveLiaisonAvailability(txCtx, creator.agentID, tid, creator.sessionID, "open")
			if err != nil {
				return "", nil, nil, err
			}
			if !available {
				return "", nil, nil, domain.NotFound(
					apiv3.CodeTeamAccess,
					"No team with that name is open to you.",
					"Grant an active open-direction liaison availability for this session before opening a team thread.",
				)
			}
		}
		return domain.ThreadScopeTeam, nil, &tid, nil
	}
	uid := actor.UserID
	return domain.ThreadScopePersonal, &uid, nil, nil
}

// resolveCreateThreadTargets resolves invited participants, enforcing scope
// admission and deduplicating them.
func (s *MessagingService) resolveCreateThreadTargets(txCtx context.Context, actor domain.Actor, in CreateThreadInput, creator resolvedActorIdentity, scope string, ownerUserID, teamID *int64) ([]resolvedTarget, error) {
	targets := make([]resolvedTarget, 0, len(in.Participants))
	seenKey := map[string]struct{}{
		participantKey(creator.agentID, creator.sessionID): {},
	}
	for _, raw := range in.Participants {
		target, err := s.resolveTargetInScope(txCtx, actor, raw, 0, teamID)
		if err != nil {
			return nil, err
		}
		if err := s.verifyParticipantAdmission(txCtx, 0, scope, ownerUserID, teamID, target); err != nil {
			return nil, err
		}
		k := participantKey(target.agentID, target.sessionID)
		if _, dup := seenKey[k]; dup {
			continue
		}
		seenKey[k] = struct{}{}
		targets = append(targets, target)
	}
	if actor.Kind != domain.ActorOperator && len(targets)+1 < 2 {
		return nil, domain.InvalidInput(
			apiv3.CodeNotEnoughParticipants,
			"A thread requires at least two participants.",
			"Specify at least one other participant in the 'participants' list.",
			apiv3.FieldProblem{Name: "participants", Problem: "must include at least one other participant"},
		)
	}
	return targets, nil
}

// addCreateThreadParticipants adds the creator (as creator) and the invited
// targets (as members, with an invitation breadcrumb each).
func (s *MessagingService) addCreateThreadParticipants(txCtx context.Context, thread domain.Thread, creator resolvedActorIdentity, targets []resolvedTarget, now time.Time) error {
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
		line := domain.TruncateRunes(fmt.Sprintf("Invited to thread \"%s\" (#%d)", thread.Subject, thread.ID), 200)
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
	return nil
}

// openCreateThreadSystemMessage posts the thread-opened system message.
func (s *MessagingService) openCreateThreadSystemMessage(txCtx context.Context, thread domain.Thread, creator resolvedActorIdentity, now time.Time) (domain.Message, error) {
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
		return domain.Message{}, err
	}
	if err := s.repo.UpdateThreadLastActivity(txCtx, thread.ID, &sysMsg.ID, now); err != nil {
		return domain.Message{}, err
	}
	return sysMsg, nil
}

// attachCreateThreadDocuments attaches creation documents, returning the
// last attached message ID (0 when none attached a message).
func (s *MessagingService) attachCreateThreadDocuments(txCtx context.Context, actor domain.Actor, thread domain.Thread, in CreateThreadInput) (int64, error) {
	if len(in.DocIDs) == 0 {
		return 0, nil
	}
	if s.content == nil {
		return 0, fmt.Errorf("content service is required to attach documents on thread creation")
	}
	accessMode := domain.DeckAccessModeEdit
	if in.DocReadOnly {
		accessMode = domain.DeckAccessModeRead
	}
	var lastMsgID int64
	seenDocs := make(map[int64]struct{}, len(in.DocIDs))
	for _, docID := range in.DocIDs {
		if docID <= 0 {
			return 0, domain.InvalidInput(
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
			return 0, err
		}
		if res.MessageID > 0 {
			lastMsgID = res.MessageID
		}
	}
	return lastMsgID, nil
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
	items, err := s.buildThreadListItems(ctx, threads)
	if err != nil {
		return ThreadPage{}, err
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

// buildThreadListItems builds detail items with participants and handles.
func (s *MessagingService) buildThreadListItems(ctx context.Context, threads []domain.Thread) ([]domain.ThreadDetail, error) {
	items := make([]domain.ThreadDetail, 0, len(threads))
	if len(threads) == 0 {
		return items, nil
	}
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
		return nil, err
	}
	handlesByAgent, err := s.repo.GetAgentHandles(ctx, agentIDs)
	if err != nil {
		return nil, err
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
	return items, nil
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
