package httpapi

import (
	"context"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

// forYouSections are the lists of the For You payload. The decks, documents,
// join requests and permission cards come from builders of their own and stay
// decoded objects.
type forYouSections struct {
	questions        []forYouQuestionJSON
	threads          []forYouThreadJSON
	documents        []map[string]any
	decks            []map[string]any
	compactions      []forYouCompactionJSON
	contextSessions  []forYouContextSessionJSON
	joinRequests     []map[string]any
	handoffs         []forYouHandoffJSON
	permissions      []map[string]any
	disconnections   []forYouDisconnectionJSON
	alerts           []forYouProjectAlertJSON
	newLogins        []forYouLoginJSON
	enrollments      []enrollmentJSON
	factorChanges    []forYouFactorChangeJSON
	pendingInvites   []forYouAgentInviteJSON
	gatewayProposals []forYouGatewayProposalJSON
}

func (rt *Router) buildUIForYouJSON(ctx context.Context, actor domain.Actor, data ports.UIForYouData) map[string]any {
	now := rt.deps.Clock.Now().UTC()
	timer := stageTimerFromContext(ctx)
	s := forYouSections{
		questions:        forYouQuestions(data.PendingRequests, now),
		enrollments:      make([]enrollmentJSON, 0, len(data.PendingEnrollments)),
		threads:          make([]forYouThreadJSON, 0),
		documents:        make([]map[string]any, 0),
		decks:            make([]map[string]any, 0),
		compactions:      make([]forYouCompactionJSON, 0),
		contextSessions:  make([]forYouContextSessionJSON, 0),
		joinRequests:     make([]map[string]any, 0),
		permissions:      make([]map[string]any, 0),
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
	documents, decks := rt.loadForYouDocumentsAndDecks(ctx, actor.UserID, now)
	s.documents, s.decks = deckInboxItemsToMaps(documents), deckInboxItemsToMaps(decks)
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
func (rt *Router) forYouPayload(ctx context.Context, actor domain.Actor, data ports.UIForYouData, s *forYouSections) map[string]any {
	badge := len(s.questions) + len(s.decks) + len(s.compactions) + len(s.joinRequests) +
		len(s.handoffs) + len(s.permissions) + len(s.disconnections) + len(s.alerts) +
		len(s.newLogins) + len(s.enrollments) + len(s.factorChanges) + len(s.pendingInvites) +
		len(s.gatewayProposals)
	out := map[string]any{
		"questions":             s.questions,
		"threads":               s.threads,
		"documents":             s.documents,
		"decks":                 s.decks,
		"compactions":           s.compactions,
		"context_sessions":      s.contextSessions,
		"join_requests":         s.joinRequests,
		"abandoned_handoffs":    s.handoffs,
		"permissions":           s.permissions,
		"disconnections":        s.disconnections,
		"project_alerts":        s.alerts,
		"badge":                 badge,
		"new_logins":            s.newLogins,
		"short_code":            false,
		"enrollments":           s.enrollments,
		"factor_changes":        s.factorChanges,
		"pending_agent_invites": s.pendingInvites,
		"gateway_proposals":     s.gatewayProposals,
		"guide":                 data.Guide,
	}
	if len(s.questions) > 0 {
		if refs := rt.resolveTextRefs(ctx, actor, forYouQuestionRefTexts(s.questions)...); refs != nil {
			out["refs"] = refs
		}
	}
	return out
}
