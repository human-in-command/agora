package httpapi

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/shared/apiv3"
)

// Dependencies groups all services and infrastructure hooks needed by the HTTP router.
type Dependencies struct {
	Version    string
	Clock      ports.Clock
	Logger     *slog.Logger
	Metrics    *Metrics
	ReadyCheck func(ctx context.Context) error

	DB            *pgxpool.Pool
	Auth          *app.AuthService
	Enrollment    *app.EnrollmentService
	Machines      *app.MachineService
	Sessions      *app.SessionService
	Messaging     *app.MessagingService
	Content       *app.ContentService
	Orchestration *app.OrchestrationService
	Projects      *app.ProjectsService
	UI            *app.UIService
	EventBus      ports.EventBus
	Ephemeral     ports.EphemeralStore

	SSEHeartbeatInterval time.Duration
	StaticDir            string
	BinariesDir          string
	PasskeyRPID          string
	PasskeyOrigin        string
}

// Router holds the HTTP handlers and exposes the fully wrapped http.Handler.
type Router struct {
	deps             Dependencies
	mux              *http.ServeMux
	passkeys         *passkeyCeremonyStore
	telemetry        *uiTelemetryCollector
	installLimitMu   sync.Mutex
	installMemLimits map[string]ports.RateLimitState
}

// NewRouter constructs the /api/v3/ HTTP handler with its middleware chain.
func NewRouter(deps Dependencies) http.Handler {
	if deps.Clock == nil {
		deps.Clock = ports.RealClock{}
	}
	if deps.Metrics == nil {
		deps.Metrics = NewMetrics(nil)
	}
	if deps.Sessions != nil && deps.Orchestration != nil {
		deps.Sessions.SetSpawnAttacher(deps.Orchestration)
	}
	if deps.Auth != nil && deps.Ephemeral != nil {
		deps.Auth.SetEphemeralStore(deps.Ephemeral)
	}
	r := &Router{
		deps:             deps,
		mux:              http.NewServeMux(),
		passkeys:         newPasskeyCeremonyStore(deps.Ephemeral),
		telemetry:        newUITelemetryCollector(deps.Clock.Now().UTC()),
		installMemLimits: make(map[string]ports.RateLimitState),
	}
	r.registerRoutes()

	var h http.Handler = http.HandlerFunc(r.serveMuxWithJSONErrors)
	h = authMiddleware(deps.Auth, deps.Logger)(h)
	h = observabilityMiddleware(deps.Logger, deps.Metrics, r.telemetry)(h)
	h = requestIDMiddleware(h)
	h = recoverMiddleware(deps.Logger)(h)
	return h
}

type probeResponseWriter struct {
	header http.Header
	status int
}

func (p *probeResponseWriter) Header() http.Header         { return p.header }
func (p *probeResponseWriter) Write(b []byte) (int, error) { return len(b), nil }
func (p *probeResponseWriter) WriteHeader(code int)        { p.status = code }

func (rt *Router) serveMuxWithJSONErrors(w http.ResponseWriter, r *http.Request) {
	h, pattern := rt.mux.Handler(r)
	if pattern != "" {
		rt.mux.ServeHTTP(w, r)
		return
	}
	probe := &probeResponseWriter{header: make(http.Header), status: http.StatusNotFound}
	h.ServeHTTP(probe, r)
	if probe.status == http.StatusMethodNotAllowed {
		if allow := probe.header.Get("Allow"); allow != "" {
			w.Header().Set("Allow", allow)
		}
		WriteError(w, r, rt.deps.Logger, domain.NewRefusal(
			http.StatusMethodNotAllowed,
			apiv3.CodeMethodNotAllowed,
			"HTTP method is not allowed for this endpoint.",
			"Check the Allow header and use a supported HTTP method.",
		))
		return
	}
	rt.handleAPINotFound(w, r)
}

func (rt *Router) registerRoutes() {
	// Probes and observability
	rt.mux.HandleFunc("GET /healthz", rt.handleHealthz)
	rt.mux.HandleFunc("GET /readyz", rt.handleReadyz)
	rt.mux.Handle("GET /metrics", rt.deps.Metrics)
	rt.mux.HandleFunc("GET /api/v3/health", rt.handleAPIHealth)

	// Setup and human UI login
	rt.mux.HandleFunc("POST /api/v3/ui/setup", rt.handleUISetup)
	rt.mux.HandleFunc("POST /api/v3/ui/login", rt.handleUILogin)

	// Machine enrollment device flow
	rt.mux.HandleFunc("POST /api/v3/enroll", rt.handleEnroll)
	rt.mux.HandleFunc("GET /api/v3/enroll/{code}", rt.handleGetEnrollment)
	rt.mux.HandleFunc("POST /api/v3/enroll/token", rt.handleEnrollToken)
	rt.mux.HandleFunc("POST /api/v3/admin/enrollments/{user_code}/approve", rt.handleApproveEnrollment)
	rt.mux.HandleFunc("POST /api/v3/admin/enrollments/{user_code}/deny", rt.handleDenyEnrollment)
	rt.mux.HandleFunc("POST /api/v3/ui/enroll/{user_code}/approve", rt.handleApproveEnrollment)

	// Machines and capabilities
	rt.mux.HandleFunc("GET /api/v3/machines", rt.handleMachinesParity)
	rt.mux.HandleFunc("GET /api/v3/ui/machines", rt.handleListUIMachines)
	rt.mux.HandleFunc("GET /api/v3/admin/machines", rt.handleListAdminMachines)
	rt.mux.HandleFunc("GET /api/v3/capabilities", rt.handleCapabilities)

	// Sessions and welcome sheet
	rt.mux.HandleFunc("POST /api/v3/sessions", rt.handleDeclareSession)
	rt.mux.HandleFunc("GET /api/v3/sessions", rt.handleListSessions)
	rt.mux.HandleFunc("GET /api/v3/sessions/me", rt.handleGetSessionMe)
	rt.mux.HandleFunc("GET /api/v3/sessions/{session_id}", rt.handleGetSession)
	rt.mux.HandleFunc("GET /api/v3/sessions/{session_id}/capabilities", rt.handleGetSessionCapabilities)
	rt.mux.HandleFunc("PATCH /api/v3/sessions/{session_id}", rt.handlePatchSession)
	rt.mux.HandleFunc("DELETE /api/v3/sessions/{session_id}", rt.handleDeleteSession)
	rt.mux.HandleFunc("GET /api/v3/sessions/{session_id}/welcome", rt.handleSessionWelcome)
	rt.mux.HandleFunc("GET /api/v3/connector/sessions", rt.handleListConnectorSessions)
	rt.mux.HandleFunc("GET /api/v3/ui/sessions", rt.handleUIListSessionsParity)

	rt.registerMessagingRoutes()
	rt.registerContentRoutes()
	rt.registerOrchestrationRoutes()
	rt.registerProjectRoutes()
	rt.registerUIRoutes()
	rt.registerUIActionRoutes()
	rt.registerPasskeyRoutes()
	rt.registerOnboardingRoutes()
	rt.registerParityGapRoutes()
	rt.registerCLIParityO5Routes()
	rt.registerUIParityO6Routes(rt.mux)
	rt.registerStaticRoutes()
}

func (rt *Router) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (rt *Router) handleReadyz(w http.ResponseWriter, r *http.Request) {
	if rt.deps.ReadyCheck != nil {
		if err := rt.deps.ReadyCheck(r.Context()); err != nil {
			WriteJSON(w, http.StatusServiceUnavailable, map[string]string{
				"status": "degraded",
			})
			return
		}
	}
	WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (rt *Router) handleAPIHealth(w http.ResponseWriter, r *http.Request) {
	deep := r.URL.Query().Get("deep") == "true" || r.URL.Query().Get("deep") == "1"
	status := "ok"
	httpStatus := http.StatusOK
	if deep && rt.deps.ReadyCheck != nil {
		if err := rt.deps.ReadyCheck(r.Context()); err != nil {
			status = "degraded"
			httpStatus = http.StatusServiceUnavailable
		}
	}
	ver := rt.deps.Version
	if ver == "" {
		ver = "dev"
	}
	nowStr := rt.deps.Clock.Now().UTC().Format(time.RFC3339Nano)
	canWrite := status == "ok"
	var writeErr any
	if !canWrite {
		writeErr = "readiness check failed"
	}
	WriteJSON(w, httpStatus, map[string]any{
		"status":           status,
		"server_time":      nowStr,
		"version":          ver,
		"can_write":        canWrite,
		"fake_clock":       false,
		"write_checked_at": nowStr,
		"write_error":      writeErr,
		"not_covered": []string{
			"transport: server socket, port, firewall (the probe answers from inside the process)",
			"business routes (sessions, threads, messages, authentication)",
			"external connectors and remote machines",
			"long-running background workers",
		},
	})
}

func (rt *Router) handleAPINotFound(w http.ResponseWriter, r *http.Request) {
	WriteError(w, r, rt.deps.Logger, domain.NotFound(
		apiv3.CodeNotFound,
		"The requested API route or resource was not found.",
		"Verify the endpoint path and resource identifier.",
	))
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
	WriteJSON(w, http.StatusCreated, map[string]any{
		"user": map[string]any{
			"id":             res.User.ID,
			"login":          res.User.Login,
			"display_name":   res.User.DisplayName,
			"email":          res.User.Email,
			"platform_admin": res.User.PlatformAdmin,
		},
		"organization": map[string]any{
			"id":   res.Organization.ID,
			"name": res.Organization.Name,
		},
	})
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
	WriteJSON(w, http.StatusOK, map[string]any{
		"user": map[string]any{
			"id":             res.User.ID,
			"login":          res.User.Login,
			"display_name":   res.User.DisplayName,
			"email":          res.User.Email,
			"platform_admin": res.User.PlatformAdmin,
		},
	})
}

func (rt *Router) handleEnroll(w http.ResponseWriter, r *http.Request) {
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
	WriteJSON(w, http.StatusCreated, map[string]any{
		"user_code":    res.Enrollment.UserCode,
		"device_code":  res.DeviceCode,
		"machine":      res.Enrollment.MachineName,
		"account":      res.Enrollment.Account,
		"kind":         res.Enrollment.Kind,
		"interval":     res.Enrollment.IntervalSeconds,
		"expires_in":   res.ExpiresIn,
		"verification": "/api/v3/admin/enrollments/" + res.Enrollment.UserCode + "/approve",
	})
}

func (rt *Router) handleGetEnrollment(w http.ResponseWriter, r *http.Request) {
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
	enr, err := rt.deps.Enrollment.ApproveEnrollment(r.Context(), actor, userCode)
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

func (rt *Router) handleEnrollToken(w http.ResponseWriter, r *http.Request) {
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
	WriteJSON(w, http.StatusOK, map[string]any{
		"token":    res.Token,
		"machine":  res.Machine,
		"kind":     res.Kind,
		"replaced": res.Replaced,
	})
}

func (rt *Router) handleListMachines(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	includeRetired := r.URL.Query().Get("retired") == "true" || r.URL.Query().Get("retired") == "1"
	list, err := rt.deps.Machines.ListMachines(r.Context(), actor, includeRetired)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	items := make([]map[string]any, 0, len(list))
	for _, m := range list {
		items = append(items, machineToJSON(m))
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"machines": items,
	})
}

func (rt *Router) handleListUIMachines(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	includeRetired := r.URL.Query().Get("retired") == "true" || r.URL.Query().Get("retired") == "1"
	list, err := rt.deps.Machines.ListMachines(r.Context(), actor, includeRetired)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	items := make([]map[string]any, 0, len(list))
	for _, m := range list {
		items = append(items, machineToJSON(m))
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"machines": items,
		"items":    items,
	})
}

func (rt *Router) handleListAdminMachines(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	includeRetired := r.URL.Query().Get("retired") == "true" || r.URL.Query().Get("retired") == "1"
	list, err := rt.deps.Machines.ListAdminMachines(r.Context(), actor, includeRetired)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	items := make([]map[string]any, 0, len(list))
	for _, m := range list {
		items = append(items, machineToJSON(m))
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"machines": items,
	})
}

func (rt *Router) handleCapabilities(w http.ResponseWriter, _ *http.Request) {
	WriteJSON(w, http.StatusOK, rt.deps.Sessions.Capabilities())
}

func (rt *Router) handleDeclareSession(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	var body struct {
		AgentType      string `json:"agent_type"`
		Adapter        string `json:"adapter"`
		Name           string `json:"name"`
		Repo           string `json:"repo"`
		Role           string `json:"role"`
		SessionKey     string `json:"session_key"`
		WakeMode       string `json:"wake_mode"`
		PID            *int   `json:"pid"`
		CWD            string `json:"cwd"`
		Remote         string `json:"remote"`
		RepoRoot       string `json:"repo_root"`
		Action         *int64 `json:"action"`
		ActionID       *int64 `json:"action_id"`
		LaunchActionID *int64 `json:"launch_action_id"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var launchActionID *int64
	for _, cand := range []*int64{body.Action, body.ActionID, body.LaunchActionID} {
		if cand != nil && *cand > 0 {
			id := *cand
			launchActionID = &id
			break
		}
	}
	res, err := rt.deps.Sessions.DeclareSession(r.Context(), actor, app.DeclareSessionInput{
		AgentType:  body.AgentType,
		Adapter:    body.Adapter,
		Name:       body.Name,
		Repo:       body.Repo,
		Role:       body.Role,
		SessionKey: body.SessionKey,
		WakeMode:   body.WakeMode,
		PID:        body.PID,
		CWD:        body.CWD,
		Remote:     body.Remote,
		RepoRoot:   body.RepoRoot,
		ActionID:   launchActionID,
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"session_id":     res.Session.ID,
		"code":           res.Session.Code,
		"outcome":        res.Outcome,
		"adapter":        res.Session.Adapter,
		"wake_mode":      res.Session.WakeMode,
		"role":           res.Session.Role,
		"relaunch_state": res.Session.RelaunchState,
		"identity": map[string]any{
			"handle":     res.Session.Handle(),
			"name":       res.Session.AgentName,
			"machine":    res.Session.MachineName,
			"agent_type": res.Session.AgentType,
			"repo":       res.Session.Repo,
		},
	})
}

func (rt *Router) handleListSessions(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	list, err := rt.deps.Sessions.ListSessions(r.Context(), actor)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"sessions": sessionsToJSON(list),
	})
}

func (rt *Router) handleListConnectorSessions(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	list, err := rt.deps.Sessions.ListConnectorSessions(r.Context(), actor)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	items := sessionsToJSON(list)
	if rt.deps.DB != nil && len(list) > 0 {
		sids := make([]int64, 0, len(list))
		for _, s := range list {
			sids = append(sids, s.ID)
		}
		type connMeta struct {
			deliverer  *string
			measuredAt *time.Time
		}
		metaByID := make(map[int64]connMeta, len(sids))
		if rows, qErr := rt.deps.DB.Query(r.Context(), `
			SELECT s.id, COALESCE(sd.deliverer, s.deliverer), sm.measured_at
			FROM sessions s
			LEFT JOIN session_deliverers sd ON sd.session_id = s.id
			LEFT JOIN session_metrics sm ON sm.session_id = s.id
			WHERE s.id = ANY($1::bigint[])
		`, sids); qErr == nil {
			for rows.Next() {
				var sid int64
				var deliv *string
				var measAt *time.Time
				if rows.Scan(&sid, &deliv, &measAt) == nil {
					metaByID[sid] = connMeta{deliverer: deliv, measuredAt: measAt}
				}
			}
			rows.Close()
		}
		for i, s := range list {
			if cm, ok := metaByID[s.ID]; ok {
				items[i]["deliverer"] = cm.deliverer
				items[i]["measured_at"] = nullableTime(cm.measuredAt)
			} else {
				items[i]["deliverer"] = nil
				items[i]["measured_at"] = nil
			}
		}
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"machine":  actor.MachineName,
		"sessions": items,
	})
}

func (rt *Router) handleListUISessions(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	list, err := rt.deps.Sessions.ListUISessions(r.Context(), actor)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	items := sessionsToJSON(list)
	WriteJSON(w, http.StatusOK, map[string]any{
		"sessions": items,
		"items":    items,
	})
}

func (rt *Router) handleGetSessionMe(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	if actor.SessionID <= 0 {
		WriteError(w, r, rt.deps.Logger, domain.Forbidden(
			apiv3.CodeSessionRequired,
			"An active session header is required for /api/v3/sessions/me.",
			"Provide X-Agora-Session alongside X-Agora-Token.",
		))
		return
	}
	detail, err := rt.deps.Sessions.GetSession(r.Context(), actor, actor.SessionID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, sessionToJSON(detail))
}

func (rt *Router) handleGetSession(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	sessionID, err := parsePositiveID(r.PathValue("session_id"), "session_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	detail, err := rt.deps.Sessions.GetSession(r.Context(), actor, sessionID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, sessionToJSON(detail))
}

func (rt *Router) handlePatchSession(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	sessionID, err := parsePositiveID(r.PathValue("session_id"), "session_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var raw map[string]any
	if err := DecodeJSON(w, r, &raw, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var in app.PatchSessionInput
	if v, ok := raw["role"]; ok {
		in.HasRole = true
		if v != nil {
			s, ok := v.(string)
			if !ok {
				WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
					apiv3.CodeInvalidField,
					"Role must be a string or null.",
					"Provide a string role or null to clear it.",
					apiv3.FieldProblem{Name: "role", Problem: "must be string or null"},
				))
				return
			}
			in.Role = s
		}
	}
	if v, ok := raw["push_paused"]; ok && v != nil {
		b, ok := v.(bool)
		if !ok {
			WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
				apiv3.CodeInvalidField,
				"push_paused must be a boolean.",
				"Provide true or false for push_paused.",
				apiv3.FieldProblem{Name: "push_paused", Problem: "must be boolean"},
			))
			return
		}
		in.PushPaused = &b
	}
	if v, ok := raw["presence"]; ok {
		in.HasPresence = true
		if v != nil {
			s, ok := v.(string)
			if !ok {
				WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
					apiv3.CodeInvalidField,
					"presence must be a string or null.",
					"Provide available, busy, away, or null.",
					apiv3.FieldProblem{Name: "presence", Problem: "must be string or null"},
				))
				return
			}
			in.Presence = s
		}
	}
	if v, ok := raw["presence_note"]; ok {
		in.HasPresenceNote = true
		if v != nil {
			s, ok := v.(string)
			if !ok {
				WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
					apiv3.CodeInvalidField,
					"presence_note must be a string or null.",
					"Provide a string presence note or null.",
					apiv3.FieldProblem{Name: "presence_note", Problem: "must be string or null"},
				))
				return
			}
			in.PresenceNote = s
		}
	}
	updated, err := rt.deps.Sessions.PatchSession(r.Context(), actor, sessionID, in)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	resp := sessionToJSON(updated)
	if rt.deps.Orchestration != nil {
		presMap := rt.deps.Orchestration.GetSessionPresences(r.Context(), []int64{updated.ID})
		if p, ok := presMap[updated.ID]; ok {
			resp["presence"] = nullableString(p.Presence)
			resp["presence_note"] = nullableString(p.PresenceNote)
			resp["presence_at"] = nullableTime(p.PresenceAt)
		}
	}
	if rt.deps.EventBus != nil && (in.HasPresence || in.HasPresenceNote || in.HasRole || in.PushPaused != nil) {
		payload, _ := json.Marshal(map[string]any{"session_id": updated.ID})
		ev := ports.Event{
			Type:       "session.presence",
			Payload:    payload,
			OccurredAt: rt.deps.Clock.Now().UTC(),
		}
		if updated.OwnerUserID > 0 {
			ch := UIUserEventChannel(updated.OwnerUserID)
			ev.Channel = ch
			_ = rt.deps.EventBus.Publish(r.Context(), ch, ev)
		}
		rt.publishSessionTeamUIEvent(r.Context(), []int64{updated.ID}, "session.presence")
	}
	WriteJSON(w, http.StatusOK, resp)
}

func (rt *Router) handleDeleteSession(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	sessionID, err := parsePositiveID(r.PathValue("session_id"), "session_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Reason string `json:"reason"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
	}
	closed, err := rt.deps.Sessions.CloseSession(r.Context(), actor, sessionID, body.Reason)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"session_id": closed.ID,
		"ended_at":   nullableTime(closed.EndedAt),
		"end_reason": nullableString(closed.EndReason),
		"reason":     nullableString(strings.TrimSpace(body.Reason)),
	})
}

func (rt *Router) handleSessionWelcome(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	sessionID, err := parsePositiveID(r.PathValue("session_id"), "session_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	sheet, err := rt.deps.Sessions.GetWelcome(r.Context(), actor, sessionID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	if r.URL.Query().Get("format") == "text" && strings.Contains(r.Header.Get("Accept"), "text/plain") {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(sheet.Text))
		return
	}

	WriteJSON(w, http.StatusOK, map[string]any{
		"session_id": sheet.Session.ID,
		"code":       sheet.Session.Code,
		"handle":     sheet.Session.Handle(),
		"machine":    sheet.Session.MachineName,
		"repo":       sheet.Session.Repo,
		"role":       sheet.Session.Role,
		"text":       sheet.Text,
		"welcome":    sheet.Text,
	})
}

func isHTTPSRequest(r *http.Request) bool {
	return r != nil && (r.TLS != nil || strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https"))
}

func setInterfaceCookie(w http.ResponseWriter, r *http.Request, token string, expires time.Time) {
	if isHTTPSRequest(r) {
		http.SetCookie(w, &http.Cookie{
			Name:     "__Host-agora_interface",
			Value:    token,
			Path:     "/",
			Expires:  expires,
			HttpOnly: true,
			Secure:   true,
			SameSite: http.SameSiteLaxMode,
		})
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     "agora_interface",
		Value:    token,
		Path:     "/",
		Expires:  expires,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
}

func parsePositiveID(raw, field string) (int64, error) {
	id, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil || id <= 0 {
		return 0, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Identifier must be a positive integer.",
			"Provide a valid positive integer identifier.",
			apiv3.FieldProblem{Name: field, Problem: "must be a positive integer"},
		)
	}
	return id, nil
}

func enrollmentToJSON(e domain.Enrollment, now time.Time) map[string]any {
	expiresIn := int(e.ExpiresAt.Sub(now).Seconds())
	if expiresIn < 0 {
		expiresIn = 0
	}
	return map[string]any{
		"user_code":     e.UserCode,
		"machine":       e.MachineName,
		"account":       e.Account,
		"kind":          e.Kind,
		"state":         e.State,
		"requested_ip":  nullableString(e.RequestedIP),
		"requested_at":  e.RequestedAt.UTC().Format(time.RFC3339Nano),
		"expires_at":    e.ExpiresAt.UTC().Format(time.RFC3339Nano),
		"expires_in_s":  expiresIn,
		"polls_count":   e.PollsCount,
		"decided_by":    e.DecidedBy,
		"decision_note": e.DecisionNote,
	}
}

func machineToJSON(m domain.Machine) map[string]any {
	return map[string]any{
		"id":              m.ID,
		"machine":         m.Name,
		"name":            m.Name,
		"kind":            m.Kind,
		"is_operator":     m.IsOperator,
		"is_interface":    m.IsInterface,
		"active_sessions": m.ActiveSession,
		"created_at":      m.CreatedAt.UTC().Format(time.RFC3339Nano),
		"retired":         m.RetiredAt != nil,
	}
}

func sessionToJSON(s domain.SessionDetail) map[string]any {
	return map[string]any{
		"id":             s.ID,
		"session_id":     s.ID,
		"code":           s.Code,
		"handle":         s.Handle(),
		"name":           s.AgentName,
		"agent_type":     s.AgentType,
		"adapter":        s.Adapter,
		"session_key":    nullableString(s.SessionKey),
		"pid":            s.PID,
		"machine":        s.MachineName,
		"repo":           s.Repo,
		"role":           s.Role,
		"wake_mode":      s.WakeMode,
		"relaunch_state": s.RelaunchState,
		"started_at":     s.StartedAt.UTC().Format(time.RFC3339Nano),
		"last_seen_at":   s.LastSeenAt.UTC().Format(time.RFC3339Nano),
	}
}

func sessionsToJSON(list []domain.SessionDetail) []map[string]any {
	out := make([]map[string]any, 0, len(list))
	for _, s := range list {
		out = append(out, sessionToJSON(s))
	}
	return out
}
