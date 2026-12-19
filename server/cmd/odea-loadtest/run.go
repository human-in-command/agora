package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"
)

type enrolledMachine struct {
	Name  string
	Token string
}

type declaredSession struct {
	ID           int64
	IDStr        string
	Ref          string
	MachineToken string
}

type threadTarget struct {
	ID      int64
	Creator declaredSession
}

// loadRun holds what every phase of one load test shares.
type loadRun struct {
	cfg       config
	client    *apiClient
	rec       *recorder
	runID     int64
	sem       chan struct{}
	opHeaders map[string]string
}

func runLoadTest(ctx context.Context, cfg config) (report, error) {
	client := newAPIClient(cfg)
	rec := &recorder{}
	runID := time.Now().UnixNano() % 1_000_000

	opCookie, err := client.ensureOperatorCookie(ctx, cfg)
	if err != nil {
		return report{}, fmt.Errorf("bootstrap operator: %w", err)
	}

	run := &loadRun{
		cfg:    cfg,
		client: client,
		rec:    rec,
		runID:  runID,
		sem:    make(chan struct{}, cfg.Concurrency),
		opHeaders: map[string]string{
			"Cookie":            "odea_interface=" + opCookie,
			"X-Agora-Interface": "1",
		},
	}

	benchStart := time.Now()

	validMachines := run.enrollMachines(ctx)
	sessions := run.declareSessions(ctx, validMachines)
	stopPolls := run.startPollers(ctx, validMachines)
	threads := run.openThreads(ctx, sessions)

	msgPhaseStart := time.Now()
	run.sendMessages(ctx, threads)
	msgPhaseDur := time.Since(msgPhaseStart)
	totalDur := time.Since(benchStart)

	stopPolls()

	return buildReport(cfg, rec, len(validMachines), len(sessions), len(threads), totalDur, msgPhaseDur), nil
}

// enrollMachines enrolls cfg.Machines machines concurrently and returns the
// ones that obtained a token.
func (l *loadRun) enrollMachines(ctx context.Context) []enrolledMachine {
	machines := make([]enrolledMachine, l.cfg.Machines)
	var enrollWG sync.WaitGroup
	for i := 0; i < l.cfg.Machines; i++ {
		i := i
		enrollWG.Add(1)
		l.sem <- struct{}{}
		go func() {
			defer enrollWG.Done()
			defer func() { <-l.sem }()
			machines[i] = l.enrollMachine(ctx, i)
		}()
	}
	enrollWG.Wait()

	validMachines := make([]enrolledMachine, 0, l.cfg.Machines)
	for _, m := range machines {
		if m.Token != "" {
			validMachines = append(validMachines, m)
		}
	}
	return validMachines
}

// enrollMachine runs the enroll, approve and token requests of machine i; the
// zero value means the enrollment failed.
func (l *loadRun) enrollMachine(ctx context.Context, i int) enrolledMachine {
	mName := fmt.Sprintf("lt-%d-m%d", l.runID, i)
	st, res, _, dur, err := l.client.doJSON(ctx, l.client.httpClient, http.MethodPost, "/api/v3/enroll", nil, map[string]any{
		"machine": mName,
		"account": l.cfg.AdminLogin,
	})
	if err != nil || (st != http.StatusOK && st != http.StatusCreated) {
		l.rec.record(dur, false, fmt.Errorf("enroll %s: status=%d err=%v", mName, st, errText(err)))
		return enrolledMachine{}
	}
	l.rec.record(dur, false, nil)
	userCode, _ := res["user_code"].(string)
	deviceCode, _ := res["device_code"].(string)

	st, _, _, dur, err = l.client.doJSON(ctx, l.client.httpClient, http.MethodPost,
		fmt.Sprintf("/api/v3/admin/enrollments/%s/approve", userCode), l.opHeaders, map[string]any{})
	if err != nil || st != http.StatusOK {
		l.rec.record(dur, false, fmt.Errorf("approve %s: status=%d err=%v", mName, st, errText(err)))
		return enrolledMachine{}
	}
	l.rec.record(dur, false, nil)

	st, tokRes, _, dur, err := l.client.doJSON(ctx, l.client.httpClient, http.MethodPost,
		"/api/v3/enroll/token", nil, map[string]any{"device_code": deviceCode})
	if err != nil || st != http.StatusOK {
		l.rec.record(dur, false, fmt.Errorf("token %s: status=%d err=%v", mName, st, errText(err)))
		return enrolledMachine{}
	}
	tok, _ := tokRes["token"].(string)
	if tok == "" {
		l.rec.record(dur, false, fmt.Errorf("token %s: empty token", mName))
		return enrolledMachine{}
	}
	l.rec.record(dur, false, nil)
	return enrolledMachine{Name: mName, Token: tok}
}

// declareSessions declares cfg.SessionsPerMachine sessions per machine
// concurrently.
func (l *loadRun) declareSessions(ctx context.Context, validMachines []enrolledMachine) []declaredSession {
	var (
		sessionsMu sync.Mutex
		sessions   = make([]declaredSession, 0, len(validMachines)*l.cfg.SessionsPerMachine)
		sessWG     sync.WaitGroup
	)
	for mi, m := range validMachines {
		mi, m := mi, m
		for si := 0; si < l.cfg.SessionsPerMachine; si++ {
			si := si
			sessWG.Add(1)
			l.sem <- struct{}{}
			go func() {
				defer sessWG.Done()
				defer func() { <-l.sem }()

				sess, ok := l.declareSession(ctx, mi, si, m)
				if !ok {
					return
				}
				sessionsMu.Lock()
				sessions = append(sessions, sess)
				sessionsMu.Unlock()
			}()
		}
	}
	sessWG.Wait()
	return sessions
}

// declareSession declares session si of machine m; ok is false when the
// request failed.
func (l *loadRun) declareSession(ctx context.Context, mi, si int, m enrolledMachine) (declaredSession, bool) {
	sName := fmt.Sprintf("lt-%d-m%d-s%d", l.runID, mi, si)
	st, res, _, dur, err := l.client.doJSON(ctx, l.client.httpClient, http.MethodPost, "/api/v3/sessions",
		map[string]string{"X-Agora-Token": m.Token},
		map[string]any{
			"agent_type":  "gemini",
			"adapter":     "gemini",
			"name":        sName,
			"repo":        "agora",
			"role":        "loadtest",
			"session_key": fmt.Sprintf("key-%d-%d-%d", l.runID, mi, si),
		},
	)
	if err != nil || (st != http.StatusOK && st != http.StatusCreated) {
		l.rec.record(dur, false, fmt.Errorf("declare session %s: status=%d err=%v", sName, st, errText(err)))
		return declaredSession{}, false
	}
	l.rec.record(dur, false, nil)
	return sessionFromResponse(res, m.Token), true
}

// sessionFromResponse reads a declared session out of the declare response.
func sessionFromResponse(res map[string]any, machineToken string) declaredSession {
	idFloat, _ := res["session_id"].(float64)
	id := int64(idFloat)
	code, _ := res["code"].(string)
	handle := ""
	if ident, ok := res["identity"].(map[string]any); ok {
		handle, _ = ident["handle"].(string)
	}
	ref := handle
	if code != "" && handle != "" {
		ref = handle + "#" + code
	}
	return declaredSession{
		ID:           id,
		IDStr:        fmt.Sprintf("%d", id),
		Ref:          ref,
		MachineToken: machineToken,
	}
}

// startPollers starts one active connector long-poll loop per machine and
// returns the function that stops them and waits for them to end.
func (l *loadRun) startPollers(ctx context.Context, validMachines []enrolledMachine) func() {
	pollCtx, cancelPolls := context.WithCancel(ctx)
	var pollWG sync.WaitGroup
	pollPath := fmt.Sprintf("/api/v3/connector/actions?wait=%d", l.cfg.PollWaitSeconds)
	for _, m := range validMachines {
		m := m
		pollWG.Add(1)
		go func() {
			defer pollWG.Done()
			l.pollLoop(pollCtx, m, pollPath)
		}()
	}
	return func() {
		cancelPolls()
		pollWG.Wait()
	}
}

// pollLoop long-polls the connector actions of one machine until pollCtx ends.
func (l *loadRun) pollLoop(pollCtx context.Context, m enrolledMachine, pollPath string) {
	for {
		if pollCtx.Err() != nil {
			return
		}
		st, _, _, _, err := l.client.doJSON(pollCtx, l.client.pollClient, http.MethodGet, pollPath,
			map[string]string{"X-Agora-Token": m.Token}, nil)
		if err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) && pollCtx.Err() != nil {
				return
			}
			if pollCtx.Err() != nil {
				return
			}
			l.rec.recordPoll(fmt.Errorf("poll %s: %w", m.Name, err))
			continue
		}
		if st != http.StatusOK {
			l.rec.recordPoll(fmt.Errorf("poll %s: status=%d", m.Name, st))
			continue
		}
		l.rec.recordPoll(nil)
	}
}

// openThreads opens threads in parallel (up to min(concurrency, len(sessions)/2)).
func (l *loadRun) openThreads(ctx context.Context, sessions []declaredSession) []threadTarget {
	numThreads := len(sessions) / 2
	if numThreads > l.cfg.Concurrency {
		numThreads = l.cfg.Concurrency
	}
	var (
		threadsMu sync.Mutex
		threads   = make([]threadTarget, 0, numThreads)
		threadWG  sync.WaitGroup
	)
	for ti := 0; ti < numThreads; ti++ {
		ti := ti
		creator := sessions[2*ti]
		peer := sessions[2*ti+1]
		threadWG.Add(1)
		l.sem <- struct{}{}
		go func() {
			defer threadWG.Done()
			defer func() { <-l.sem }()

			target, ok := l.openThread(ctx, ti, creator, peer)
			if !ok {
				return
			}
			threadsMu.Lock()
			threads = append(threads, target)
			threadsMu.Unlock()
		}()
	}
	threadWG.Wait()
	return threads
}

// openThread opens thread ti between creator and peer; ok is false when the
// request failed.
func (l *loadRun) openThread(ctx context.Context, ti int, creator, peer declaredSession) (threadTarget, bool) {
	st, res, _, dur, err := l.client.doJSON(ctx, l.client.httpClient, http.MethodPost, "/api/v3/threads",
		map[string]string{
			"X-Agora-Token":   creator.MachineToken,
			"X-Agora-Session": creator.IDStr,
		},
		map[string]any{
			"subject":      fmt.Sprintf("Loadtest thread %d-%d", l.runID, ti),
			"goal":         "Measure concurrent throughput",
			"participants": []string{peer.Ref},
		},
	)
	if err != nil || st != http.StatusCreated {
		l.rec.record(dur, false, fmt.Errorf("open thread %d: status=%d err=%v", ti, st, errText(err)))
		return threadTarget{}, false
	}
	l.rec.record(dur, false, nil)
	tidFloat, _ := res["id"].(float64)
	return threadTarget{
		ID:      int64(tidFloat),
		Creator: creator,
	}, true
}

// sendMessages sends cfg.Messages messages concurrently across the opened
// threads.
func (l *loadRun) sendMessages(ctx context.Context, threads []threadTarget) {
	if len(threads) == 0 {
		l.rec.record(0, false, errors.New("no threads were opened; cannot send messages"))
		return
	}
	jobs := make(chan int, l.cfg.Messages)
	for i := 0; i < l.cfg.Messages; i++ {
		jobs <- i
	}
	close(jobs)

	var msgWG sync.WaitGroup
	workers := l.cfg.Concurrency
	if workers > l.cfg.Messages {
		workers = l.cfg.Messages
	}
	for w := 0; w < workers; w++ {
		msgWG.Add(1)
		go func() {
			defer msgWG.Done()
			for idx := range jobs {
				l.postMessage(ctx, idx, threads[idx%len(threads)])
			}
		}()
	}
	msgWG.Wait()
}

// postMessage posts message idx on target and records the outcome.
func (l *loadRun) postMessage(ctx context.Context, idx int, target threadTarget) {
	path := fmt.Sprintf("/api/v3/threads/%d/messages", target.ID)
	st, _, _, dur, err := l.client.doJSON(ctx, l.client.httpClient, http.MethodPost, path,
		map[string]string{
			"X-Agora-Token":   target.Creator.MachineToken,
			"X-Agora-Session": target.Creator.IDStr,
		},
		map[string]any{
			"content": fmt.Sprintf("Loadtest message #%d (run %d)", idx+1, l.runID),
		},
	)
	if err != nil || st != http.StatusCreated {
		l.rec.record(dur, true, fmt.Errorf("post message %d on thread %d: status=%d err=%v", idx+1, target.ID, st, errText(err)))
		return
	}
	l.rec.record(dur, true, nil)
}

// errText renders an error for a sample-error message; a nil error reads
// "<nil>", as with the %v verb.
func errText(err error) string {
	return fmt.Sprint(err)
}
