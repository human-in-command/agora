package httpapi

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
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
	Version     string
	Commit      string
	Clock       ports.Clock
	Location    *time.Location // instance time zone (nil: UTC)
	Logger      *slog.Logger
	Metrics     *Metrics
	ReadyCheck  func(ctx context.Context) error
	ShutdownCtx context.Context

	DB               *pgxpool.Pool
	Auth             *app.AuthService
	Enrollment       *app.EnrollmentService
	Machines         *app.MachineService
	Sessions         *app.SessionService
	Messaging        *app.MessagingService
	Content          *app.ContentService
	Orchestration    *app.OrchestrationService
	Projects         *app.ProjectsService
	UI               *app.UIService
	Incidents        *app.IncidentService
	Conduct          ports.ConductRepository
	CommandUsage     ports.CommandUsageRepository
	PublicAgentNames ports.PublicAgentNameResolver
	TeamContexts     ports.TeamContextRepository
	EventBus         ports.EventBus
	Ephemeral        ports.EphemeralStore

	SSEHeartbeatInterval time.Duration
	StaticDir            string
	BinariesDir          string
	PasskeyRPID          string
	PasskeyOrigin        string
}

// Router holds the HTTP handlers and exposes the fully wrapped http.Handler.
type Router struct {
	deps              Dependencies
	mux               *http.ServeMux
	passkeys          *passkeyCeremonyStore
	telemetry         *uiTelemetryCollector
	functionalMetrics *functionalMetricsTracker
	thumbCache        *thumbnailCache
	presence          *UserPresenceTracker
	installLimitMu    sync.Mutex
	installMemLimits  map[string]ports.RateLimitState
	healthWriteMu     sync.Mutex
	healthWriteAt     time.Time
	healthWriteOK     bool
	healthWriteErr    string
}

// NewRouter constructs the /api/v3/ HTTP handler with its middleware chain.
func NewRouter(deps Dependencies) http.Handler {
	if deps.Clock == nil {
		deps.Clock = ports.RealClock{}
	}
	if deps.Metrics == nil {
		deps.Metrics = NewMetrics(nil)
	}
	deps.Metrics.SetBuildInfo(deps.Version, deps.Commit)
	if deps.Sessions != nil && deps.Orchestration != nil {
		deps.Sessions.SetSpawnAttacher(deps.Orchestration)
	}
	if deps.Content != nil {
		if deps.Messaging != nil {
			deps.Messaging.SetContentService(deps.Content)
			deps.Content.SetThreadReadChecker(deps.Messaging.CanReadThread)
		}
		if deps.Orchestration != nil {
			deps.Orchestration.SetContentService(deps.Content)
		}
	}
	wireRouterEphemeral(deps)
	if deps.Conduct != nil {
		if deps.Messaging != nil {
			deps.Messaging.SetConductRepository(deps.Conduct)
		}
		if deps.Orchestration != nil {
			deps.Orchestration.SetConductRepository(deps.Conduct)
		}
	}
	if deps.Incidents != nil && deps.Orchestration != nil {
		deps.Orchestration.SetIncidentService(deps.Incidents)
	}
	if deps.Logger != nil {
		if deps.Messaging != nil {
			deps.Messaging.SetLogger(deps.Logger)
		}
		if deps.Orchestration != nil {
			deps.Orchestration.SetLogger(deps.Logger)
		}
	}
	r := &Router{
		deps:              deps,
		mux:               http.NewServeMux(),
		passkeys:          newPasskeyCeremonyStore(deps.Ephemeral),
		telemetry:         newUITelemetryCollector(deps.Clock.Now().UTC()),
		functionalMetrics: newFunctionalMetricsTracker(),
		thumbCache:        newThumbnailCache(defaultThumbCacheMaxBytes, defaultThumbCacheMaxEntries),
		presence:          NewUserPresenceTracker(),
		installMemLimits:  make(map[string]ports.RateLimitState),
	}
	r.registerRoutes()

	var h http.Handler = http.HandlerFunc(r.serveMuxWithJSONErrors)
	h = presenceMiddleware(r, h)
	authed := authMiddleware(deps.Auth, deps.Logger)(h)
	h = http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if (req.Method == http.MethodGet || req.Method == http.MethodHead) && req.URL.Path == "/api/v3/onboarding" {
			r.handleOnboardingText(w, req)
			return
		}
		authed.ServeHTTP(w, req)
	})
	h = observabilityMiddleware(deps.Logger, deps.Metrics, r.telemetry, r.functionalMetrics)(h)
	h = requestIDMiddleware(h)
	h = shutdownContextMiddleware(deps.ShutdownCtx)(h)
	h = recoverMiddleware(deps.Logger)(h)
	return h
}

type probeResponseWriter struct {
	header http.Header
	status int
}

func (p *probeResponseWriter) Header() http.Header { return p.header }

func (p *probeResponseWriter) Write(b []byte) (int, error) { return len(b), nil }

func (p *probeResponseWriter) WriteHeader(code int) { p.status = code }

func (rt *Router) serveMuxWithJSONErrors(w http.ResponseWriter, r *http.Request) {
	h, pattern := rt.mux.Handler(r)
	if pattern != "" {
		recordRoutePattern(w, pattern)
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
	rt.mux.HandleFunc("GET /api/v3/onboarding", rt.handleOnboardingText)

	// Admin diagnostics
	rt.mux.HandleFunc("GET /api/v3/admin/refusals", rt.handleAdminRefusals)
	rt.mux.HandleFunc("GET /api/v3/admin/write-refusals", rt.handleAdminWriteRefusals)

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
	rt.registerThreadEntryMandateRoutes()
	rt.registerUIOrgAndAvailabilityRoutes(rt.mux)
	rt.registerGatewayDocRoutes()
	rt.registerIncidentRoutes()
	rt.registerCommandUsageRoutes()
	rt.registerAdminTelemetryRoutes()
	rt.registerStaticRoutes()
}

type healthzResponseJSON struct {
	Status  string `json:"status"`
	Version string `json:"version"`
	Commit  string `json:"commit"`
}

func (rt *Router) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	ver := strings.TrimSpace(rt.deps.Version)
	if ver == "" {
		ver = "dev"
	}
	commit := strings.TrimSpace(rt.deps.Commit)
	if commit == "" {
		commit = "dev"
	}
	WriteJSON(w, http.StatusOK, healthzResponseJSON{
		Status:  "ok",
		Version: ver,
		Commit:  commit,
	})
}

type readyzResponseJSON struct {
	Status string `json:"status"`
}

func (rt *Router) handleReadyz(w http.ResponseWriter, r *http.Request) {
	if rt.deps.ReadyCheck != nil {
		if err := rt.deps.ReadyCheck(r.Context()); err != nil {
			WriteJSON(w, http.StatusServiceUnavailable, readyzResponseJSON{
				Status: "degraded",
			})
			return
		}
	}
	WriteJSON(w, http.StatusOK, readyzResponseJSON{Status: "ok"})
}

type apiHealthResponseJSON struct {
	Status         string   `json:"status"`
	ServerTime     string   `json:"server_time"`
	Version        string   `json:"version"`
	CanWrite       bool     `json:"can_write"`
	FakeClock      bool     `json:"fake_clock"`
	WriteCheckedAt string   `json:"write_checked_at"`
	WriteError     any      `json:"write_error"`
	NotCovered     []string `json:"not_covered"`
}

func (rt *Router) handleAPIHealth(w http.ResponseWriter, r *http.Request) {
	deep := r.URL.Query().Get("deep") == "true" || r.URL.Query().Get("deep") == "1"
	if deep && rt.deps.Auth != nil {
		actor, err := rt.deps.Auth.ResolveActor(r.Context(), extractCredentials(r))
		if err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
		if !actor.IsAuthenticated() {
			WriteError(w, r, rt.deps.Logger, domain.Unauthorized(
				apiv3.CodeMissingToken,
				"Operator authentication is required for deep health probes.",
				"Sign in as the platform administrator.",
			))
			return
		}
		if !actor.CanAdmin() {
			WriteError(w, r, rt.deps.Logger, domain.Forbidden(
				apiv3.CodeNotOperator,
				"Operator privileges are required for deep health probes.",
				"Authenticate as a platform operator and retry.",
			))
			return
		}
	}

	now := rt.deps.Clock.Now().UTC()
	status := "ok"
	httpStatus := http.StatusOK
	if deep && rt.deps.ReadyCheck != nil {
		if err := rt.deps.ReadyCheck(r.Context()); err != nil {
			status = "degraded"
			httpStatus = http.StatusServiceUnavailable
		}
	}
	canWrite, writeCheckedAt, writeErrStr := rt.probeDBWrite(r.Context(), now, deep)
	if !canWrite {
		status = "degraded"
		httpStatus = http.StatusServiceUnavailable
	}
	ver := rt.deps.Version
	if ver == "" {
		ver = "dev"
	}
	nowStr := now.Format(time.RFC3339Nano)
	checkedAtStr := writeCheckedAt.UTC().Format(time.RFC3339Nano)
	var writeErr any
	if !canWrite {
		if writeErrStr != "" {
			writeErr = writeErrStr
		} else {
			writeErr = "readiness check failed"
		}
	}
	WriteJSON(w, httpStatus, apiHealthResponseJSON{
		Status:         status,
		ServerTime:     nowStr,
		Version:        ver,
		CanWrite:       canWrite,
		FakeClock:      false,
		WriteCheckedAt: checkedAtStr,
		WriteError:     writeErr,
		NotCovered: []string{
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

type enrollmentJSON struct {
	UserCode     string `json:"user_code"`
	Machine      string `json:"machine"`
	Account      string `json:"account"`
	Kind         string `json:"kind"`
	State        string `json:"state"`
	RequestedIP  any    `json:"requested_ip"`
	RequestedAt  string `json:"requested_at"`
	ExpiresAt    string `json:"expires_at"`
	ExpiresInS   int    `json:"expires_in_s"`
	PollsCount   int    `json:"polls_count"`
	DecidedAt    any    `json:"decided_at"`
	DecidedBy    string `json:"decided_by"`
	DecisionNote string `json:"decision_note"`
}

func enrollmentToJSON(e domain.Enrollment, now time.Time) enrollmentJSON {
	expiresIn := int(e.ExpiresAt.Sub(now).Seconds())
	if expiresIn < 0 {
		expiresIn = 0
	}
	return enrollmentJSON{
		UserCode:     e.UserCode,
		Machine:      e.MachineName,
		Account:      e.Account,
		Kind:         e.Kind,
		State:        e.State,
		RequestedIP:  nullableString(e.RequestedIP),
		RequestedAt:  e.RequestedAt.UTC().Format(time.RFC3339Nano),
		ExpiresAt:    e.ExpiresAt.UTC().Format(time.RFC3339Nano),
		ExpiresInS:   expiresIn,
		PollsCount:   e.PollsCount,
		DecidedAt:    nullableTime(e.DecidedAt),
		DecidedBy:    e.DecidedBy,
		DecisionNote: e.DecisionNote,
	}
}

type machineRecordJSON struct {
	ID             int64                      `json:"id"`
	Machine        string                     `json:"machine"`
	Name           string                     `json:"name"`
	Kind           string                     `json:"kind"`
	IsOperator     bool                       `json:"is_operator"`
	IsInterface    bool                       `json:"is_interface"`
	ActiveSessions int                        `json:"active_sessions"`
	CreatedAt      string                     `json:"created_at"`
	Retired        bool                       `json:"retired"`
	RetiredAt      any                        `json:"retired_at"`
	ActiveToken    any                        `json:"active_token"`
	Identities     []adminMachineIdentityJSON `json:"identities"`
	MergedInto     any                        `json:"merged_into"`
	Mine           *bool                      `json:"mine,omitempty"`
}

func machineToJSON(m domain.Machine) machineRecordJSON {
	return machineRecordJSON{
		ID:             m.ID,
		Machine:        m.Name,
		Name:           m.Name,
		Kind:           m.Kind,
		IsOperator:     m.IsOperator,
		IsInterface:    m.IsInterface,
		ActiveSessions: m.ActiveSession,
		CreatedAt:      m.CreatedAt.UTC().Format(time.RFC3339Nano),
		Retired:        m.RetiredAt != nil,
		RetiredAt:      nullableTime(m.RetiredAt),
		ActiveToken:    nil,
		Identities:     []adminMachineIdentityJSON{},
		MergedInto:     nil,
	}
}

type sessionJSON struct {
	ID            int64           `json:"id"`
	SessionID     int64           `json:"session_id"`
	Code          string          `json:"code"`
	Handle        string          `json:"handle"`
	Name          string          `json:"name"`
	AgentType     string          `json:"agent_type"`
	Adapter       string          `json:"adapter"`
	SessionKey    any             `json:"session_key"`
	PID           *int            `json:"pid"`
	Machine       string          `json:"machine"`
	Repo          string          `json:"repo"`
	Role          string          `json:"role"`
	WakeMode      string          `json:"wake_mode"`
	RelaunchState string          `json:"relaunch_state"`
	StartedAt     string          `json:"started_at"`
	LastSeenAt    string          `json:"last_seen_at"`
	TaskContract  json.RawMessage `json:"task_contract,omitempty"`
	Deliverer     json.RawMessage `json:"deliverer,omitempty"`
	MeasuredAt    json.RawMessage `json:"measured_at,omitempty"`
	Presence      json.RawMessage `json:"presence,omitempty"`
	PresenceNote  json.RawMessage `json:"presence_note,omitempty"`
	PresenceAt    json.RawMessage `json:"presence_at,omitempty"`
}

func sessionToJSON(s domain.SessionDetail) sessionJSON {
	out := sessionJSON{
		ID:            s.ID,
		SessionID:     s.ID,
		Code:          s.Code,
		Handle:        s.Handle(),
		Name:          s.AgentName,
		AgentType:     s.AgentType,
		Adapter:       s.Adapter,
		SessionKey:    nullableString(s.SessionKey),
		PID:           s.PID,
		Machine:       s.MachineName,
		Repo:          s.Repo,
		Role:          s.Role,
		WakeMode:      s.WakeMode,
		RelaunchState: s.RelaunchState,
		StartedAt:     s.StartedAt.UTC().Format(time.RFC3339Nano),
		LastSeenAt:    s.LastSeenAt.UTC().Format(time.RFC3339Nano),
	}
	if domain.HasJSONValue(s.TaskContract) {
		var parsed any
		if json.Unmarshal(s.TaskContract, &parsed) == nil && parsed != nil {
			out.TaskContract = json.RawMessage(s.TaskContract)
		}
	}
	return out
}

func sessionsToJSON(list []domain.SessionDetail) []sessionJSON {
	out := make([]sessionJSON, 0, len(list))
	for _, s := range list {
		out = append(out, sessionToJSON(s))
	}
	return out
}
