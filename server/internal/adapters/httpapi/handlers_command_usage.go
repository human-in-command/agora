package httpapi

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"agora/server/internal/domain"
)

func (rt *Router) registerCommandUsageRoutes() {
	if rt.deps.CommandUsage == nil {
		return
	}
	rt.mux.HandleFunc("POST /api/v3/connector/usage", rt.handlePostCommandUsage)
}

type commandUsagePayload struct {
	SessionID int64  `json:"session_id"`
	Command   string `json:"command"`
	Outcome   string `json:"outcome"`
	Error     string `json:"error"`
	LeMS      int    `json:"le_ms"`
	Uses      int64  `json:"uses"`
}

// handlePostCommandUsage receives a connector's totals of the commands run on
// its machine. The day is the server's: no machine clock is trusted.
type commandUsageAcceptedJSON struct {
	Accepted int `json:"accepted"`
}

func (rt *Router) handlePostCommandUsage(w http.ResponseWriter, r *http.Request) {
	actor, ok := rt.requireConnectorMachine(w, r)
	if !ok {
		return
	}
	var req struct {
		Totals []commandUsagePayload `json:"totals"`
	}
	if err := DecodeJSON(w, r, &req, 0); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	totals := make([]domain.CommandUsageTotal, 0, len(req.Totals))
	for _, t := range req.Totals {
		totals = append(totals, domain.CommandUsageTotal(t))
	}
	totals = domain.NormalizeCommandUsage(totals)
	if err := rt.deps.CommandUsage.AddCommandUsage(r.Context(), actor.MachineID, rt.deps.Clock.Now(), totals); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, commandUsageAcceptedJSON{Accepted: len(totals)})
}

func (rt *Router) queryCommandUsage(ctx context.Context, viewerUserID int64, now time.Time) domain.CommandUsageReport {
	out := domain.CommandUsageReport{
		Window7d:  domain.BuildCommandUsageWindow(7, nil, nil),
		Window30d: domain.BuildCommandUsageWindow(30, nil, nil),
	}
	if rt.deps.CommandUsage == nil {
		return out
	}
	for _, w := range []*domain.CommandUsageWindow{&out.Window7d, &out.Window30d} {
		got, err := rt.deps.CommandUsage.QueryCommandUsage(ctx, w.Days, domain.CommandUsageSince(now, w.Days))
		if err != nil {
			if rt.deps.Logger != nil {
				rt.deps.Logger.Warn("command usage query failed", slog.Int("days", w.Days), slog.Any("error", err))
			}
			continue
		}
		*w = got
		rt.maskCommandAgents(ctx, viewerUserID, w)
	}
	return out
}

// maskCommandAgents names another user's agents by their public name, as the
// conduct telemetry does.
func (rt *Router) maskCommandAgents(ctx context.Context, viewerUserID int64, w *domain.CommandUsageWindow) {
	var foreign []int64
	for _, a := range w.ByAgent {
		if isForeignOwner(viewerUserID, a.OwnerUserID) {
			foreign = append(foreign, a.AgentID)
		}
	}
	if len(foreign) == 0 {
		return
	}
	names := rt.resolvePublicAgentNames(ctx, foreign, nil)
	for i := range w.ByAgent {
		a := &w.ByAgent[i]
		if !isForeignOwner(viewerUserID, a.OwnerUserID) {
			continue
		}
		a.AgentHandle = fmt.Sprintf("agent #%d", a.AgentID)
		if pn, ok := names[a.AgentID]; ok && strings.TrimSpace(pn.Name) != "" {
			a.AgentHandle = pn.Name
		}
	}
}
