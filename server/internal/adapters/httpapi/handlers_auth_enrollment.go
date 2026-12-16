package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/shared/apiv3"
)

func (rt *Router) checkIPRateLimit(ctx context.Context, prefix string, r *http.Request, maxReq int, window time.Duration, why, whatToDo string) error {
	ip := strings.TrimSpace(clientIP(r))
	if ip == "" {
		return nil
	}
	key := prefix + ":ip:" + ip
	now := rt.deps.Clock.Now().UTC()

	rt.installLimitMu.Lock()
	defer rt.installLimitMu.Unlock()

	var st ports.RateLimitState
	var found bool
	if rt.deps.Ephemeral != nil {
		if existing, err := rt.deps.Ephemeral.GetRateLimit(ctx, key); err == nil && existing != nil {
			st = *existing
			found = true
		}
	} else if existing, ok := rt.installMemLimits[key]; ok {
		st = existing
		found = true
	}

	if !found || now.Sub(st.UpdatedAt) >= window {
		st = ports.RateLimitState{
			Failures:  1,
			UpdatedAt: now,
			Until:     now.Add(window),
		}
	} else {
		if st.Failures >= maxReq {
			retryAfter := int(st.Until.Sub(now).Seconds())
			if retryAfter < 1 {
				retryAfter = 1
			}
			return domain.RateLimited(why, whatToDo).WithRetryAfter(retryAfter)
		}
		st.Failures++
	}

	if rt.deps.Ephemeral != nil {
		_ = rt.deps.Ephemeral.SetRateLimit(ctx, key, st, window)
	} else {
		if len(rt.installMemLimits) > 512 {
			for k, v := range rt.installMemLimits {
				if now.Sub(v.UpdatedAt) >= window {
					delete(rt.installMemLimits, k)
				}
			}
		}
		rt.installMemLimits[key] = st
	}
	return nil
}

func (rt *Router) handleOnboardingText(w http.ResponseWriter, r *http.Request) {
	scheme := "http"
	if r.TLS != nil || strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https") {
		scheme = "https"
	}
	host := strings.TrimSpace(r.Host)
	if host == "" {
		host = "localhost"
	}
	base := scheme + "://" + host
	text := fmt.Sprintf(`Odea — getting started on a machine (%s)

Odea is the messaging system for users' agents. On each machine, a single
executable, odea, lives in ~/.odea/: the host service (declares sessions,
delivers messages, measures usage, launches sessions), tool integration,
agent commands (odea help), installation, updates, and uninstallation.

Install a machine:
  1. In the Odea UI, Machines view: "Connect a machine".
     You get a single-use code (10 min) and a command line to paste.
  2. On the machine, paste the command for your system:
       Linux, macOS : curl -fsS %s/api/v3/installer | sh -s -- <code>
       Windows      : & ([scriptblock]::Create((irm %s/api/v3/installer?os=windows))) <code>
     The bootstrap script downloads the host binary into ~/.odea/bin/,
     verifies its sha256, then runs odea install.
  3. odea install detects tools, folders, repositories, accounts, and
     environments, then enrolls the machine and starts the host service.

Without an installation code: run the same command without <code>; odea install
enrolls via a short code to share with the owner, who approves it in Enrollments.

Without a token:
  GET %s/api/v3/installer[?os=windows]       the bootstrap script
  GET %s/api/v3/onboarding/agora/versions    the current version manifest
`, base, base, base, base, base)
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write([]byte(text))
	}
}

type uiUserJSON struct {
	ID            int64  `json:"id"`
	Login         string `json:"login"`
	DisplayName   string `json:"display_name"`
	Email         string `json:"email"`
	PlatformAdmin bool   `json:"platform_admin"`
}

type uiOrganizationJSON struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

type uiSetupResponseJSON struct {
	User         uiUserJSON         `json:"user"`
	Organization uiOrganizationJSON `json:"organization"`
}

func (rt *Router) handleUISetup(w http.ResponseWriter, r *http.Request) {
	if strings.TrimSpace(r.Header.Get("X-Agora-Interface")) != "1" {
		WriteError(w, r, rt.deps.Logger, domain.Forbidden(
			apiv3.CodeInterfaceHeaderMiss,
			"The X-Agora-Interface: 1 header is required for setup.",
			"Send X-Agora-Interface: 1 when calling POST /api/v3/ui/setup.",
		))
		return
	}
	if err := rt.checkIPRateLimit(
		r.Context(),
		"ui:setup",
		r,
		setupIPRateLimitMax,
		setupIPRateLimitWindow,
		"Too many setup requests from this IP address.",
		"Wait a minute before trying again.",
	); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Login            string `json:"login"`
		Email            string `json:"email"`
		DisplayName      string `json:"display_name"`
		OrganizationName string `json:"organization_name"`
		PersonalCode     string `json:"personal_code"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	res, err := rt.deps.Auth.Setup(r.Context(), app.SetupInput{
		Login:            body.Login,
		Email:            body.Email,
		DisplayName:      body.DisplayName,
		OrganizationName: body.OrganizationName,
		PersonalCode:     body.PersonalCode,
		RemoteIP:         clientIP(r),
		UserAgent:        r.UserAgent(),
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	setInterfaceCookie(w, r, res.CookieToken, res.ExpiresAt)
	WriteJSON(w, http.StatusCreated, uiSetupResponseJSON{
		User: uiUserJSON{
			ID:            res.User.ID,
			Login:         res.User.Login,
			DisplayName:   res.User.DisplayName,
			Email:         res.User.Email,
			PlatformAdmin: res.User.PlatformAdmin,
		},
		Organization: uiOrganizationJSON{
			ID:   res.Organization.ID,
			Name: res.Organization.Name,
		},
	})
}

type uiLoginResponseJSON struct {
	User uiUserJSON `json:"user"`
}

func (rt *Router) handleUILogin(w http.ResponseWriter, r *http.Request) {
	if strings.TrimSpace(r.Header.Get("X-Agora-Interface")) != "1" {
		WriteError(w, r, rt.deps.Logger, domain.Forbidden(
			apiv3.CodeInterfaceHeaderMiss,
			"The X-Agora-Interface: 1 header is required for login.",
			"Send X-Agora-Interface: 1 when calling POST /api/v3/ui/login.",
		))
		return
	}
	var body struct {
		Login string `json:"login"`
		Code  string `json:"code"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	res, err := rt.deps.Auth.Login(r.Context(), app.LoginInput{
		Login:     body.Login,
		Code:      body.Code,
		RemoteIP:  clientIP(r),
		UserAgent: r.UserAgent(),
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	setInterfaceCookie(w, r, res.CookieToken, res.ExpiresAt)
	WriteJSON(w, http.StatusOK, uiLoginResponseJSON{
		User: uiUserJSON{
			ID:            res.User.ID,
			Login:         res.User.Login,
			DisplayName:   res.User.DisplayName,
			Email:         res.User.Email,
			PlatformAdmin: res.User.PlatformAdmin,
		},
	})
}

type enrollResponseJSON struct {
	UserCode     string `json:"user_code"`
	DeviceCode   string `json:"device_code"`
	Machine      string `json:"machine"`
	Account      string `json:"account"`
	Kind         string `json:"kind"`
	Interval     int    `json:"interval"`
	ExpiresIn    int    `json:"expires_in"`
	Verification string `json:"verification"`
}

func (rt *Router) handleEnroll(w http.ResponseWriter, r *http.Request) {
	if err := rt.checkIPRateLimit(
		r.Context(),
		"enroll:request",
		r,
		enrollRequestIPRateLimit,
		enrollRequestIPRateWindow,
		"Too many enrollment requests from this IP address.",
		"Wait a minute before retrying.",
	); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Machine string `json:"machine"`
		Account string `json:"account"`
		Kind    string `json:"kind"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	res, err := rt.deps.Enrollment.RequestEnrollment(r.Context(), app.RequestEnrollmentInput{
		Machine:     body.Machine,
		Account:     body.Account,
		Kind:        body.Kind,
		RequestedIP: clientIP(r),
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusCreated, enrollResponseJSON{
		UserCode:     res.Enrollment.UserCode,
		DeviceCode:   res.DeviceCode,
		Machine:      res.Enrollment.MachineName,
		Account:      res.Enrollment.Account,
		Kind:         res.Enrollment.Kind,
		Interval:     res.Enrollment.IntervalSeconds,
		ExpiresIn:    res.ExpiresIn,
		Verification: "/api/v3/admin/enrollments/" + res.Enrollment.UserCode + "/approve",
	})
}

func (rt *Router) handleGetEnrollment(w http.ResponseWriter, r *http.Request) {
	actor, ok := ActorFromContext(r.Context())
	if !ok || !actor.CanAdmin() {
		WriteError(w, r, rt.deps.Logger, domain.Forbidden(
			apiv3.CodeNotOperator,
			"Operator privileges are required to inspect enrollments.",
			"Authenticate as a platform operator and retry.",
		))
		return
	}
	code := r.PathValue("code")
	enr, err := rt.deps.Enrollment.GetEnrollmentByCode(r.Context(), code)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, enrollmentToJSON(enr, rt.deps.Clock.Now().UTC()))
}

func (rt *Router) handleApproveEnrollment(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	userCode := r.PathValue("user_code")
	var body struct {
		Machine string `json:"machine"`
		Replace bool   `json:"replace"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
	}
	enr, err := rt.deps.Enrollment.ApproveEnrollmentWithOptions(r.Context(), actor, userCode, app.ApproveEnrollmentOptions{
		Machine: body.Machine,
		Replace: body.Replace,
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, enrollmentToJSON(enr, rt.deps.Clock.Now().UTC()))
}

func (rt *Router) handleDenyEnrollment(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	userCode := r.PathValue("user_code")
	var body struct {
		Reason string `json:"reason"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	enr, err := rt.deps.Enrollment.DenyEnrollment(r.Context(), actor, userCode, body.Reason)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, enrollmentToJSON(enr, rt.deps.Clock.Now().UTC()))
}

type enrollTokenResponseJSON struct {
	Token    string `json:"token"`
	Machine  string `json:"machine"`
	Kind     string `json:"kind"`
	Replaced bool   `json:"replaced"`
}

func (rt *Router) handleEnrollToken(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if err := rt.checkIPRateLimit(
		r.Context(),
		"enroll:token",
		r,
		enrollTokenIPRateLimit,
		enrollTokenIPRateWindow,
		"Too many enrollment token polls from this IP address.",
		"Wait a minute before retrying.",
	); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		DeviceCode string `json:"device_code"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	res, err := rt.deps.Enrollment.ExchangeToken(r.Context(), body.DeviceCode)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, enrollTokenResponseJSON{
		Token:    res.Token,
		Machine:  res.Machine,
		Kind:     res.Kind,
		Replaced: res.Replaced,
	})
}
