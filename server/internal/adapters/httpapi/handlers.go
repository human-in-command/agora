package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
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
	Version     string
	Commit      string
	Clock       ports.Clock
	Logger      *slog.Logger
	Metrics     *Metrics
	ReadyCheck  func(ctx context.Context) error
	ShutdownCtx context.Context

	DB            *pgxpool.Pool
	Auth          *app.AuthService
	Enrollment    *app.EnrollmentService
	Machines      *app.MachineService
	Sessions      *app.SessionService
	Messaging     *app.MessagingService
	Content       *app.ContentService
	Orchestration *app.OrchestrationService
	Projects      *app.ProjectsService
	UI               *app.UIService
	Incidents        *app.IncidentService
	Conduct          ports.ConductRepository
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
	deps             Dependencies
	mux              *http.ServeMux
	passkeys         *passkeyCeremonyStore
	telemetry         *uiTelemetryCollector
	functionalMetrics *functionalMetricsTracker
	thumbCache        *thumbnailCache
	presence         *UserPresenceTracker
	installLimitMu   sync.Mutex
	installMemLimits map[string]ports.RateLimitState
	healthWriteMu    sync.Mutex
	healthWriteAt    time.Time
	healthWriteOK    bool
	healthWriteErr   string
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
	if deps.Auth != nil && deps.Ephemeral != nil {
		deps.Auth.SetEphemeralStore(deps.Ephemeral)
	}
	if deps.Conduct != nil {
		if deps.Messaging != nil {
			deps.Messaging.SetConductRepository(deps.Conduct)
		}
		if deps.Orchestration != nil {
			deps.Orchestration.SetConductRepository(deps.Conduct)
		}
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
		deps:             deps,
		mux:              http.NewServeMux(),
		passkeys:         newPasskeyCeremonyStore(deps.Ephemeral),
		telemetry:         newUITelemetryCollector(deps.Clock.Now().UTC()),
		functionalMetrics: newFunctionalMetricsTracker(),
		thumbCache:        newThumbnailCache(defaultThumbCacheMaxBytes, defaultThumbCacheMaxEntries),
		presence:         NewUserPresenceTracker(),
		installMemLimits: make(map[string]ports.RateLimitState),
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

func (p *probeResponseWriter) Header() http.Header         { return p.header }
func (p *probeResponseWriter) Write(b []byte) (int, error) { return len(b), nil }
func (p *probeResponseWriter) WriteHeader(code int)        { p.status = code }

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
	rt.registerCLIParityO5Routes()
	rt.registerUIParityO6Routes(rt.mux)
	rt.registerGatewayDocRoutes()
	rt.registerIncidentRoutes()
	rt.registerAdminTelemetryRoutes()
	rt.registerStaticRoutes()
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
	WriteJSON(w, http.StatusOK, map[string]string{
		"status":  "ok",
		"version": ver,
		"commit":  commit,
	})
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

const (
	healthWriteProbeTTL      = 60 * time.Second
	setupIPRateLimitMax      = 20
	setupIPRateLimitWindow   = time.Minute
	enrollTokenIPRateLimit   = 60
	enrollTokenIPRateWindow  = time.Minute
)

func (rt *Router) probeDBWrite(ctx context.Context, now time.Time, force bool) (ok bool, checkedAt time.Time, errMsg string) {
	if rt.deps.DB == nil {
		if rt.deps.ReadyCheck != nil {
			if err := rt.deps.ReadyCheck(ctx); err != nil {
				return false, now, err.Error()
			}
		}
		return true, now, ""
	}

	rt.healthWriteMu.Lock()
	defer rt.healthWriteMu.Unlock()

	if !force && rt.healthWriteOK && !rt.healthWriteAt.IsZero() &&
		!now.Before(rt.healthWriteAt) && now.Sub(rt.healthWriteAt) < healthWriteProbeTTL {
		return true, rt.healthWriteAt, ""
	}

	tx, err := rt.deps.DB.Begin(ctx)
	if err != nil {
		rt.healthWriteOK = false
		rt.healthWriteAt = now
		rt.healthWriteErr = err.Error()
		return false, now, err.Error()
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `
		INSERT INTO auth_refusals (reason, subject, source_ip, first_at, last_at)
		VALUES ('probe', 'agora-selftest', '-', $1, $1)
		ON CONFLICT (reason, subject, source_ip) DO UPDATE SET last_at = EXCLUDED.last_at
	`, now); err != nil {
		rt.healthWriteOK = false
		rt.healthWriteAt = now
		rt.healthWriteErr = err.Error()
		return false, now, err.Error()
	}
	if _, err := tx.Exec(ctx, `
		DELETE FROM auth_refusals WHERE reason = 'probe' AND subject = 'agora-selftest' AND source_ip = '-'
	`); err != nil {
		rt.healthWriteOK = false
		rt.healthWriteAt = now
		rt.healthWriteErr = err.Error()
		return false, now, err.Error()
	}
	if err := tx.Commit(ctx); err != nil {
		rt.healthWriteOK = false
		rt.healthWriteAt = now
		rt.healthWriteErr = err.Error()
		return false, now, err.Error()
	}

	rt.healthWriteOK = true
	rt.healthWriteAt = now
	rt.healthWriteErr = ""
	return true, now, ""
}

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
				"Provide an operator token or platform admin session cookie.",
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
	WriteJSON(w, httpStatus, map[string]any{
		"status":           status,
		"server_time":      nowStr,
		"version":          ver,
		"can_write":        canWrite,
		"fake_clock":       false,
		"write_checked_at": checkedAtStr,
		"write_error":      writeErr,
		"not_covered": []string{
			"transport: server socket, port, firewall (the probe answers from inside the process)",
			"business routes (sessions, threads, messages, authentication)",
			"external connectors and remote machines",
			"long-running background workers",
		},
	})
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
	text := fmt.Sprintf(`Agora — getting started on a machine (%s)

Agora is the messaging system for users' agents. On each machine, a single
executable, agora, lives in ~/.agora/: the host service (declares sessions,
delivers messages, measures usage, launches sessions), tool integration,
agent commands (agora help), installation, updates, and uninstallation.

Install a machine:
  1. In the Agora UI, Machines view: "Install this machine".
     You get a single-use code (10 min) and a command line to paste.
  2. On the machine, paste the command for your system:
       Linux, macOS : curl -fsS %s/api/v3/installer | sh -s -- <code>
       Windows      : & ([scriptblock]::Create((irm %s/api/v3/installer?os=windows))) <code>
     The bootstrap script downloads the host binary into ~/.agora/bin/,
     verifies its sha256, then runs agora install.
  3. agora install detects tools, folders, repositories, accounts, and
     environments, then enrolls the machine and starts the host service.

Without an installation code: run the same command without <code>; agora install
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

func (rt *Router) handleAdminRefusals(w http.ResponseWriter, r *http.Request) {
	actor, ok := ActorFromContext(r.Context())
	if !ok || !actor.CanAdmin() {
		WriteError(w, r, rt.deps.Logger, domain.Forbidden(
			apiv3.CodeNotOperator,
			"Platform administrator privileges are required to inspect refusals.",
			"Authenticate as a platform administrator and retry.",
		))
		return
	}
	limit := queryInt(r, "limit", 50)
	if limit < 1 {
		limit = 1
	}
	if limit > 200 {
		limit = 200
	}
	offset := 0
	if rawAfter := strings.TrimSpace(r.URL.Query().Get("after")); rawAfter != "" {
		if parsed, err := strconv.Atoi(rawAfter); err == nil && parsed > 0 {
			offset = parsed
		}
	}

	items := make([]map[string]any, 0)
	var total int64
	if rt.deps.DB != nil {
		if err := rt.deps.DB.QueryRow(r.Context(), `SELECT COUNT(*) FROM auth_refusals`).Scan(&total); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("count auth refusals: %w", err))
			return
		}
		rows, err := rt.deps.DB.Query(r.Context(), `
			SELECT reason, subject, source_ip, first_at, last_at, count
			FROM auth_refusals
			ORDER BY last_at DESC
			LIMIT $1 OFFSET $2
		`, limit, offset)
		if err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("query auth refusals: %w", err))
			return
		}
		defer rows.Close()
		for rows.Next() {
			var (
				reason, subject, sourceIP string
				firstAt, lastAt           time.Time
				count                     int
			)
			if err := rows.Scan(&reason, &subject, &sourceIP, &firstAt, &lastAt, &count); err != nil {
				WriteError(w, r, rt.deps.Logger, fmt.Errorf("scan auth refusal: %w", err))
				return
			}
			items = append(items, map[string]any{
				"reason":    reason,
				"subject":   subject,
				"source_ip": sourceIP,
				"first_at":  firstAt.UTC().Format(time.RFC3339Nano),
				"last_at":   lastAt.UTC().Format(time.RFC3339Nano),
				"count":     count,
			})
		}
		if err := rows.Err(); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("iterate auth refusals: %w", err))
			return
		}
	}

	hasMore := int64(offset+len(items)) < total
	var nextCursor any
	if hasMore {
		nextCursor = strconv.Itoa(offset + len(items))
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"items":       items,
		"total":       total,
		"has_more":    hasMore,
		"next_cursor": nextCursor,
	})
}

func (rt *Router) handleAdminWriteRefusals(w http.ResponseWriter, r *http.Request) {
	actor, ok := ActorFromContext(r.Context())
	if !ok || !actor.CanAdmin() {
		WriteError(w, r, rt.deps.Logger, domain.Forbidden(
			apiv3.CodeNotOperator,
			"Platform administrator privileges are required to inspect write refusals.",
			"Authenticate as a platform administrator and retry.",
		))
		return
	}
	limit := queryInt(r, "limit", 50)
	if limit < 1 {
		limit = 1
	}
	if limit > 200 {
		limit = 200
	}
	offset := 0
	if rawAfter := strings.TrimSpace(r.URL.Query().Get("after")); rawAfter != "" {
		if parsed, err := strconv.Atoi(rawAfter); err == nil && parsed > 0 {
			offset = parsed
		}
	}
	codeFilter := strings.TrimSpace(r.URL.Query().Get("code"))
	if len(codeFilter) > 60 {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"code filter must be at most 60 characters.",
			"Provide a valid refusal code.",
		))
		return
	}
	var sinceTime *time.Time
	if rawSince := strings.TrimSpace(r.URL.Query().Get("since")); rawSince != "" {
		parsed, err := time.Parse(time.RFC3339Nano, rawSince)
		if err != nil {
			parsed, err = time.Parse(time.RFC3339, rawSince)
		}
		if err != nil {
			WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
				apiv3.CodeInvalidField,
				fmt.Sprintf("since: unreadable timestamp (%q).", rawSince),
				"Provide an ISO 8601 timestamp, e.g. 2026-10-01T00:00:00Z.",
			))
			return
		}
		utc := parsed.UTC()
		sinceTime = &utc
	}

	items := make([]map[string]any, 0)
	var total int64
	if rt.deps.DB != nil {
		where := []string{"1=1"}
		args := make([]any, 0, 4)
		if codeFilter != "" {
			args = append(args, codeFilter)
			where = append(where, fmt.Sprintf("code = $%d", len(args)))
		}
		if sinceTime != nil {
			args = append(args, *sinceTime)
			where = append(where, fmt.Sprintf("at >= $%d", len(args)))
		}
		whereClause := strings.Join(where, " AND ")

		if err := rt.deps.DB.QueryRow(r.Context(), `SELECT COUNT(*) FROM write_refusals WHERE `+whereClause, args...).Scan(&total); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("count write refusals: %w", err))
			return
		}
		queryArgs := append(append([]any{}, args...), limit, offset)
		rows, err := rt.deps.DB.Query(r.Context(), fmt.Sprintf(`
			SELECT id, at, session_id, agent_id, thread_id, operation, status, code, user_agent
			FROM write_refusals
			WHERE %s
			ORDER BY at DESC, id DESC
			LIMIT $%d OFFSET $%d
		`, whereClause, len(args)+1, len(args)+2), queryArgs...)
		if err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("query write refusals: %w", err))
			return
		}
		defer rows.Close()
		for rows.Next() {
			var (
				id        int64
				at        time.Time
				sessionID *int64
				agentID   *int64
				threadID  *int64
				operation string
				status    int
				code      string
				userAgent *string
			)
			if err := rows.Scan(&id, &at, &sessionID, &agentID, &threadID, &operation, &status, &code, &userAgent); err != nil {
				WriteError(w, r, rt.deps.Logger, fmt.Errorf("scan write refusal: %w", err))
				return
			}
			items = append(items, map[string]any{
				"id":         id,
				"at":         at.UTC().Format(time.RFC3339Nano),
				"session_id": sessionID,
				"agent_id":   agentID,
				"thread_id":  threadID,
				"operation":  operation,
				"status":     status,
				"code":       code,
				"user_agent": userAgent,
			})
		}
		if err := rows.Err(); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("iterate write refusals: %w", err))
			return
		}
	}

	hasMore := int64(offset+len(items)) < total
	var nextCursor any
	if hasMore {
		nextCursor = strconv.Itoa(offset + len(items))
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"items":       items,
		"total":       total,
		"has_more":    hasMore,
		"next_cursor": nextCursor,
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
	// kind narrows the rows: "machine" leaves out the internal entries (the web
	// interface, the guest gateway), which no connector runs on.
	kind := r.URL.Query().Get("kind")
	if kind != "" && kind != "machine" && kind != "application" {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Machine kind must be 'machine' or 'application'.",
			"Use kind=machine or kind=application, or leave it out.",
			apiv3.FieldProblem{Name: "kind", Problem: "must be machine or application"},
		))
		return
	}
	list, err := rt.deps.Machines.ListAdminMachines(r.Context(), actor, includeRetired)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	machineIDs := make([]int64, 0, len(list))
	for _, m := range list {
		machineIDs = append(machineIDs, m.ID)
	}

	activeTokens := make(map[int64]map[string]any)
	mergedInto := make(map[int64]string)
	identitiesByMachine := make(map[int64][]map[string]any)

	if rt.deps.DB != nil && len(machineIDs) > 0 {
		if rows, qErr := rt.deps.DB.Query(r.Context(), `
			SELECT machine_id, issued_at, issued_via, last_used_at, uses_count, last_ip
			FROM machine_tokens
			WHERE machine_id = ANY($1::bigint[]) AND revoked_at IS NULL
		`, machineIDs); qErr == nil {
			for rows.Next() {
				var machID, usesCount int64
				var issuedAt time.Time
				var issuedVia string
				var lastUsedAt *time.Time
				var lastIP *string
				if rows.Scan(&machID, &issuedAt, &issuedVia, &lastUsedAt, &usesCount, &lastIP) == nil {
					activeTokens[machID] = map[string]any{
						"issued_at":    issuedAt.UTC().Format(time.RFC3339Nano),
						"issued_via":   issuedVia,
						"last_used_at": nullableTime(lastUsedAt),
						"uses_count":   usesCount,
						"last_ip":      lastIP,
					}
				}
			}
			rows.Close()
		}

		if rows, qErr := rt.deps.DB.Query(r.Context(), `
			SELECT m.id, target.name
			FROM machines m
			JOIN machines target ON target.id = m.merged_into_machine_id
			WHERE m.id = ANY($1::bigint[])
		`, machineIDs); qErr == nil {
			for rows.Next() {
				var machID int64
				var targetName string
				if rows.Scan(&machID, &targetName) == nil {
					mergedInto[machID] = targetName
				}
			}
			rows.Close()
		}

		pulseCutoff := rt.deps.Clock.Now().UTC().Add(-90 * time.Second)
		if rows, qErr := rt.deps.DB.Query(r.Context(), `
			SELECT a.machine_id, a.name, a.agent_type, COALESCE(NULLIF(a.repo, ''), 'aucun'),
			       COUNT(s.id) FILTER (WHERE s.ended_at IS NULL) AS sessions_open,
			       COUNT(s.id) FILTER (WHERE s.ended_at IS NULL AND s.last_seen_at >= $2) AS sessions_listening,
			       MAX(s.last_seen_at) AS last_seen_at
			FROM agents a
			LEFT JOIN sessions s ON s.agent_id = a.id
			WHERE a.machine_id = ANY($1::bigint[])
			  AND a.agent_type NOT IN ('human', 'humain')
			GROUP BY a.id, a.machine_id, a.name, a.agent_type, a.repo
			ORDER BY a.machine_id ASC, a.repo ASC, a.name ASC
		`, machineIDs, pulseCutoff); qErr == nil {
			for rows.Next() {
				var machID int64
				var name, agentType, repo string
				var sessOpen, sessListening int
				var lastSeen *time.Time
				if rows.Scan(&machID, &name, &agentType, &repo, &sessOpen, &sessListening, &lastSeen) == nil {
					identitiesByMachine[machID] = append(identitiesByMachine[machID], map[string]any{
						"name":               name,
						"agent_type":         agentType,
						"repo":               repo,
						"sessions_open":      sessOpen,
						"sessions_listening": sessListening,
						"last_seen_at":       nullableTime(lastSeen),
					})
				}
			}
			rows.Close()
		}
	}

	var operatorObj any
	items := make([]map[string]any, 0, len(list))
	for _, m := range list {
		var tok any
		if t, ok := activeTokens[m.ID]; ok {
			tok = t
		}
		if m.IsOperator {
			if operatorObj == nil {
				operatorObj = map[string]any{
					"name":         m.Name,
					"token_file":   "~/.config/agora/operateur.token",
					"lan_only":     true,
					"allows":       "Approves enrollments and reads, without a session, what its owner reads. No agent carries it. Accepted only from the local network.",
					"active_token": tok,
				}
			}
			continue
		}
		if kind != "" && m.Kind != kind {
			continue
		}
		obj := machineToJSON(m)
		obj["active_token"] = tok
		// `mine`: the caller owns the machine.
		obj["mine"] = m.OwnerUserID == actor.UserID
		if idents := identitiesByMachine[m.ID]; idents != nil {
			obj["identities"] = idents
		}
		if target, ok := mergedInto[m.ID]; ok && target != "" {
			obj["merged_into"] = target
		}
		items = append(items, obj)
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"items":       items,
		"machines":    items,
		"operator":    operatorObj,
		"total":       len(items),
		"has_more":    false,
		"next_cursor": nil,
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
		PushPaused     *bool  `json:"push_paused"`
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
		PushPaused: body.PushPaused,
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
	resp := map[string]any{
		"session_id":       res.Session.ID,
		"code":             res.Session.Code,
		"outcome":          res.Outcome,
		"adapter":          res.Session.Adapter,
		"wake_mode":        res.Session.WakeMode,
		"role":             res.Session.Role,
		"push_paused":      res.PushPausedAt != nil,
		"push_paused_at":   nullableTime(res.PushPausedAt),
		"relaunch_state":   res.Session.RelaunchState,
		"relaunch_of":      res.RelaunchOf,
		"relaunch_of_code": nullableString(res.RelaunchOfCode),
		"repository_id":    res.RepositoryID,
		"identity": map[string]any{
			"handle":     res.Session.Handle(),
			"name":       res.Session.AgentName,
			"machine":    res.Session.MachineName,
			"agent_type": res.Session.AgentType,
			"repo":       res.Session.Repo,
		},
	}
	if len(res.Ignored) > 0 {
		resp["ignored"] = res.Ignored
	}
	WriteJSON(w, http.StatusOK, resp)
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
		rt.publishSessionTeamUIEventAsync(r.Context(), []int64{updated.ID}, "session.presence")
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

func parsePositiveInt(raw, field string) (int, error) {
	id, err := strconv.Atoi(strings.TrimSpace(raw))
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
		"decided_at":    nullableTime(e.DecidedAt),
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
		"retired_at":      nullableTime(m.RetiredAt),
		"active_token":    nil,
		"identities":      []map[string]any{},
		"merged_into":     nil,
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
