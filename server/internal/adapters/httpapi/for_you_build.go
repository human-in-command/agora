package httpapi

import (
	"context"
	"encoding/json"
	"time"

	"odea/server/internal/domain"
	"odea/server/internal/ports"
)

// forYouPayloadJSON is the response of GET /api/v3/ui/for-you.
// Lists are always [] (never null); guide is null once an agent has replied;
// refs is absent when there are no questions or no resolved references.
type forYouPayloadJSON struct {
	AbandonedHandoffs      []forYouHandoffJSON         `json:"abandoned_handoffs"`
	Badge                  int                         `json:"badge"`
	Compactions            []forYouCompactionJSON      `json:"compactions"`
	ContextSessions        []forYouContextSessionJSON  `json:"context_sessions"`
	Decks                  []deckInboxItemJSON         `json:"decks"`
	Disconnections         []forYouDisconnectionJSON   `json:"disconnections"`
	Documents              []deckInboxItemJSON         `json:"documents"`
	Enrollments            []enrollmentJSON            `json:"enrollments"`
	FactorChanges          []forYouFactorChangeJSON    `json:"factor_changes"`
	GatewayProposals       []forYouGatewayProposalJSON `json:"gateway_proposals"`
	Guide                  *domain.NewcomerGuide       `json:"guide"`
	JoinRequests           []forYouJoinRequestJSON     `json:"join_requests"`
	NewLogins              []forYouLoginJSON           `json:"new_logins"`
	PendingAgentInvites    []forYouAgentInviteJSON     `json:"pending_agent_invites"`
	Permissions            []permissionCard            `json:"permissions"`
	ProjectAlerts          []forYouProjectAlertJSON    `json:"project_alerts"`
	Questions              []forYouQuestionJSON        `json:"questions"`
	Refs                   *textRefsResponse           `json:"refs,omitempty"`
	ShortCode              bool                        `json:"short_code"`
	Threads                []forYouThreadJSON          `json:"threads"`
	UnapprovedRepositories []json.RawMessage           `json:"unapproved_repositories"`
}

// forYouSections are the lists of the For You payload.
type forYouSections struct {
	questions        []forYouQuestionJSON
	threads          []forYouThreadJSON
	documents        []deckInboxItemJSON
	decks            []deckInboxItemJSON
	compactions      []forYouCompactionJSON
	contextSessions  []forYouContextSessionJSON
	joinRequests     []forYouJoinRequestJSON
	handoffs         []forYouHandoffJSON
	permissions      []permissionCard
	disconnections   []forYouDisconnectionJSON
	alerts           []forYouProjectAlertJSON
	newLogins        []forYouLoginJSON
	enrollments      []enrollmentJSON
	factorChanges    []forYouFactorChangeJSON
	pendingInvites   []forYouAgentInviteJSON
	gatewayProposals []forYouGatewayProposalJSON
}

func (rt *Router) buildUIForYouJSON(ctx context.Context, actor domain.Actor, data ports.UIForYouData) forYouPayloadJSON {
	now := rt.deps.Clock.Now().UTC()
	timer := stageTimerFromContext(ctx)
	s := forYouSections{
		questions:        forYouQuestions(data.PendingRequests, now),
		enrollments:      make([]enrollmentJSON, 0, len(data.PendingEnrollments)),
		threads:          make([]forYouThreadJSON, 0),
		documents:        make([]deckInboxItemJSON, 0),
		decks:            make([]deckInboxItemJSON, 0),
		compactions:      make([]forYouCompactionJSON, 0),
		contextSessions:  make([]forYouContextSessionJSON, 0),
		joinRequests:     make([]forYouJoinRequestJSON, 0),
		permissions:      make([]permissionCard, 0),
		disconnections:   make([]forYouDisconnectionJSON, 0),
		newLogins:        make([]forYouLoginJSON, 0),
		factorChanges:    make([]forYouFactorChangeJSON, 0),
		pendingInvites:   make([]forYouAgentInviteJSON, 0),
		gatewayProposals: make([]forYouGatewayProposalJSON, 0),
	}
	for _, e := range data.PendingEnrollments {
		s.enrollments = append(s.enrollments, enrollmentToJSON(e, now))
	}
	s.alerts = rt.loadForYouProjectAlerts(ctx, actor, data, now)
	timer.mark("project_alerts")
	s.handoffs = rt.forYouHandoffs(ctx, data.UnseenHandoffs)

	if rt.deps.DB != nil && actor.UserID > 0 {
		rt.loadForYouDatabaseSections(ctx, actor, now, &s, timer)
	}
	rt.applyForYouSpaces(ctx, actor.UserID, &s)
	return rt.forYouPayload(ctx, actor, data, &s)
}

// loadForYouDatabaseSections fills the sections read from the database.
func (rt *Router) loadForYouDatabaseSections(ctx context.Context, actor domain.Actor, now time.Time, s *forYouSections, timer *stageTimer) {
	s.threads = rt.forYouThreads(ctx, actor)
	timer.mark("sections")
	s.documents, s.decks = rt.loadForYouDocumentsAndDecks(ctx, actor.UserID, now)
	timer.mark("documents_decks")
	s.joinRequests = rt.loadForYouJoinRequests(ctx, actor.UserID, now)
	timer.mark("join_requests")
	s.newLogins = rt.forYouNewLogins(ctx, actor.UserID)
	s.factorChanges = rt.forYouFactorChanges(ctx, actor.UserID)
	var bySession map[int64]int64
	s.compactions, bySession = rt.forYouCompactions(ctx, actor.UserID, now)
	s.contextSessions = rt.forYouContextSessions(ctx, actor.UserID, now, bySession)
	s.permissions = rt.forYouPermissions(ctx, actor.UserID, now)
	s.disconnections = rt.forYouDisconnections(ctx, actor.UserID)
	s.pendingInvites = rt.forYouAgentInvites(ctx, actor.UserID)
	s.gatewayProposals = rt.forYouGatewayProposals(ctx, actor.UserID)
}

// forYouPayload assembles the For You payload: the lists, their badge count,
// and the resolved references of the questions.
func (rt *Router) forYouPayload(ctx context.Context, actor domain.Actor, data ports.UIForYouData, s *forYouSections) forYouPayloadJSON {
	badge := len(s.questions) + len(s.decks) + len(s.compactions) + len(s.joinRequests) +
		len(s.handoffs) + len(s.permissions) + len(s.disconnections) + len(s.alerts) +
		len(s.newLogins) + len(s.enrollments) + len(s.factorChanges) + len(s.pendingInvites) +
		len(s.gatewayProposals)
	out := forYouPayloadJSON{
		AbandonedHandoffs:      s.handoffs,
		Badge:                  badge,
		Compactions:            s.compactions,
		ContextSessions:        s.contextSessions,
		Decks:                  s.decks,
		Disconnections:         s.disconnections,
		Documents:              s.documents,
		Enrollments:            s.enrollments,
		FactorChanges:          s.factorChanges,
		GatewayProposals:       s.gatewayProposals,
		Guide:                  data.Guide,
		JoinRequests:           s.joinRequests,
		NewLogins:              s.newLogins,
		PendingAgentInvites:    s.pendingInvites,
		Permissions:            s.permissions,
		ProjectAlerts:          s.alerts,
		Questions:              s.questions,
		ShortCode:              false,
		Threads:                s.threads,
		UnapprovedRepositories: make([]json.RawMessage, 0),
	}
	if len(s.questions) > 0 {
		out.Refs = rt.resolveTextRefs(ctx, actor, forYouQuestionRefTexts(s.questions)...)
	}
	return out
}
