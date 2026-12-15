package app

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

const (
	DefaultStuckSessionThreshold = 30 * time.Minute
	DefaultStuckFailureWindow    = 10 * time.Minute
	DefaultStuckFailureThreshold = 3
	DefaultStuckAlertCooldown    = 30 * time.Minute
)

var stuckFailureKinds = []string{
	domain.IncidentKindHookFailure,
	domain.IncidentKindEmptyTurn,
	domain.IncidentKindShimError,
}

// StuckSessionConfig configures stuck-agent detection thresholds and cooldowns.
type StuckSessionConfig struct {
	Threshold        time.Duration
	FailureWindow    time.Duration
	FailureThreshold int
	Cooldown         time.Duration
}

func (c StuckSessionConfig) withDefaults() StuckSessionConfig {
	if c.Threshold <= 0 {
		c.Threshold = DefaultStuckSessionThreshold
	}
	if c.FailureWindow <= 0 {
		c.FailureWindow = DefaultStuckFailureWindow
	}
	if c.FailureThreshold <= 0 {
		c.FailureThreshold = DefaultStuckFailureThreshold
	}
	if c.Cooldown <= 0 {
		c.Cooldown = DefaultStuckAlertCooldown
	}
	return c
}

type stuckCooldownKey struct {
	sessionCode string
	reason      string
}

// silentCandidateReader loads silent-unanswered candidates and posts their
// thread alert lines. It is asserted from the worker repository instead of
// extending ports.WorkerRepository, so existing implementations and mocks
// keep compiling.
type silentCandidateReader interface {
	ListSilentUnansweredCandidates(ctx context.Context, now time.Time, maxMachineAge time.Duration) ([]ports.SilentSessionCandidate, error)
	PostSilentSessionAlertLine(ctx context.Context, threadID, sessionID int64, body string, now time.Time) (int64, error)
}

// silentEpisodeKey identifies one unanswered episode: once the session writes
// or reacts, the oldest-unanswered watermark moves and a new episode starts.
type silentEpisodeKey struct {
	sessionID int64
	threadID  int64
	oldest    time.Time
}

// silentUnansweredDetails is the typed incident payload of a silent episode.
type silentUnansweredDetails struct {
	Reason          string `json:"reason"`
	SessionID       int64  `json:"session_id"`
	ThreadID        int64  `json:"thread_id"`
	UnansweredCount int    `json:"unanswered_count"`
	WaitedSeconds   int    `json:"waited_seconds"`
	MinUnanswered   int    `json:"min_unanswered"`
	MinWaitSeconds  int    `json:"min_wait_seconds"`
}

// StuckSessionDetector evaluates active sessions and recent failure incidents to
// detect stuck agents and emit deduplicated critical incidents and Prometheus metrics.
type StuckSessionDetector struct {
	workerRepo   ports.WorkerRepository
	incidentRepo ports.IncidentRepository
	ephemeral    ports.EphemeralStore
	clock        ports.Clock
	logger       *slog.Logger
	metrics      ports.IncidentMetrics
	cfg          StuckSessionConfig

	mu          sync.Mutex
	cooldowns   map[stuckCooldownKey]time.Time
	silentLines map[silentEpisodeKey]time.Time
}

// NewStuckSessionDetector creates a StuckSessionDetector with its dependencies.
func NewStuckSessionDetector(
	workerRepo ports.WorkerRepository,
	incidentRepo ports.IncidentRepository,
	ephemeral ports.EphemeralStore,
	clk ports.Clock,
	logger *slog.Logger,
	metrics ports.IncidentMetrics,
	cfg StuckSessionConfig,
) *StuckSessionDetector {
	if clk == nil {
		clk = ports.RealClock{}
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &StuckSessionDetector{
		workerRepo:   workerRepo,
		incidentRepo: incidentRepo,
		ephemeral:    ephemeral,
		clock:        clk,
		logger:       logger,
		metrics:      metrics,
		cfg:          cfg.withDefaults(),
		cooldowns:    make(map[stuckCooldownKey]time.Time),
		silentLines:  make(map[silentEpisodeKey]time.Time),
	}
}

// Evaluate runs both stuck-agent conditions and returns the number of new alerts emitted.
func (d *StuckSessionDetector) Evaluate(ctx context.Context) (int, error) {
	if d == nil || d.incidentRepo == nil {
		return 0, nil
	}
	now := d.clock.Now().UTC()
	emitted := 0

	var open []ports.WorkerActiveSession
	if d.workerRepo != nil && d.ephemeral != nil {
		var err error
		open, err = d.workerRepo.ListOpenSessionsForStuckCheck(ctx)
		if err != nil {
			return emitted, err
		}
	}

	nBusy, err := d.evaluateBusyTimeouts(ctx, open, now)
	if err != nil {
		return emitted, err
	}
	emitted += nBusy

	nFail, err := d.evaluateRepeatedFailures(ctx, now)
	if err != nil {
		return emitted, err
	}
	emitted += nFail

	nSilent, err := d.evaluateSilentUnanswered(ctx, open, now)
	if err != nil {
		return emitted, err
	}
	emitted += nSilent

	d.pruneEndedSessionCooldowns(open)
	return emitted, nil
}

func (d *StuckSessionDetector) evaluateBusyTimeouts(ctx context.Context, sessions []ports.WorkerActiveSession, now time.Time) (int, error) {
	if len(sessions) == 0 {
		return 0, nil
	}
	ids := make([]int64, 0, len(sessions))
	for _, s := range sessions {
		ids = append(ids, s.SessionID)
	}
	presences, err := d.ephemeral.GetPresences(ctx, ids)
	if err != nil {
		return 0, err
	}

	emitted := 0
	for _, sess := range sessions {
		p, ok := presences[sess.SessionID]
		if !ok || !isPresenceBusy(p) {
			continue
		}
		stalledFor, stuck := busyStallDuration(sess, p, now, d.cfg.Threshold)
		if !stuck {
			continue
		}
		code := strings.TrimSpace(sess.Code)
		if code == "" {
			code = fmt.Sprintf("session-%d", sess.SessionID)
		}
		tool := inferSessionTool(sess.Adapter, sess.AgentType)
		details, _ := json.Marshal(map[string]any{
			"reason":            domain.StuckReasonBusyTimeout,
			"session_id":        sess.SessionID,
			"stalled_seconds":   int(stalledFor.Seconds()),
			"threshold_seconds": int(d.cfg.Threshold.Seconds()),
			"activity_state":    p.ActivityState,
			"pulse_state":       p.PulseState,
		})
		msg := fmt.Sprintf(
			"Session %s (%s@%s) appears stuck in busy/working state for %s (threshold %s)",
			code, sess.AgentName, sess.MachineName,
			stalledFor.Truncate(time.Second), d.cfg.Threshold,
		)
		fired, err := d.recordStuckAlert(ctx, now, code, sess.AgentName, sess.MachineName, tool, domain.StuckReasonBusyTimeout, msg, details)
		if err != nil {
			return emitted, err
		}
		if fired {
			emitted++
		}
	}
	return emitted, nil
}

func (d *StuckSessionDetector) evaluateRepeatedFailures(ctx context.Context, now time.Time) (int, error) {
	cutoff := now.Add(-d.cfg.FailureWindow)
	counts, err := d.incidentRepo.CountRecentSessionIncidents(ctx, cutoff, stuckFailureKinds)
	if err != nil {
		return 0, err
	}
	emitted := 0
	for _, row := range counts {
		if row.Count < d.cfg.FailureThreshold {
			continue
		}
		code := strings.TrimSpace(row.SessionCode)
		if code == "" {
			continue
		}
		details, _ := json.Marshal(map[string]any{
			"reason":            domain.StuckReasonRepeatedFailures,
			"failure_count":     row.Count,
			"failure_threshold": d.cfg.FailureThreshold,
			"window_seconds":    int(d.cfg.FailureWindow.Seconds()),
		})
		msg := fmt.Sprintf(
			"Session %s recorded %d connector/hook failures within %s",
			code, row.Count, d.cfg.FailureWindow,
		)
		fired, err := d.recordStuckAlert(ctx, now, code, row.Agent, row.Machine, row.Tool, domain.StuckReasonRepeatedFailures, msg, details)
		if err != nil {
			return emitted, err
		}
		if fired {
			emitted++
		}
	}
	return emitted, nil
}

// pruneEndedSessionCooldowns drops the cooldown entries of sessions that are
// no longer open: without it, the map keeps one entry for every session the
// instance has ever alerted about. Repeated failures of a just-ended session
// stay deduplicated by the persisted alert the repository already checks.
func (d *StuckSessionDetector) pruneEndedSessionCooldowns(sessions []ports.WorkerActiveSession) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.cooldowns) == 0 {
		return
	}
	open := make(map[string]bool, len(sessions))
	for _, s := range sessions {
		code := strings.TrimSpace(s.Code)
		if code == "" {
			code = fmt.Sprintf("session-%d", s.SessionID)
		}
		open[code] = true
	}
	for k := range d.cooldowns {
		if !open[k.sessionCode] {
			delete(d.cooldowns, k)
		}
	}
	openIDs := make(map[int64]bool, len(sessions))
	for _, s := range sessions {
		openIDs[s.SessionID] = true
	}
	for k := range d.silentLines {
		if !openIDs[k.sessionID] {
			delete(d.silentLines, k)
		}
	}
}

func (d *StuckSessionDetector) recordStuckAlert(
	ctx context.Context,
	now time.Time,
	sessionCode, agent, machine, tool, reason, message string,
	details json.RawMessage,
) (bool, error) {
	key := stuckCooldownKey{sessionCode: sessionCode, reason: reason}
	d.mu.Lock()
	if last, ok := d.cooldowns[key]; ok && now.Sub(last) < d.cfg.Cooldown {
		d.mu.Unlock()
		return false, nil
	}
	d.mu.Unlock()

	recent, err := d.incidentRepo.HasRecentStuckAlert(ctx, sessionCode, reason, now.Add(-d.cfg.Cooldown))
	if err != nil {
		return false, err
	}
	if recent {
		d.mu.Lock()
		d.cooldowns[key] = now
		d.mu.Unlock()
		return false, nil
	}

	inc := domain.ConnectorIncident{
		Kind:        domain.IncidentKindSessionStuck,
		Severity:    domain.IncidentSeverityCritical,
		Machine:     strings.TrimSpace(machine),
		Agent:       strings.TrimSpace(agent),
		SessionCode: sessionCode,
		Tool:        strings.TrimSpace(tool),
		Message:     domain.TruncateIncidentMessage(message),
		Details:     domain.TruncateIncidentDetails(details),
		OccurredAt:  now,
		CreatedAt:   now,
	}
	if _, err := d.incidentRepo.InsertIncidents(ctx, []domain.ConnectorIncident{inc}); err != nil {
		return false, err
	}

	d.mu.Lock()
	d.cooldowns[key] = now
	d.mu.Unlock()

	if d.metrics != nil {
		d.metrics.IncStuckSession(reason)
		d.metrics.IncConnectorIncident(domain.IncidentKindSessionStuck, domain.IncidentSeverityCritical)
	}
	d.logger.Warn("stuck agent session detected",
		slog.String("session_code", sessionCode),
		slog.String("agent", agent),
		slog.String("machine", machine),
		slog.String("reason", reason),
		slog.String("message", inc.Message),
	)
	return true, nil
}

func isPresenceBusy(p ports.SessionPresence) bool {
	if p.InTurn != nil && *p.InTurn {
		return true
	}
	state := strings.ToLower(strings.TrimSpace(p.ActivityState))
	if state == "working" || state == "travaille" {
		return true
	}
	if strings.EqualFold(strings.TrimSpace(p.PulseState), "alive_busy") {
		return true
	}
	if strings.EqualFold(strings.TrimSpace(p.Presence), "busy") {
		return true
	}
	return false
}

// busyStallDuration reports whether a busy session has exceeded threshold with
// either a stale heartbeat/progress timestamp or an uninterrupted working state
// with no message output.
func busyStallDuration(sess ports.WorkerActiveSession, p ports.SessionPresence, now time.Time, threshold time.Duration) (time.Duration, bool) {
	// 1. Check heartbeat freshness: if the latest progress timestamp stopped advancing.
	var lastHeartbeat time.Time
	switch {
	case p.ActivityAt != nil && !p.ActivityAt.IsZero():
		lastHeartbeat = p.ActivityAt.UTC()
	case p.LastPulseAt != nil && !p.LastPulseAt.IsZero():
		lastHeartbeat = p.LastPulseAt.UTC()
	case !p.LastSeenAt.IsZero():
		lastHeartbeat = p.LastSeenAt.UTC()
	}
	if !lastHeartbeat.IsZero() {
		if d := now.Sub(lastHeartbeat); d > threshold {
			return d, true
		}
	}

	// 2. Check uninterrupted working state without any message output.
	if p.ActivitySince != nil && !p.ActivitySince.IsZero() {
		sinceDur := now.Sub(p.ActivitySince.UTC())
		if sinceDur > threshold {
			if sess.LastOwnMessageAt == nil || now.Sub(sess.LastOwnMessageAt.UTC()) > threshold {
				return sinceDur, true
			}
		}
	}
	return 0, false
}

// evaluateSilentUnanswered detects open sessions that look online (fresh
// machine heartbeat, delivery not blocked, not busy in a turn) yet leave at
// least two incoming thread messages unanswered for the configured wait. Each
// confirmed episode emits a deduplicated critical session_stuck incident and,
// at most once per episode, a system alert line in the waiting thread.
func (d *StuckSessionDetector) evaluateSilentUnanswered(ctx context.Context, _ []ports.WorkerActiveSession, now time.Time) (int, error) {
	reader, ok := d.workerRepo.(silentCandidateReader)
	if !ok || d.ephemeral == nil {
		return 0, nil
	}
	candidates, err := reader.ListSilentUnansweredCandidates(ctx, now, domain.DefaultSilentMaxMachineAge)
	if err != nil || len(candidates) == 0 {
		return 0, err
	}
	ids := make([]int64, 0, len(candidates))
	for _, c := range candidates {
		ids = append(ids, c.SessionID)
	}
	presences, err := d.ephemeral.GetPresences(ctx, ids)
	if err != nil {
		return 0, err
	}
	emitted := 0
	for _, c := range candidates {
		p, ok := presences[c.SessionID]
		// No ephemeral presence entry only means the session is not busy in a
		// turn: a fresh DB heartbeat alone keeps it a silent-detection candidate.
		if ok && isPresenceBusy(p) {
			continue
		}
		oldest := c.OldestUnansweredAt
		waited, silent := domain.EvaluateSilentUnanswered(domain.SilentSessionInput{
			MachineLastSeenAt:  c.MachineLastSeenAt,
			DeliveryBlocked:    c.DeliveryBlocked,
			InTurn:             ok && p.InTurn != nil && *p.InTurn,
			UnansweredCount:    c.UnansweredCount,
			OldestUnansweredAt: &oldest,
		}, now, domain.DefaultSilentMaxMachineAge, domain.DefaultSilentMinUnanswered, domain.DefaultSilentMinWait)
		if !silent {
			continue
		}
		code := strings.TrimSpace(c.Code)
		if code == "" {
			code = fmt.Sprintf("session-%d", c.SessionID)
		}
		details, _ := json.Marshal(silentUnansweredDetails{
			Reason:          domain.StuckReasonSilentUnanswered,
			SessionID:       c.SessionID,
			ThreadID:        c.ThreadID,
			UnansweredCount: c.UnansweredCount,
			WaitedSeconds:   int(waited.Seconds()),
			MinUnanswered:   domain.DefaultSilentMinUnanswered,
			MinWaitSeconds:  int(domain.DefaultSilentMinWait.Seconds()),
		})
		msg := fmt.Sprintf(
			"Session %s (%s@%s) has not answered %d messages in thread %d for %s while its machine appears online",
			code, c.AgentName, c.MachineName, c.UnansweredCount, c.ThreadID, waited.Truncate(time.Second),
		)
		fired, err := d.recordStuckAlert(ctx, now, code, c.AgentName, c.MachineName,
			inferSessionTool(c.Adapter, c.AgentType), domain.StuckReasonSilentUnanswered, msg, details)
		if err != nil {
			return emitted, err
		}
		if fired {
			emitted++
			d.postSilentAlertLineOnce(ctx, reader, c, code, waited, now)
		}
	}
	return emitted, nil
}

// postSilentAlertLineOnce posts the thread system line of a silent episode,
// guarded by the episode key so a still-silent session is never spammed until
// it writes or reacts in the thread again.
func (d *StuckSessionDetector) postSilentAlertLineOnce(
	ctx context.Context,
	reader silentCandidateReader,
	c ports.SilentSessionCandidate,
	code string,
	waited time.Duration,
	now time.Time,
) {
	key := silentEpisodeKey{sessionID: c.SessionID, threadID: c.ThreadID, oldest: c.OldestUnansweredAt}
	d.mu.Lock()
	if _, seen := d.silentLines[key]; seen {
		d.mu.Unlock()
		return
	}
	d.silentLines[key] = now
	d.mu.Unlock()

	body := fmt.Sprintf(
		"Session %s (%s@%s) has not answered %d messages in this thread for %s while its machine appears online; a manual handoff or check may be needed.",
		code, c.AgentName, c.MachineName, c.UnansweredCount, waited.Truncate(time.Minute),
	)
	if _, err := reader.PostSilentSessionAlertLine(ctx, c.ThreadID, c.SessionID, body, now); err != nil {
		d.logger.Warn("post silent session alert line failed",
			slog.Int64("session_id", c.SessionID),
			slog.Int64("thread_id", c.ThreadID),
			slog.String("error", err.Error()),
		)
	}
}
