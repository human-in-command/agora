package httpapi

import (
	"context"

	"agora/server/internal/domain"
)

// forYouSpaces is the derived work/personal context of a For You card: the
// spaces it belongs to, or all of them. The interface filters on it.
type forYouSpaces struct {
	AllSpaces bool     `json:"all_spaces"`
	Spaces    []string `json:"spaces"`
}

func (s *forYouSpaces) setSpaces(set domain.SpaceSet) {
	s.Spaces = nonNilStrings(set.Keys)
	s.AllSpaces = set.AllSpaces
}

func (s forYouSpaces) spaceSet() domain.SpaceSet {
	return domain.SpaceSet{Keys: s.Spaces, AllSpaces: s.AllSpaces}
}

// forYouThreadContext is the context of a thread card: its spaces, its
// projects, and whether it awaits the viewer or holds one of their wakeups.
type forYouThreadContext struct {
	forYouSpaces
	AwaitsMe        bool     `json:"awaits_me"`
	ContextProjects []string `json:"context_projects"`
	MyWakeup        bool     `json:"my_wakeup"`
}

func (c *forYouThreadContext) setContext(tc threadContext) {
	c.setSpaces(tc.spaces)
	c.ContextProjects = nonNilStrings(tc.projects)
	c.AwaitsMe = tc.awaitsMe
	c.MyWakeup = tc.myWakeup
}

// spaceScoped is a For You card that carries its derived spaces.
type spaceScoped interface {
	spaceSet() domain.SpaceSet
}

// keepVisibleCards returns the cards visible under the space filter, and how
// many were dropped.
func keepVisibleCards[T spaceScoped](items []T, mode string) ([]T, int) {
	kept := make([]T, 0, len(items))
	for _, it := range items {
		if domain.SpaceSetVisible(it.spaceSet(), mode) {
			kept = append(kept, it)
		}
	}
	return kept, len(items) - len(kept)
}

// forYouThreadScoped is a typed card of one thread.
type forYouThreadScoped interface {
	threadID() int64
	setSpaces(set domain.SpaceSet)
}

// applyThreadSpaces gives each typed card the spaces of its thread.
func applyThreadSpaces[T any, P interface {
	*T
	forYouThreadScoped
}](items []T, contexts map[int64]threadContext) {
	for i := range items {
		p := P(&items[i])
		p.setSpaces(contexts[p.threadID()].spaces)
	}
}

// forYouSessionScoped is a typed card of one session.
type forYouSessionScoped interface {
	sessionID() int64
	setSpaces(set domain.SpaceSet)
}

// applySessionSpaces gives each typed card the spaces of its session.
func applySessionSpaces[T any, P interface {
	*T
	forYouSessionScoped
}](items []T, spaces map[int64]domain.SpaceSet) {
	for i := range items {
		p := P(&items[i])
		p.setSpaces(spaces[p.sessionID()])
	}
}

// applyForYouSpaces derives the work/personal context of every thread-scoped and
// session-scoped card in For You, in one thread batch and one session batch,
// for the interface's context filter.
func (rt *Router) applyForYouSpaces(ctx context.Context, userID int64, s *forYouSections) {
	rt.applyForYouThreadSpaces(ctx, userID, s)
	rt.applyForYouSessionSpaces(ctx, userID, s)
}

func (rt *Router) applyForYouThreadSpaces(ctx context.Context, userID int64, s *forYouSections) {
	ids := make(map[int64]struct{})
	add := func(id int64) {
		if id > 0 {
			ids[id] = struct{}{}
		}
	}
	for _, t := range s.threads {
		add(t.ThreadID)
	}
	for _, q := range s.questions {
		add(q.ThreadID)
	}
	for _, i := range s.pendingInvites {
		add(i.ThreadID)
	}
	for _, p := range s.gatewayProposals {
		add(p.ThreadID)
	}
	for _, list := range [][]map[string]any{s.documents, s.decks, s.joinRequests} {
		for _, item := range list {
			if id, ok := item["thread_id"].(int64); ok {
				add(id)
			}
		}
	}
	contexts := map[int64]threadContext{}
	if len(ids) > 0 {
		contexts = rt.loadThreadContexts(ctx, userID, mapKeys(ids))
	}
	for i := range s.threads {
		s.threads[i].setContext(contexts[s.threads[i].ThreadID])
	}
	applyThreadSpaces(s.questions, contexts)
	applyThreadSpaces(s.pendingInvites, contexts)
	applyThreadSpaces(s.gatewayProposals, contexts)
	for _, list := range [][]map[string]any{s.documents, s.decks, s.joinRequests} {
		for _, item := range list {
			id, _ := item["thread_id"].(int64)
			setItemSpaces(item, contexts[id].spaces)
		}
	}
}

func (rt *Router) applyForYouSessionSpaces(ctx context.Context, userID int64, s *forYouSections) {
	ids := make(map[int64]struct{})
	add := func(id int64) {
		if id > 0 {
			ids[id] = struct{}{}
		}
	}
	for _, h := range s.handoffs {
		add(h.SessionID)
	}
	for _, c := range s.contextSessions {
		add(c.SessionID)
	}
	for _, c := range s.compactions {
		add(c.session)
	}
	for _, p := range s.permissions {
		if sid, ok := p["session_id"].(int64); ok {
			add(sid)
		}
	}
	spaces := map[int64]domain.SpaceSet{}
	if len(ids) > 0 {
		spaces = rt.loadSessionSpaces(ctx, userID, mapKeys(ids))
	}
	applySessionSpaces(s.handoffs, spaces)
	applySessionSpaces(s.contextSessions, spaces)
	applySessionSpaces(s.compactions, spaces)
	for _, p := range s.permissions {
		sid, _ := p["session_id"].(int64)
		setItemSpaces(p, spaces[sid])
	}
}

func mapKeys(set map[int64]struct{}) []int64 {
	out := make([]int64, 0, len(set))
	for id := range set {
		out = append(out, id)
	}
	return out
}
