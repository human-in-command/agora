package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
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
	PublicURL            string // public address handed to guests; same option as PasskeyOrigin
}

const (
	healthWriteProbeTTL       = 60 * time.Second
	setupIPRateLimitMax       = 20
	setupIPRateLimitWindow    = time.Minute
	enrollRequestIPRateLimit  = 60
	enrollRequestIPRateWindow = time.Minute
	enrollTokenIPRateLimit    = 60
	enrollTokenIPRateWindow   = time.Minute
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
		VALUES ('probe', 'odea-selftest', '-', $1, $1)
		ON CONFLICT (reason, subject, source_ip) DO UPDATE SET last_at = EXCLUDED.last_at
	`, now); err != nil {
		rt.healthWriteOK = false
		rt.healthWriteAt = now
		rt.healthWriteErr = err.Error()
		return false, now, err.Error()
	}
	if _, err := tx.Exec(ctx, `
		DELETE FROM auth_refusals WHERE reason = 'probe' AND subject = 'odea-selftest' AND source_ip = '-'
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

type authRefusalEntryJSON struct {
	Reason   string `json:"reason"`
	Subject  string `json:"subject"`
	SourceIP string `json:"source_ip"`
	FirstAt  string `json:"first_at"`
	LastAt   string `json:"last_at"`
	Count    int    `json:"count"`
}

type adminRefusalsResponseJSON struct {
	Items      []authRefusalEntryJSON `json:"items"`
	Total      int64                  `json:"total"`
	HasMore    bool                   `json:"has_more"`
	NextCursor any                    `json:"next_cursor"`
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

	items := make([]authRefusalEntryJSON, 0)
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
			items = append(items, authRefusalEntryJSON{
				Reason:   reason,
				Subject:  subject,
				SourceIP: sourceIP,
				FirstAt:  firstAt.UTC().Format(time.RFC3339Nano),
				LastAt:   lastAt.UTC().Format(time.RFC3339Nano),
				Count:    count,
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
	WriteJSON(w, http.StatusOK, adminRefusalsResponseJSON{
		Items:      items,
		Total:      total,
		HasMore:    hasMore,
		NextCursor: nextCursor,
	})
}

type writeRefusalEntryJSON struct {
	ID        int64   `json:"id"`
	At        string  `json:"at"`
	SessionID *int64  `json:"session_id"`
	AgentID   *int64  `json:"agent_id"`
	ThreadID  *int64  `json:"thread_id"`
	Operation string  `json:"operation"`
	Status    int     `json:"status"`
	Code      string  `json:"code"`
	UserAgent *string `json:"user_agent"`
}

type adminWriteRefusalsResponseJSON struct {
	Items      []writeRefusalEntryJSON `json:"items"`
	Total      int64                   `json:"total"`
	HasMore    bool                    `json:"has_more"`
	NextCursor any                     `json:"next_cursor"`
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
	codeFilter, sinceTime, ok := rt.parseAdminWriteRefusalFilters(w, r)
	if !ok {
		return
	}

	items := make([]writeRefusalEntryJSON, 0)
	var total int64
	if rt.deps.DB != nil {
		whereClause, args, queryArgs := buildAdminWriteRefusalQuery(codeFilter, sinceTime, limit, offset)

		if err := rt.deps.DB.QueryRow(r.Context(), `SELECT COUNT(*) FROM write_refusals WHERE `+whereClause, args...).Scan(&total); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("count write refusals: %w", err))
			return
		}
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
			items = append(items, writeRefusalEntryJSON{
				ID:        id,
				At:        at.UTC().Format(time.RFC3339Nano),
				SessionID: sessionID,
				AgentID:   agentID,
				ThreadID:  threadID,
				Operation: operation,
				Status:    status,
				Code:      code,
				UserAgent: userAgent,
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
	WriteJSON(w, http.StatusOK, adminWriteRefusalsResponseJSON{
		Items:      items,
		Total:      total,
		HasMore:    hasMore,
		NextCursor: nextCursor,
	})
}

func (rt *Router) loadAdminMachineActiveTokens(ctx context.Context, machineIDs []int64) map[int64]*adminMachineTokenJSON {
	activeTokens := make(map[int64]*adminMachineTokenJSON)
	if rows, qErr := rt.deps.DB.Query(ctx, `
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
				activeTokens[machID] = &adminMachineTokenJSON{
					IssuedAt:   issuedAt.UTC().Format(time.RFC3339Nano),
					IssuedVia:  issuedVia,
					LastUsedAt: nullableTime(lastUsedAt),
					UsesCount:  usesCount,
					LastIP:     lastIP,
				}
			}
		}
		rows.Close()
	}
	return activeTokens
}

func (rt *Router) loadAdminMachineMergedInto(ctx context.Context, machineIDs []int64) map[int64]string {
	mergedInto := make(map[int64]string)
	if rows, qErr := rt.deps.DB.Query(ctx, `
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
	return mergedInto
}

func (rt *Router) loadAdminMachineIdentities(ctx context.Context, machineIDs []int64) map[int64][]adminMachineIdentityJSON {
	identitiesByMachine := make(map[int64][]adminMachineIdentityJSON)
	pulseCutoff := rt.deps.Clock.Now().UTC().Add(-90 * time.Second)
	if rows, qErr := rt.deps.DB.Query(ctx, `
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
				identitiesByMachine[machID] = append(identitiesByMachine[machID], adminMachineIdentityJSON{
					Name:              name,
					AgentType:         agentType,
					Repo:              repo,
					SessionsOpen:      sessOpen,
					SessionsListening: sessListening,
					LastSeenAt:        nullableTime(lastSeen),
				})
			}
		}
		rows.Close()
	}
	return identitiesByMachine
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

	activeTokens := make(map[int64]*adminMachineTokenJSON)
	mergedInto := make(map[int64]string)
	identitiesByMachine := make(map[int64][]adminMachineIdentityJSON)
	if rt.deps.DB != nil && len(machineIDs) > 0 {
		activeTokens = rt.loadAdminMachineActiveTokens(r.Context(), machineIDs)
		mergedInto = rt.loadAdminMachineMergedInto(r.Context(), machineIDs)
		identitiesByMachine = rt.loadAdminMachineIdentities(r.Context(), machineIDs)
	}

	items := assembleAdminMachines(list, activeTokens, mergedInto, identitiesByMachine, kind, actor.UserID)
	WriteJSON(w, http.StatusOK, listAdminMachinesResponseJSON{
		Items:      items,
		Machines:   items,
		Total:      len(items),
		HasMore:    false,
		NextCursor: nil,
	})
}

type connectorSessionsResponseJSON struct {
	Machine  string        `json:"machine"`
	Sessions []sessionJSON `json:"sessions"`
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
				items[i].Deliverer, _ = json.Marshal(cm.deliverer)
				items[i].MeasuredAt, _ = json.Marshal(nullableTime(cm.measuredAt))
			} else {
				items[i].Deliverer = json.RawMessage("null")
				items[i].MeasuredAt = json.RawMessage("null")
			}
		}
	}
	WriteJSON(w, http.StatusOK, connectorSessionsResponseJSON{
		Machine:  actor.MachineName,
		Sessions: items,
	})
}
