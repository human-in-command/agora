package httpapi

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"

	"odea/server/internal/domain"
	"odea/shared/apiv3"
)

// Fields follow the sorted JSON names, the order the former map encoder used.
type uiSessionUser struct {
	DisplayName   string `json:"display_name"`
	Email         string `json:"email"`
	Login         string `json:"login"`
	PlatformAdmin bool   `json:"platform_admin"`
	ShortCode     bool   `json:"short_code"`
}

// Fields follow the sorted JSON names, the order the former map encoder used.
type uiSessionResponse struct {
	Authenticated bool           `json:"authenticated"`
	CodeDefined   bool           `json:"code_defined"`
	Lang          string         `json:"lang"`
	LockedForS    int            `json:"locked_for_s"`
	LoginRequired bool           `json:"login_required"`
	Passkeys      bool           `json:"passkeys"`
	SetupRequired bool           `json:"setup_required"`
	User          *uiSessionUser `json:"user"`
}

type uiDisplayResponse struct {
	Display string `json:"display"`
}

// Fields follow the sorted JSON names, the order the former map encoder used.
type uiVersionResponse struct {
	Modules     []string `json:"modules"`
	Stylesheets []string `json:"stylesheets"`
	Version     string   `json:"version"`
}

func (rt *Router) handleUISession(w http.ResponseWriter, r *http.Request) {
	if rt.deps.Auth == nil {
		WriteJSON(w, http.StatusOK, uiSessionResponse{
			Authenticated: false,
			SetupRequired: true,
			Lang:          detectRequestLang(r),
			CodeDefined:   false,
			LoginRequired: false,
			LockedForS:    0,
			Passkeys:      false,
			User:          nil,
		})
		return
	}
	cookieVal := extractInterfaceCookie(r)
	st, err := rt.deps.Auth.SessionState(r.Context(), cookieVal)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	lockedForS := rt.deps.Auth.CheckLoginLock(r.Context(), clientIP(r), "")
	var userPayload *uiSessionUser
	if st.User != nil {
		userPayload = &uiSessionUser{
			Login:         st.User.Login,
			DisplayName:   st.User.DisplayName,
			Email:         st.User.Email,
			PlatformAdmin: st.User.PlatformAdmin,
			ShortCode:     st.ShortCode,
		}
	}
	hasPasskeys := rt.passkeysAvailable(r)
	if hasPasskeys {
		var count int64
		if err := rt.deps.DB.QueryRow(r.Context(), `SELECT COUNT(*) FROM auth_factors WHERE kind = 'passkey'`).Scan(&count); err == nil {
			hasPasskeys = count > 0
		}
	}
	WriteJSON(w, http.StatusOK, uiSessionResponse{
		Authenticated: st.Authenticated,
		SetupRequired: st.SetupRequired,
		Lang:          detectRequestLang(r),
		CodeDefined:   st.CodeDefined,
		LoginRequired: st.LoginRequired,
		LockedForS:    lockedForS,
		Passkeys:      hasPasskeys,
		User:          userPayload,
	})
}

func (rt *Router) handleGetDisplay(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	if !actor.IsAuthenticated() {
		WriteError(w, r, rt.deps.Logger, domain.Unauthorized(
			apiv3.CodeMissingToken,
			"Authentication is required.",
			"Sign in or provide a valid session token.",
		))
		return
	}
	val := "inline"
	var raw *string
	var err error
	if !strings.HasPrefix(r.URL.Path, "/api/v3/ui/") && actor.AgentID > 0 {
		err = rt.deps.DB.QueryRow(r.Context(), `SELECT display FROM agents WHERE id = $1`, actor.AgentID).Scan(&raw)
	} else if actor.UserID > 0 {
		err = rt.deps.DB.QueryRow(r.Context(), `SELECT display FROM users WHERE id = $1`, actor.UserID).Scan(&raw)
	}
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("read display preference: %w", err))
		return
	}
	if raw != nil && (*raw == "inline" || *raw == "large") {
		val = *raw
	}
	WriteJSON(w, http.StatusOK, uiDisplayResponse{
		Display: val,
	})
}

func (rt *Router) handleSetDisplay(w http.ResponseWriter, r *http.Request) {
	var actor domain.Actor
	if strings.HasPrefix(r.URL.Path, "/api/v3/ui/") {
		var err error
		actor, err = rt.requireUIOperator(r)
		if err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
	} else {
		actor, _ = ActorFromContext(r.Context())
		if !actor.IsAuthenticated() {
			WriteError(w, r, rt.deps.Logger, domain.Unauthorized(
				apiv3.CodeMissingToken,
				"Authentication is required.",
				"Sign in or provide a valid session token.",
			))
			return
		}
	}
	var body struct {
		Display string `json:"display"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	val := strings.TrimSpace(strings.ToLower(body.Display))
	if val != "inline" && val != "large" {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Display preference must be 'inline' or 'large'.",
			"Send {\"display\": \"inline\"} or {\"display\": \"large\"}.",
			apiv3.FieldProblem{Name: "display", Problem: "must be 'inline' or 'large'"},
		))
		return
	}
	var dbErr error
	if !strings.HasPrefix(r.URL.Path, "/api/v3/ui/") && actor.AgentID > 0 {
		_, dbErr = rt.deps.DB.Exec(r.Context(), `UPDATE agents SET display = $1 WHERE id = $2`, val, actor.AgentID)
	} else if actor.UserID > 0 {
		_, dbErr = rt.deps.DB.Exec(r.Context(), `UPDATE users SET display = $1 WHERE id = $2`, val, actor.UserID)
	}
	if dbErr != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("persist display preference: %w", dbErr))
		return
	}
	WriteJSON(w, http.StatusOK, uiDisplayResponse{
		Display: val,
	})
}

func (rt *Router) handleUIVersion(w http.ResponseWriter, _ *http.Request) {
	ver := rt.staticAssetVersion()
	if ver == "" {
		ver = rt.deps.Version
	}
	if ver == "" {
		ver = "dev"
	}
	w.Header().Set("Cache-Control", "no-store")
	WriteJSON(w, http.StatusOK, uiVersionResponse{
		Version:     ver,
		Stylesheets: rt.listStaticStylesheets(),
		Modules:     rt.listStaticModules(),
	})
}
