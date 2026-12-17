package app

import (
	"encoding/json"
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

func extractSystemOS(raw []byte) string {
	if len(raw) == 0 {
		return ""
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return ""
	}
	if v, ok := m["os"].(string); ok {
		return strings.ToLower(strings.TrimSpace(v))
	}
	return ""
}

func resolveSessionTool(capsRaw []byte, agentType string) string {
	if len(capsRaw) > 0 {
		var m map[string]any
		if err := json.Unmarshal(capsRaw, &m); err == nil {
			for _, key := range []string{"tool", "outil"} {
				if v, ok := m[key].(string); ok && strings.TrimSpace(v) != "" {
					return strings.TrimSpace(v)
				}
			}
		}
	}
	return agentType
}

func buildWelcomeBirth(act *ports.WelcomeLaunchAction, extras ports.WelcomeSessionExtras, relaunchState string) domain.WelcomeBirth {
	if act != nil {
		return buildLaunchedWelcomeBirth(act)
	}
	if birth, ok := buildResumedWelcomeBirth(extras, relaunchState); ok {
		return birth
	}
	return domain.WelcomeBirth{Kind: "manual"}
}

func buildLaunchedWelcomeBirth(act *ports.WelcomeLaunchAction) domain.WelcomeBirth {
	var params map[string]any
	if len(act.Parameters) > 0 {
		_ = json.Unmarshal(act.Parameters, &params)
	}
	aid := act.ActionID
	out := domain.WelcomeBirth{
		Kind:   "launched",
		Action: &aid,
		Signer: act.RequesterHandle,
	}
	if v := jsonInt64(params, "brief_msg", "brief_message_id"); v != nil {
		out.BriefMessageID = v
	}
	if v := jsonString(params, "modele", "model"); v != "" {
		out.Model = &v
	}
	if v := jsonString(params, "modele_source", "model_source"); v != "" {
		norm := normalizeModelSource(v)
		out.ModelSource = &norm
	} else if out.Model == nil {
		src := "tool"
		out.ModelSource = &src
	}
	out.LevelFallback = levelFallbackOf(params)
	if params != nil && (params["relais"] != nil || params["handoff"] != nil) {
		out.Kind = "successor"
		if prev := jsonString(params, "ancienne", "previous"); prev != "" {
			out.Previous = &prev
		}
		if first := jsonFirstThreadID(params, "fils", "threads"); first != nil {
			out.FirstThread = first
		}
	}
	if act.OriginThreadID != nil {
		out.Thread = &domain.WelcomeBirthThread{
			ID:          *act.OriginThreadID,
			Subject:     act.OriginSubject,
			Participant: act.IsParticipant,
		}
	}
	return out
}

func buildResumedWelcomeBirth(extras ports.WelcomeSessionExtras, relaunchState string) (domain.WelcomeBirth, bool) {
	if extras.RelaunchOf == nil || (relaunchState != "restarted" && relaunchState != "relance") {
		return domain.WelcomeBirth{}, false
	}
	var name *string
	if extras.RelaunchOfRole != nil && *extras.RelaunchOfRole != "" {
		n := *extras.RelaunchOfRole
		name = &n
	} else if extras.RelaunchOfCode != nil && *extras.RelaunchOfCode != "" {
		n := *extras.RelaunchOfCode
		name = &n
	}
	return domain.WelcomeBirth{
		Kind:       "resumed",
		RelaunchOf: extras.RelaunchOf,
		Name:       name,
	}, true
}

func normalizeModelSource(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "agora":
		return "agora"
	case "demande", "requested":
		return "requested"
	case "arbitrage", "arbitration":
		return "arbitration"
	case "outil", "tool":
		return "tool"
	default:
		return raw
	}
}

func jsonString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if m == nil {
			return ""
		}
		if v, ok := m[k].(string); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func jsonInt64(m map[string]any, keys ...string) *int64 {
	for _, k := range keys {
		if m == nil {
			return nil
		}
		switch v := m[k].(type) {
		case float64:
			n := int64(v)
			return &n
		case int64:
			n := v
			return &n
		}
	}
	return nil
}

func jsonFirstThreadID(m map[string]any, keys ...string) *int64 {
	for _, k := range keys {
		if m == nil {
			return nil
		}
		arr, ok := m[k].([]any)
		if !ok || len(arr) == 0 {
			continue
		}
		if obj, ok := arr[0].(map[string]any); ok {
			if id := jsonInt64(obj, "id"); id != nil {
				return id
			}
		}
	}
	return nil
}

func parseInstallationCapabilities(raw []byte) ([]domain.WelcomeGapItem, []domain.WelcomeStaleItem, map[string]string) {
	repoPaths := make(map[string]string)
	if len(raw) == 0 {
		return nil, nil, repoPaths
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, nil, repoPaths
	}
	gaps := parseWelcomeGaps(m)
	stale := parseWelcomeStale(m)
	parseWelcomeRepoPaths(m, repoPaths)
	return gaps, stale, repoPaths
}

func parseWelcomeGaps(m map[string]any) []domain.WelcomeGapItem {
	var gaps []domain.WelcomeGapItem
	for _, key := range []string{"gaps", "ecarts"} {
		if arr, ok := m[key].([]any); ok {
			for _, elem := range arr {
				obj, ok := elem.(map[string]any)
				if !ok {
					continue
				}
				gaps = append(gaps, domain.WelcomeGapItem{
					Instruction: jsonString(obj, "instruction", "consigne"),
					Reading:     jsonString(obj, "reading", "lecture"),
					When:        jsonString(obj, "when", "quand"),
				})
			}
			break
		}
	}
	return gaps
}

func parseWelcomeStale(m map[string]any) []domain.WelcomeStaleItem {
	var stale []domain.WelcomeStaleItem
	for _, key := range []string{"stale", "perimes"} {
		if arr, ok := m[key].([]any); ok {
			for _, elem := range arr {
				obj, ok := elem.(map[string]any)
				if !ok {
					continue
				}
				item := domain.WelcomeStaleItem{
					Kind:       jsonString(obj, "kind", "genre"),
					Path:       jsonString(obj, "path", "chemin"),
					Repository: jsonString(obj, "repository", "depot"),
					Lines:      welcomeStaleLines(obj),
					Reasons:    welcomeStaleReasons(obj),
				}
				stale = append(stale, item)
			}
			break
		}
	}
	return stale
}

func welcomeStaleLines(obj map[string]any) []int {
	var lines []int
	for _, lk := range []string{"lines", "lignes"} {
		if larr, ok := obj[lk].([]any); ok {
			for _, lv := range larr {
				if f, ok := lv.(float64); ok {
					lines = append(lines, int(f))
				}
			}
			break
		}
	}
	return lines
}

func welcomeStaleReasons(obj map[string]any) []string {
	var reasons []string
	for _, rk := range []string{"reasons", "motifs"} {
		if rarr, ok := obj[rk].([]any); ok {
			for _, rv := range rarr {
				if s, ok := rv.(string); ok {
					reasons = append(reasons, s)
				}
			}
			break
		}
	}
	return reasons
}

func parseWelcomeRepoPaths(m map[string]any, repoPaths map[string]string) {
	for _, key := range []string{"repositories_detail", "depots_detail"} {
		if arr, ok := m[key].([]any); ok {
			for _, elem := range arr {
				obj, ok := elem.(map[string]any)
				if !ok {
					continue
				}
				name := jsonString(obj, "name", "nom")
				path := jsonString(obj, "path", "chemin")
				if name != "" && path != "" {
					repoPaths[name] = path
				}
			}
			break
		}
	}
}

func buildWelcomeThreads(rows []ports.WelcomeOpenThreadRow, detail domain.SessionDetail, now time.Time, loc *time.Location) domain.WelcomeThreads {
	freshRows, otherRows := partitionWelcomeThreadRows(rows, now)

	shownFresh := freshRows
	if len(shownFresh) > domain.WelcomeShownThreads {
		shownFresh = shownFresh[:domain.WelcomeShownThreads]
	}
	items := make([]domain.WelcomeFreshThread, 0, len(shownFresh))
	for _, r := range shownFresh {
		items = append(items, welcomeFreshThreadItem(r, detail, now, loc))
	}

	rem := domain.WelcomeShownThreads - len(items)
	if rem < 0 {
		rem = 0
	}
	shownOthers := otherRows
	if len(shownOthers) > rem {
		shownOthers = shownOthers[:rem]
	}
	others := make([]domain.WelcomeCompactThread, 0, len(shownOthers))
	for _, r := range shownOthers {
		others = append(others, domain.WelcomeCompactThread{
			ID:         r.ID,
			Subject:    r.Subject,
			Unreceived: r.Unreceived,
		})
	}

	hidden := len(freshRows) + len(otherRows) - len(items) - len(others)
	unread, unreadMsgs := welcomeUnreadThreads(rows)

	return domain.WelcomeThreads{
		Items:          items,
		Total:          len(freshRows),
		Others:         others,
		OthersTotal:    len(otherRows),
		Hidden:         hidden,
		More:           hidden > 0,
		Unread:         unread,
		UnreadMessages: unreadMsgs,
		UnreadThreads:  len(unread),
	}
}

func partitionWelcomeThreadRows(rows []ports.WelcomeOpenThreadRow, now time.Time) ([]ports.WelcomeOpenThreadRow, []ports.WelcomeOpenThreadRow) {
	var freshRows, otherRows []ports.WelcomeOpenThreadRow
	for _, r := range rows {
		ageH := now.Sub(r.LastActivityAt).Hours()
		if ageH < domain.WelcomeFreshAfterHours {
			freshRows = append(freshRows, r)
		} else {
			otherRows = append(otherRows, r)
		}
	}
	return freshRows, otherRows
}

func welcomeFreshThreadItem(r ports.WelcomeOpenThreadRow, detail domain.SessionDetail, now time.Time, loc *time.Location) domain.WelcomeFreshThread {
	goalStr := ""
	if r.Goal != nil {
		goalStr = *r.Goal
	}
	var goalDate *string
	if goalStr != "" {
		goalDate = domain.WelcomeGoalShortDate(r.GoalAt, loc)
	}
	return domain.WelcomeFreshThread{
		ID:             r.ID,
		Subject:        r.Subject,
		Type:           r.Type,
		LastActivityAt: r.LastActivityAt,
		Unreceived:     r.Unreceived,
		Goal:           r.Goal,
		GoalStale:      domain.GoalIsStale(goalStr, r.GoalAt, r.MessagesSince, now),
		GoalDate:       goalDate,
		Mandate:        welcomeMandateForRow(r, detail),
	}
}

func welcomeMandateForRow(r ports.WelcomeOpenThreadRow, detail domain.SessionDetail) *domain.WelcomeMandate {
	if r.MandateHolder == nil {
		return nil
	}
	holder := ""
	if *r.MandateHolder == detail.AgentID && (r.MandateSession == nil || *r.MandateSession == detail.ID) {
		holder = "you"
	} else if r.HolderName != "" {
		if detail.OwnerUserID > 0 && r.HolderOwnerID > 0 && r.HolderOwnerID != detail.OwnerUserID {
			holder = r.HolderName
		} else if r.HolderMachine != "" {
			holder = r.HolderName + "@" + r.HolderMachine
		} else {
			holder = r.HolderName
		}
	}
	if holder == "" {
		return nil
	}
	return &domain.WelcomeMandate{Holder: holder, Mode: r.MandateMode}
}

func welcomeUnreadThreads(rows []ports.WelcomeOpenThreadRow) ([]domain.WelcomeCompactThread, int) {
	unread := make([]domain.WelcomeCompactThread, 0)
	unreadMsgs := 0
	for _, r := range rows {
		if r.Unreceived > 0 {
			unread = append(unread, domain.WelcomeCompactThread{
				ID:         r.ID,
				Subject:    r.Subject,
				Unreceived: r.Unreceived,
			})
			unreadMsgs += r.Unreceived
		}
	}
	return unread, unreadMsgs
}
