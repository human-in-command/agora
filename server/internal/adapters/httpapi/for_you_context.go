package httpapi

import "odea/server/internal/domain"

// forYouContextBuckets are the "For you" lists whose items carry derived `context_tags`
// (from their thread or session), and whether each counts in the badge. Account-wide alerts
// (new logins, short code, factor changes, enrollments, disconnections) carry none and are
// never filtered.
var forYouContextBuckets = []struct {
	key   string
	badge bool
}{
	{"questions", true},
	{"permissions", true},
	{"join_requests", true},
	{"pending_agent_invites", true},
	{"gateway_proposals", true},
	{"unapproved_repositories", true},
	{"decks", true},
	{"compactions", true},
	{"abandoned_handoffs", true},
	{"project_alerts", true},
	{"documents", false},
	{"context_sessions", false},
	{"threads", false},
}

// spaceSetOf reads an item's derived `spaces` and `all_spaces`.
func spaceSetOf(item map[string]any) domain.SpaceSet {
	keys, _ := item["spaces"].([]string)
	allSpaces, _ := item["all_spaces"].(bool)
	return domain.SpaceSet{Keys: keys, AllSpaces: allSpaces}
}

// projectAlertSpaceSet reads a typed project alert's derived `spaces` and
// `all_spaces`. Both nil means untagged, which `domain.SpaceVisible` keeps
// visible, exactly like a map item without those keys.
func projectAlertSpaceSet(a forYouProjectAlertJSON) domain.SpaceSet {
	var set domain.SpaceSet
	if a.Spaces != nil {
		set.Keys = *a.Spaces
	}
	if a.AllSpaces != nil {
		set.AllSpaces = *a.AllSpaces
	}
	return set
}

// filterForYouByContext drops from a "For you" payload the items outside the
// selected space (`domain.SpaceSetVisible`) and takes the dropped badge items
// off the badge. No-op without a filter.
func filterForYouByContext(payload map[string]any, mode string) {
	if mode == "" || mode == domain.SpaceKeyAll {
		return
	}
	removed := 0
	for _, b := range forYouContextBuckets {
		kept, dropped := filterForYouBucket(payload[b.key], mode)
		if kept == nil {
			continue
		}
		payload[b.key] = kept
		if b.badge {
			removed += dropped
		}
	}
	if badge, ok := payload["badge"].(int); ok {
		badge -= removed
		if badge < 0 {
			badge = 0
		}
		payload["badge"] = badge
	}
}

// filterForYouBucket keeps the items of one list visible under the space
// filter, and counts the dropped ones. A list of another type returns nil.
func filterForYouBucket(items any, mode string) (any, int) {
	switch items := items.(type) {
	case []map[string]any:
		kept := make([]map[string]any, 0, len(items))
		for _, it := range items {
			if domain.SpaceSetVisible(spaceSetOf(it), mode) {
				kept = append(kept, it)
			}
		}
		return kept, len(items) - len(kept)
	case []forYouProjectAlertJSON:
		kept := make([]forYouProjectAlertJSON, 0, len(items))
		for _, a := range items {
			if domain.SpaceSetVisible(projectAlertSpaceSet(a), mode) {
				kept = append(kept, a)
			}
		}
		return kept, len(items) - len(kept)
	case []forYouQuestionJSON:
		return keepVisibleCards(items, mode)
	case []forYouThreadJSON:
		return keepVisibleCards(items, mode)
	case []forYouCompactionJSON:
		return keepVisibleCards(items, mode)
	case []forYouContextSessionJSON:
		return keepVisibleCards(items, mode)
	case []permissionCard:
		return keepVisibleCards(items, mode)
	case []forYouHandoffJSON:
		return keepVisibleCards(items, mode)
	case []forYouAgentInviteJSON:
		return keepVisibleCards(items, mode)
	case []forYouGatewayProposalJSON:
		return keepVisibleCards(items, mode)
	}
	return nil, 0
}

// filterSilentThreadsByContext keeps the silent-session groups of a thread visible under the
// filter, and within them the sessions visible under it; a group whose sessions are all
// hidden leaves too. Returns the kept groups and their session count.
func filterSilentThreadsByContext(threads []map[string]any, mode string) ([]map[string]any, int) {
	kept := make([]map[string]any, 0, len(threads))
	total := 0
	filtered := mode != "" && mode != domain.SpaceKeyAll
	for _, th := range threads {
		sessions, _ := th["sessions"].([]map[string]any)
		if filtered {
			if !domain.SpaceSetVisible(spaceSetOf(th), mode) {
				continue
			}
			visible := make([]map[string]any, 0, len(sessions))
			for _, s := range sessions {
				if domain.SpaceSetVisible(spaceSetOf(s), mode) {
					visible = append(visible, s)
				}
			}
			if len(sessions) > 0 && len(visible) == 0 {
				continue
			}
			sessions = visible
			th["sessions"] = sessions
		}
		kept = append(kept, th)
		total += len(sessions)
	}
	return kept, total
}

// keepContextItems returns the items visible under the space filter
// (`domain.SpaceSetVisible` on each item's `spaces` / `all_spaces`); the list itself without a filter.
func keepContextItems(items []map[string]any, mode string) []map[string]any {
	if mode == "" || mode == domain.SpaceKeyAll {
		return items
	}
	kept := make([]map[string]any, 0, len(items))
	for _, it := range items {
		if domain.SpaceSetVisible(spaceSetOf(it), mode) {
			kept = append(kept, it)
		}
	}
	return kept
}
