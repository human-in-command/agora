package httpapi

import (
	"encoding/json"

	"odea/server/internal/domain"
)

// projectAlertSpaceSet reads a typed project alert's derived `spaces` and
// `all_spaces`. Both nil means untagged, which `domain.SpaceSetVisible` keeps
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
// off the badge. Account-wide alerts (new logins, short code, factor changes,
// enrollments, disconnections) carry no space tags and are never filtered.
// No-op without a filter.
func filterForYouByContext(payload *forYouPayloadJSON, mode string) {
	if payload == nil || mode == "" || mode == domain.SpaceKeyAll {
		return
	}
	removed := 0
	var dropped int

	payload.Questions, dropped = keepVisibleCards(payload.Questions, mode)
	removed += dropped

	payload.Permissions, dropped = keepVisibleCards(payload.Permissions, mode)
	removed += dropped

	payload.JoinRequests, dropped = keepVisibleCards(payload.JoinRequests, mode)
	removed += dropped

	payload.PendingAgentInvites, dropped = keepVisibleCards(payload.PendingAgentInvites, mode)
	removed += dropped

	payload.GatewayProposals, dropped = keepVisibleCards(payload.GatewayProposals, mode)
	removed += dropped

	payload.UnapprovedRepositories, dropped = keepVisibleRawSpaces(payload.UnapprovedRepositories, mode)
	removed += dropped

	payload.Decks, dropped = keepVisibleCards(payload.Decks, mode)
	removed += dropped

	payload.Compactions, dropped = keepVisibleCards(payload.Compactions, mode)
	removed += dropped

	payload.AbandonedHandoffs, dropped = keepVisibleCards(payload.AbandonedHandoffs, mode)
	removed += dropped

	payload.ProjectAlerts, dropped = filterProjectAlertsBySpace(payload.ProjectAlerts, mode)
	removed += dropped

	payload.Documents, _ = keepVisibleCards(payload.Documents, mode)
	payload.ContextSessions, _ = keepVisibleCards(payload.ContextSessions, mode)
	payload.Threads, _ = keepVisibleCards(payload.Threads, mode)

	payload.Badge -= removed
	if payload.Badge < 0 {
		payload.Badge = 0
	}
}

func keepVisibleRawSpaces(items []json.RawMessage, mode string) ([]json.RawMessage, int) {
	kept := make([]json.RawMessage, 0, len(items))
	for _, raw := range items {
		var sp forYouSpaces
		_ = json.Unmarshal(raw, &sp)
		if domain.SpaceSetVisible(sp.spaceSet(), mode) {
			kept = append(kept, raw)
		}
	}
	return kept, len(items) - len(kept)
}

func filterProjectAlertsBySpace(items []forYouProjectAlertJSON, mode string) ([]forYouProjectAlertJSON, int) {
	kept := make([]forYouProjectAlertJSON, 0, len(items))
	for _, a := range items {
		if domain.SpaceSetVisible(projectAlertSpaceSet(a), mode) {
			kept = append(kept, a)
		}
	}
	return kept, len(items) - len(kept)
}

// filterSilentThreadsByContext keeps the silent-session groups of a thread visible under the
// filter, and within them the sessions visible under it; a group whose sessions are all
// hidden leaves too. Returns the kept groups and their session count.
func filterSilentThreadsByContext(threads []silentThreadJSON, mode string) ([]silentThreadJSON, int) {
	kept := make([]silentThreadJSON, 0, len(threads))
	total := 0
	filtered := mode != "" && mode != domain.SpaceKeyAll
	for _, th := range threads {
		if filtered {
			if !domain.SpaceSetVisible(th.spaceSet(), mode) {
				continue
			}
			visible, _ := keepVisibleCards(th.Sessions, mode)
			if len(th.Sessions) > 0 && len(visible) == 0 {
				continue
			}
			th.Sessions = visible
		}
		kept = append(kept, th)
		total += len(th.Sessions)
	}
	return kept, total
}

// keepContextItems returns the items visible under the space filter
// (`domain.SpaceSetVisible` on each item's spaces); the list itself without a filter.
func keepContextItems[T spaceScoped](items []T, mode string) []T {
	if mode == "" || mode == domain.SpaceKeyAll {
		return items
	}
	kept, _ := keepVisibleCards(items, mode)
	return kept
}
