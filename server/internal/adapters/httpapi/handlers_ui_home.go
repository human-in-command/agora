package httpapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"odea/server/internal/domain"
	"odea/server/internal/ports"
	"odea/server/internal/reqcache"
	"odea/shared/apiv3"
)

func (rt *Router) handleUILogout(w http.ResponseWriter, r *http.Request) {
	if strings.TrimSpace(r.Header.Get("X-Odea-Interface")) != "1" {
		WriteError(w, r, rt.deps.Logger, domain.Forbidden(
			apiv3.CodeInterfaceHeaderMiss,
			"The X-Odea-Interface: 1 header is required for logout.",
			"Send X-Odea-Interface: 1 when calling POST /api/v3/ui/logout.",
		))
		return
	}
	if rt.deps.Auth != nil {
		if val := strings.TrimSpace(readInterfaceCookie(r)); val != "" {
			if err := rt.deps.Auth.Logout(r.Context(), val); err != nil {
				WriteError(w, r, rt.deps.Logger, err)
				return
			}
		}
	}
	http.SetCookie(w, &http.Cookie{
		Name:     "__Host-odea_interface",
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteLaxMode,
	})
	http.SetCookie(w, &http.Cookie{
		Name:     "odea_interface",
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
	WriteJSON(w, http.StatusOK, uiLogoutResponse{Ok: true})
}
func (rt *Router) handleUIMe(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	profile, err := rt.deps.UI.GetMe(r.Context(), actor)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	orgs := make([]uiMeOrg, 0, len(profile.Organizations))
	for _, o := range profile.Organizations {
		orgs = append(orgs, uiMeOrg{
			ID:    o.ID,
			Name:  o.Name,
			Role:  o.Role,
			State: o.State,
		})
	}
	var primaryOrg *uiMeOrg
	if len(orgs) > 0 {
		primaryOrg = &orgs[0]
	}

	autoThreshold := autoHandoffDefaultThreshold
	if profile.AutoSuccessorThreshold != nil && *profile.AutoSuccessorThreshold > 0 {
		autoThreshold = *profile.AutoSuccessorThreshold
	}
	WriteJSON(w, http.StatusOK, uiMeResponse{
		User: uiMeUser{
			ID:            profile.User.ID,
			Login:         profile.User.Login,
			DisplayName:   profile.User.DisplayName,
			Email:         profile.User.Email,
			PlatformAdmin: profile.User.PlatformAdmin,
			State:         profile.User.State,
			CreatedAt:     profile.User.CreatedAt.UTC().Format(time.RFC3339Nano),
		},
		Organization:  primaryOrg,
		Organizations: orgs,
		PlatformAdmin: profile.User.PlatformAdmin,
		Preferences: uiMePreferences{
			Display:                       profile.Display,
			AutoSuccessor:                 profile.AutoSuccessor,
			AutoSuccessorThreshold:        autoThreshold,
			AutoSwitchOnUnavailable:       profile.AutoSwitchOnUnavailable,
			WakeupsPaused:                 profile.WakeupsPaused,
			WarmHibernateEnabled:          profile.WarmHibernateEnabled,
			WarmHibernateIdleMinutes:      profile.WarmHibernateIdleMinutes,
			WarmHibernateContextMin:       profile.WarmHibernateContextMin,
			WarmHibernateFallbackRequests: profile.WarmHibernateFallbackRequests,
			WarmHibernateFallbackTokens:   profile.WarmHibernateFallbackTokens,
		},
	})
}

func (rt *Router) handleUIForYou(w http.ResponseWriter, r *http.Request) {
	ctx, timer := newStageTimer(r.Context())
	r = r.WithContext(ctx)
	defer func() { timer.logRouteIfSlow(rt.deps.Logger, "GET /api/v3/ui/for-you", forYouSlowThreshold) }()
	actor, _ := ActorFromContext(r.Context())
	contextMode, err := rt.contextModeParam(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	data, err := rt.deps.UI.GetForYou(r.Context(), actor)
	timer.mark("get_for_you")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	payload := rt.buildUIForYouJSON(r.Context(), actor, data)
	timer.mark("build_json")
	unapprovedRepos := rt.loadForYouUnapprovedRepositories(r.Context(), actor.UserID)
	timer.mark("unapproved_repos")
	payload.UnapprovedRepositories = marshalRawItems(unapprovedRepos)
	payload.Badge += len(payload.UnapprovedRepositories)
	// The work/personal context filter: the other context's items leave the lists and the badge.
	filterForYouByContext(&payload, contextMode)
	WriteJSON(w, http.StatusOK, payload)
	timer.mark("write_json")
}

func marshalRawItems[T any](items []T) []json.RawMessage {
	out := make([]json.RawMessage, 0, len(items))
	for _, it := range items {
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(it); err != nil {
			continue
		}
		out = append(out, bytes.TrimSuffix(buf.Bytes(), []byte("\n")))
	}
	return out
}

func (rt *Router) handleUIOverview(w http.ResponseWriter, r *http.Request) {
	ctx, timer := newStageTimer(reqcache.WithProjectIndexes(withPublicNameCache(r.Context())))
	r = r.WithContext(ctx)
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	windowH, err := parseOptionalWindowHours(r.URL.Query().Get("window_h"), 3)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	contextMode, err := rt.contextModeParam(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if windowH < 0 || windowH > 720 {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"window_h must be between 0 and 720.",
			"Pass a valid window_h query parameter (e.g. 3, 24, 168, 720, or 0).",
			apiv3.FieldProblem{Name: "window_h", Problem: "must be between 0 and 720"},
		))
		return
	}
	windowHours := windowH
	defer func() { timer.logWindowIfSlow(rt.deps.Logger, "GET /api/v3/ui/overview", windowHours) }()
	payload := rt.buildUIOverviewJSON(r.Context(), actor, windowH)
	var teamVisible map[int64]bool
	if contextMode != domain.SpaceKeyAll {
		teamVisible = rt.teamsVisibleUnder(r.Context(), actor.UserID, overviewTeamIDs(&payload), contextMode)
	}
	filterOverviewByContext(&payload, contextMode, teamVisible)
	timer.mark("assemble")
	WriteJSON(w, http.StatusOK, payload)
	timer.mark("write_json")
}

func (rt *Router) handleUINetwork(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	windowH, err := parseOptionalWindowHours(r.URL.Query().Get("window_h"), 24)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	res, err := rt.deps.UI.GetNetwork(r.Context(), actor, windowH)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	machines := make([]uiNetworkMachine, 0, len(res.Graph.Machines))
	for _, m := range res.Graph.Machines {
		machines = append(machines, uiNetworkMachine{
			ID:             m.ID,
			Name:           m.Name,
			Kind:           m.Kind,
			Online:         m.Online,
			ActiveSessions: m.ActiveSessions,
		})
	}
	sessions := make([]uiNetworkSession, 0, len(res.Graph.Sessions))
	for _, s := range res.Graph.Sessions {
		sessions = append(sessions, uiNetworkSession{
			ID:          s.ID,
			Code:        s.Code,
			Handle:      s.Handle,
			AgentName:   s.AgentName,
			AgentType:   s.AgentType,
			MachineID:   s.MachineID,
			MachineName: s.MachineName,
			Repo:        s.Repo,
			Role:        s.Role,
			LastSeenAt:  s.LastSeenAt.UTC().Format(time.RFC3339Nano),
		})
	}
	threads := make([]uiNetworkThread, 0, len(res.Graph.Threads))
	for _, th := range res.Graph.Threads {
		threads = append(threads, uiNetworkThread{
			ID:             th.ID,
			Subject:        th.Subject,
			State:          th.State,
			MessageCount:   th.MessageCount,
			LastActivityAt: th.LastActivityAt.UTC().Format(time.RFC3339Nano),
		})
	}
	links := make([]uiNetworkLink, 0, len(res.Graph.Links))
	for _, l := range res.Graph.Links {
		links = append(links, uiNetworkLink{
			SourceType: l.SourceType,
			SourceID:   l.SourceID,
			TargetType: l.TargetType,
			TargetID:   l.TargetID,
			Kind:       l.Kind,
			Weight:     l.Weight,
		})
	}

	WriteJSON(w, http.StatusOK, uiNetworkResponse{
		Machines:   machines,
		Sessions:   sessions,
		Threads:    threads,
		Links:      links,
		WindowH:    res.WindowHours,
		ServerTime: res.ServerTime.UTC().Format(time.RFC3339Nano),
	})
}

func (rt *Router) handleUIActivity(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	q := r.URL.Query()

	filter := ports.UIActivityFilter{
		Action:     strings.TrimSpace(q.Get("action")),
		ObjectType: strings.TrimSpace(q.Get("object_type")),
	}
	if rawLimit := strings.TrimSpace(q.Get("limit")); rawLimit != "" {
		n, err := strconv.Atoi(rawLimit)
		if err != nil || n <= 0 {
			WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
				apiv3.CodeInvalidField,
				"limit must be a positive integer.",
				"Pass a positive integer limit between 1 and 200.",
				apiv3.FieldProblem{Name: "limit", Problem: "must be a positive integer"},
			))
			return
		}
		filter.Limit = n
	}
	if rawSince := strings.TrimSpace(q.Get("since")); rawSince != "" {
		ts, err := time.Parse(time.RFC3339, rawSince)
		if err != nil {
			WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
				apiv3.CodeInvalidField,
				fmt.Sprintf("since %q is not a valid RFC3339 timestamp.", rawSince),
				"Pass an ISO-8601 / RFC3339 timestamp such as 2026-12-01T12:00:00Z.",
				apiv3.FieldProblem{Name: "since", Problem: "must be a valid RFC3339 timestamp"},
			))
			return
		}
		filter.Since = &ts
	}

	entries, err := rt.deps.UI.ListActivity(r.Context(), actor, filter)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	items := make([]uiActivityEntry, 0, len(entries))
	for _, e := range entries {
		var details any
		if len(e.Details) > 0 {
			_ = json.Unmarshal(e.Details, &details)
		}
		items = append(items, uiActivityEntry{
			ID:             e.ID,
			At:             e.At.UTC().Format(time.RFC3339Nano),
			ActorKind:      e.ActorKind,
			ActorUserID:    e.ActorUserID,
			ActorAgentID:   e.ActorAgentID,
			ActorSessionID: e.ActorSessionID,
			Action:         e.Action,
			ObjectType:     e.ObjectType,
			ObjectID:       e.ObjectID,
			Details:        details,
		})
	}

	WriteJSON(w, http.StatusOK, uiActivityListResponse{
		Entries:    items,
		Items:      items,
		Count:      len(items),
		ServerTime: rt.deps.Clock.Now().UTC().Format(time.RFC3339Nano),
	})
}

func parseOptionalWindowHours(raw string, def int) (int, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return def, nil
	}
	v, err := strconv.Atoi(trimmed)
	if err != nil {
		return 0, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"window_h must be an integer.",
			"Pass an integer number of hours (0 for all time, up to 720).",
			apiv3.FieldProblem{Name: "window_h", Problem: "must be an integer"},
		)
	}
	return v, nil
}
