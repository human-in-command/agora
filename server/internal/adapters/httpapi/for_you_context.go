package httpapi

import "agora/server/internal/domain"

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

// contextTagsOf reads an item's derived `context_tags`.
func contextTagsOf(item map[string]any) []string {
	tags, _ := item["context_tags"].([]string)
	return tags
}

// filterForYouByContext drops from a "For you" payload the items of the other context
// (`domain.ContextVisible`) and takes the dropped badge items off the badge. No-op without a
// filter.
func filterForYouByContext(payload map[string]any, mode string) {
	if mode == domain.ContextModeAll {
		return
	}
	removed := 0
	for _, b := range forYouContextBuckets {
		items, ok := payload[b.key].([]map[string]any)
		if !ok {
			continue
		}
		kept := make([]map[string]any, 0, len(items))
		for _, it := range items {
			if domain.ContextVisible(contextTagsOf(it), mode) {
				kept = append(kept, it)
			}
		}
		if b.badge {
			removed += len(items) - len(kept)
		}
		payload[b.key] = kept
	}
	if badge, ok := payload["badge"].(int); ok {
		badge -= removed
		if badge < 0 {
			badge = 0
		}
		payload["badge"] = badge
	}
}

// filterSilentThreadsByContext keeps the silent-session groups of a thread visible under the
// filter, and within them the sessions visible under it; a group whose sessions are all
// hidden leaves too. Returns the kept groups and their session count.
func filterSilentThreadsByContext(threads []map[string]any, mode string) ([]map[string]any, int) {
	kept := make([]map[string]any, 0, len(threads))
	total := 0
	for _, th := range threads {
		sessions, _ := th["sessions"].([]map[string]any)
		if mode != domain.ContextModeAll {
			if !domain.ContextVisible(contextTagsOf(th), mode) {
				continue
			}
			visible := make([]map[string]any, 0, len(sessions))
			for _, s := range sessions {
				if domain.ContextVisible(contextTagsOf(s), mode) {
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

// keepContextItems returns the items visible under the Work / Personal filter
// (`domain.ContextVisible` on each item's `context_tags`); the list itself without a filter.
func keepContextItems(items []map[string]any, mode string) []map[string]any {
	if mode == domain.ContextModeAll {
		return items
	}
	kept := make([]map[string]any, 0, len(items))
	for _, it := range items {
		if domain.ContextVisible(contextTagsOf(it), mode) {
			kept = append(kept, it)
		}
	}
	return kept
}
