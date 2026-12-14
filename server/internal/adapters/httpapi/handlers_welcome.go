package httpapi

import (
	"net/http"
	"strings"

	"agora/server/internal/app"
	"agora/server/internal/domain"
)

func (rt *Router) handleSessionWelcome(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	sessionID, err := parsePositiveID(r.PathValue("session_id"), "session_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	q := r.URL.Query()
	shortRaw := strings.ToLower(strings.TrimSpace(q.Get("short")))
	if shortRaw == "" {
		shortRaw = strings.ToLower(strings.TrimSpace(q.Get("court")))
	}
	short := shortRaw == "true" || shortRaw == "1"

	access := strings.ToLower(strings.TrimSpace(q.Get("access")))
	if access == "" {
		access = strings.ToLower(strings.TrimSpace(q.Get("acces")))
	}

	scheme := "http"
	if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	baseURL := ""
	if r.Host != "" {
		baseURL = scheme + "://" + r.Host
	}

	sheet, err := rt.deps.Sessions.GetWelcomeWithOptions(r.Context(), actor, sessionID, app.WelcomeOptions{
		Short:   short,
		Access:  access,
		BaseURL: baseURL,
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	format := strings.ToLower(strings.TrimSpace(q.Get("format")))
	if format == "text" {
		text := sheet.Text
		if IsLegacyAgoraConnector(r) {
			text = domain.AdaptLegacyCLIText(text)
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(text))
		return
	}

	WriteJSON(w, http.StatusOK, map[string]any{
		// Backward-compatible top-level fields.
		"session_id": sheet.Session.ID,
		"code":       sheet.Session.Code,
		"handle":     sheet.Session.Handle(),
		"machine":    sheet.Session.MachineName,
		"repo":       sheet.Session.Repo,
		"role":       sheet.Session.Role,
		"text":       sheet.Text,
		"welcome":    sheet.Text,
		// Full structured v3 welcome fields.
		"lang":                    sheet.Data.Lang,
		"identity":                sheet.Data.Identity,
		"session":                 sheet.Data.Session,
		"birth":                   sheet.Data.Birth,
		"invitations":             sheet.Data.Invitations,
		"threads":                 sheet.Data.Threads,
		"requests":                sheet.Data.Requests,
		"breadcrumbs":             sheet.Data.Breadcrumbs,
		"stale":                   sheet.Data.Stale,
		"gaps":                    sheet.Data.Gaps,
		"repository":              sheet.Data.Repository,
		"shared_external_threads": sheet.Data.SharedExternalThreads,
		"client_zdr_threads":      sheet.Data.ClientZDRThreads,
		"rules":                   sheet.Data.Rules,
		"base_rules":              sheet.Data.BaseRules,
		"commands":                sheet.Data.Commands,
		"short":                   sheet.Data.Short,
		"access":                  sheet.Data.Access,
		"base_url":                sheet.Data.BaseURL,
		"inbox_pending":           sheet.Data.InboxPending,
		"waiting":                 sheet.Data.Waiting,
		"question_human":          sheet.Data.QuestionHuman,
		"news":                    sheet.Data.News,
	})
}
