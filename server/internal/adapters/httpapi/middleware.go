package httpapi

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

type requestIDKey struct{}
type actorContextKey struct{}
type shutdownCtxKey struct{}

// WithShutdownContext attaches a server-lifecycle context to ctx so transport
// error handlers can distinguish server shutdown from client disconnects.
func WithShutdownContext(ctx, shutdownCtx context.Context) context.Context {
	if shutdownCtx == nil {
		return ctx
	}
	return context.WithValue(ctx, shutdownCtxKey{}, shutdownCtx)
}

func isServerShuttingDown(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	sctx, _ := ctx.Value(shutdownCtxKey{}).(context.Context)
	return sctx != nil && sctx.Err() != nil
}

func shutdownContextMiddleware(shutdownCtx context.Context) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		if shutdownCtx == nil {
			return next
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			next.ServeHTTP(w, r.WithContext(WithShutdownContext(r.Context(), shutdownCtx)))
		})
	}
}

// RequestIDFromContext returns the correlation ID attached to ctx, if any.
func RequestIDFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	v, _ := ctx.Value(requestIDKey{}).(string)
	return v
}

// ActorFromContext returns the authenticated domain.Actor attached to ctx.
func ActorFromContext(ctx context.Context) (domain.Actor, bool) {
	if ctx == nil {
		return domain.Actor{}, false
	}
	a, ok := ctx.Value(actorContextKey{}).(domain.Actor)
	return a, ok
}

type responseTracker struct {
	http.ResponseWriter
	status       int
	wroteHeader  bool
	start        time.Time
	emitTiming   bool
	routePattern string
	refusalCode  string
	errBuf       bytes.Buffer
}

func (rt *responseTracker) SetRoutePattern(pattern string) {
	if rt.routePattern == "" {
		rt.routePattern = pattern
	}
}

func (rt *responseTracker) SetRefusalCode(code string) {
	if rt.refusalCode == "" {
		rt.refusalCode = code
	}
}

func (rt *responseTracker) WriteHeader(code int) {
	if rt.wroteHeader {
		return
	}
	if rt.emitTiming {
		durMs := float64(time.Since(rt.start).Microseconds()) / 1000.0
		rt.ResponseWriter.Header().Add("Server-Timing", fmt.Sprintf("total;dur=%.2f", durMs))
	}
	rt.status = code
	rt.wroteHeader = true
	rt.ResponseWriter.WriteHeader(code)
}

func (rt *responseTracker) Write(p []byte) (int, error) {
	if !rt.wroteHeader {
		rt.WriteHeader(http.StatusOK)
	}
	if rt.status >= http.StatusBadRequest && rt.refusalCode == "" && rt.errBuf.Len() < functionalMaxErrorSniffBytes {
		rem := functionalMaxErrorSniffBytes - rt.errBuf.Len()
		if len(p) > rem {
			_, _ = rt.errBuf.Write(p[:rem])
		} else {
			_, _ = rt.errBuf.Write(p)
		}
	}
	return rt.ResponseWriter.Write(p)
}

// Unwrap exposes the underlying ResponseWriter for http.NewResponseController.
func (rt *responseTracker) Unwrap() http.ResponseWriter {
	return rt.ResponseWriter
}

func recoverMiddleware(logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer func() {
				if rec := recover(); rec != nil {
					err := fmt.Errorf("panic recovered: %v", rec)
					WriteError(w, r, logger, err)
				}
			}()
			next.ServeHTTP(w, r)
		})
	}
}

func requestIDMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqID := strings.TrimSpace(r.Header.Get("X-Request-Id"))
		if reqID == "" {
			var buf [8]byte
			_, _ = rand.Read(buf[:])
			reqID = hex.EncodeToString(buf[:])
		}
		w.Header().Set("X-Request-Id", reqID)
		ctx := context.WithValue(r.Context(), requestIDKey{}, reqID)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func observabilityMiddleware(logger *slog.Logger, metrics *Metrics, telemetry *uiTelemetryCollector, functional *functionalMetricsTracker) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			tracker := &responseTracker{
				ResponseWriter: w,
				status:         http.StatusOK,
				start:          start,
				emitTiming:     true,
			}

			next.ServeHTTP(tracker, r)

			if alias := strings.TrimSpace(r.Header.Get("X-Agora-Alias")); alias != "" {
				if logger != nil {
					logger.Info("alias used", slog.String("alias", alias), slog.String("path", r.URL.Path))
				} else {
					slog.Info("alias used", "alias", alias, "path", r.URL.Path)
				}
			}

			dur := time.Since(start)
			pattern := tracker.routePattern
			if pattern == "" {
				pattern = r.Pattern
			}
			route := pattern
			if route == "" {
				route = normalizedRouteLabel(r.URL.Path)
			}
			refusalCode := tracker.refusalCode
			if refusalCode == "" && tracker.status >= http.StatusBadRequest && tracker.errBuf.Len() > 0 {
				refusalCode = extractRefusalCodeFromBody(tracker.errBuf.Bytes())
			}
			metrics.Observe(r.Method, route, r.URL.Path, tracker.status, dur)
			telemetry.RecordHTTP(r.Method, route, r.URL.Path, tracker.status, dur)
			functional.Observe(r.Method, pattern, r.URL.Path, tracker.status, refusalCode, dur)

			if logger != nil && r.URL.Path != "/healthz" && r.URL.Path != "/metrics" {
				attrs := []any{
					slog.String("request_id", RequestIDFromContext(r.Context())),
					slog.String("method", r.Method),
					slog.String("route", route),
					slog.String("path", r.URL.Path),
					slog.Int("status", tracker.status),
					slog.Float64("duration_ms", float64(dur.Microseconds())/1000.0),
				}
				if actor, ok := ActorFromContext(r.Context()); ok && actor.IsAuthenticated() {
					attrs = append(attrs, slog.String("actor_kind", string(actor.Kind)))
				}
				logger.Info("http request", attrs...)
			}
		})
	}
}

func authMiddleware(authSvc *app.AuthService, logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if isPublicRoute(r.Method, r.URL.Path) {
				next.ServeHTTP(w, r)
				return
			}
			if !strings.HasPrefix(r.URL.Path, "/api/v3/") {
				next.ServeHTTP(w, r)
				return
			}
			if authSvc == nil {
				WriteError(w, r, logger, fmt.Errorf("auth service not configured"))
				return
			}

			// Signed ?token=... attachment downloads (used by <img>, <video>, <audio>
			// tags that cannot attach X-Agora-Interface) are verified directly by the
			// attachment handler via HMAC signature and expiry, even when the browser
			// also sends the interface session cookie.
			if isSignedAttachmentDownloadRequest(r) {
				next.ServeHTTP(w, r)
				return
			}

			creds := extractCredentials(r)
			// Signed attachment download/preview/thumbnail requests carrying ?token=...
			// are used by browser subresources (<img>, <a>, <video>) that send the
			// session cookie automatically without X-Agora-Interface: 1. When no explicit
			// auth header is present, bypass cookie resolution so the handler verifies
			// the HMAC token directly instead of rejecting with 403.
			if isSignedAttachmentDownloadRequest(r) &&
				!creds.HasInterfaceHdr &&
				strings.TrimSpace(r.Header.Get("X-Agora-Token")) == "" &&
				strings.TrimSpace(r.Header.Get("X-Agora-Passerelle")) == "" {
				next.ServeHTTP(w, r)
				return
			}
			actor, err := authSvc.ResolveActor(r.Context(), creds)
			if err != nil {
				WriteError(w, r, logger, err)
				return
			}
			if !actor.IsAuthenticated() {
				WriteError(w, r, logger, domain.Unauthorized(
					apiv3.CodeMissingToken,
					"Authentication is required for this endpoint.",
					"Provide X-Agora-Token, an interface session cookie, or X-Agora-Passerelle.",
				))
				return
			}
			if actor.Kind == domain.ActorGateway && !isGatewayAllowedRoute(r.Method, r.URL.Path) {
				WriteError(w, r, logger, domain.Unauthorized(
					apiv3.CodeAccessDenied,
					"Gateway tokens are restricted to /api/v3/gateway/* routes.",
					"Use the /api/v3/gateway/thread endpoint with X-Agora-Passerelle.",
				))
				return
			}

			ctx := context.WithValue(r.Context(), actorContextKey{}, actor)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// readInterfaceCookie returns the UI session cookie value for the request.
// From a public IP, only the Secure "__Host-agora_interface" cookie is accepted;
// the non-Secure LAN cookie "agora_interface" is ignored to prevent LAN-to-Internet replay.
func readInterfaceCookie(r *http.Request) string {
	if c, err := r.Cookie("__Host-agora_interface"); err == nil && strings.TrimSpace(c.Value) != "" {
		return c.Value
	}
	if app.ClassifyOrigin(clientIP(r)) == "public" {
		return ""
	}
	if c, err := r.Cookie("agora_interface"); err == nil && strings.TrimSpace(c.Value) != "" {
		return c.Value
	}
	return ""
}

func extractCredentials(r *http.Request) app.AuthCredentials {
	machineToken := r.Header.Get("X-Agora-Token")
	sessionRef := r.Header.Get("X-Agora-Session")
	gatewayToken := r.Header.Get("X-Agora-Passerelle")
	hasInterfaceHdr := strings.TrimSpace(r.Header.Get("X-Agora-Interface")) == "1"
	// Browser EventSource cannot attach custom headers; allow cookie-only auth on
	// the read-only SSE stream endpoint.
	if !hasInterfaceHdr && r.Method == http.MethodGet && r.URL.Path == "/api/v3/ui/events" {
		hasInterfaceHdr = true
	}

	cookieVal := readInterfaceCookie(r)

	return app.NewAuthCredentials(
		machineToken,
		sessionRef,
		cookieVal,
		hasInterfaceHdr,
		gatewayToken,
		clientIP(r),
		r.UserAgent(),
	)
}

func isSignedAttachmentDownloadRequest(r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	if strings.TrimSpace(r.URL.Query().Get("token")) == "" {
		return false
	}
	p := r.URL.Path
	if strings.HasPrefix(p, "/api/v3/ui/threads/") {
		p = "/api/v3/threads/" + strings.TrimPrefix(p, "/api/v3/ui/threads/")
	}
	if !strings.HasPrefix(p, "/api/v3/threads/") {
		return false
	}
	rest := strings.TrimPrefix(p, "/api/v3/threads/")
	parts := strings.Split(rest, "/")
	// Expected: {thread_id}/attachments/{attachment_id}[/preview|/thumbnail]
	if len(parts) < 3 || len(parts) > 4 || parts[1] != "attachments" {
		return false
	}
	if len(parts) == 4 && parts[3] != "preview" && parts[3] != "thumbnail" {
		return false
	}
	return parts[0] != "" && parts[2] != ""
}

func isPublicRoute(method, path string) bool {
	switch path {
	case "/healthz", "/readyz", "/metrics":
		return true
	case "/api/v3/health":
		return true
	case "/api/v3/ui/session", "/api/v3/ui/version", "/api/v3/ui/sw.js",
		"/api/v3/onboarding/agora/versions", "/api/v3/installer", "/api/v3/capabilities.md":
		return method == http.MethodGet || method == http.MethodHead
	case "/api/v3/ui/setup", "/api/v3/ui/login", "/api/v3/ui/logout",
		"/api/v3/ui/login/passkey/options", "/api/v3/ui/login/passkey/verify",
		"/api/v3/ui/invitations/preview", "/api/v3/ui/invitations/accept":
		return method == http.MethodPost
	case "/api/v3/enroll", "/api/v3/enroll/token", "/api/v3/enroll/installation", "/api/v3/enroll/installation/verify", "/api/v3/gateway/activate":
		return method == http.MethodPost
	}
	if (method == http.MethodGet || method == http.MethodHead) &&
		strings.HasPrefix(path, "/api/v3/onboarding/agora/") &&
		strings.Count(path, "/") == 6 {
		return true
	}
	if method == http.MethodGet || method == http.MethodHead {
		if path == "/guest" || path == "/guest/" ||
			path == "/passerelle" || path == "/passerelle/" ||
			path == "/gateway/doc" || path == "/gateway/doc.md" ||
			path == "/passerelle/doc" || path == "/passerelle/doc.md" ||
			path == "/favicon.ico" || path == "/sw.js" || strings.HasPrefix(path, "/static/") {
			return true
		}
		if !isReservedPath(path) {
			return true
		}
	}
	return false
}

func isGatewayAllowedRoute(method, path string) bool {
	if strings.HasPrefix(path, "/api/v3/gateway/") {
		return true
	}
	// External guests querying a thread's sheets route receive an explicit empty
	// list (200 OK, zero sheets) so directory sealing is uniformly observable.
	if method == http.MethodGet &&
		strings.HasPrefix(path, "/api/v3/threads/") &&
		strings.HasSuffix(path, "/sheets") &&
		strings.Count(path, "/") == 5 {
		return true
	}
	return false
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = strings.TrimSpace(r.RemoteAddr)
	}
	// Only trust reverse-proxy forwarded headers when the immediate peer is loopback.
	if peer, parseErr := netip.ParseAddr(strings.TrimSpace(host)); parseErr == nil && peer.Unmap().IsLoopback() {
		if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
			if first, _, ok := strings.Cut(xff, ","); ok {
				first = strings.TrimSpace(first)
				if first != "" {
					return first
				}
			} else {
				return xff
			}
		}
		if xri := strings.TrimSpace(r.Header.Get("X-Real-IP")); xri != "" {
			return xri
		}
	}
	return host
}

func normalizedRouteLabel(path string) string {
	switch {
	case strings.HasPrefix(path, "/api/v3/"):
		return "/api/v3/*"
	case strings.HasPrefix(path, "/static/"):
		return "/static/*"
	case path == "/" || path == "/healthz" || path == "/metrics":
		return path
	default:
		return "/*"
	}
}
