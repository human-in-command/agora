package main

import (
	"context"
	"errors"
	"fmt"
	"math"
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

func runLoadTest(ctx context.Context, cfg config) (report, error) {
	client := newAPIClient(cfg)
	rec := &recorder{}
	runID := time.Now().UnixNano() % 1_000_000

	opCookie, err := client.ensureOperatorCookie(ctx, cfg)
	if err != nil {
		return report{}, fmt.Errorf("bootstrap operator: %w", err)
	}

	opHeaders := map[string]string{
		"Cookie":            "odea_interface=" + opCookie,
		"X-Agora-Interface": "1",
	}

	benchStart := time.Now()

	// 1. Enroll machines concurrently.
	machines := make([]enrolledMachine, cfg.Machines)
	var enrollWG sync.WaitGroup
	sem := make(chan struct{}, cfg.Concurrency)
	for i := 0; i < cfg.Machines; i++ {
		i := i
		enrollWG.Add(1)
		sem <- struct{}{}
		go func() {
			defer enrollWG.Done()
			defer func() { <-sem }()

			mName := fmt.Sprintf("lt-%d-m%d", runID, i)
			st, res, _, dur, err := client.doJSON(ctx, client.httpClient, http.MethodPost, "/api/v3/enroll", nil, map[string]any{
				"machine": mName,
				"account": cfg.AdminLogin,
			})
			if err != nil || (st != http.StatusOK && st != http.StatusCreated) {
				rec.record(dur, false, fmt.Errorf("enroll %s: status=%d err=%v", mName, st, err))
				return
			}
			rec.record(dur, false, nil)
			userCode, _ := res["user_code"].(string)
			deviceCode, _ := res["device_code"].(string)

			st, _, _, dur, err = client.doJSON(ctx, client.httpClient, http.MethodPost,
				fmt.Sprintf("/api/v3/admin/enrollments/%s/approve", userCode), opHeaders, map[string]any{})
			if err != nil || st != http.StatusOK {
				rec.record(dur, false, fmt.Errorf("approve %s: status=%d err=%v", mName, st, err))
				return
			}
			rec.record(dur, false, nil)

			st, tokRes, _, dur, err := client.doJSON(ctx, client.httpClient, http.MethodPost,
				"/api/v3/enroll/token", nil, map[string]any{"device_code": deviceCode})
			if err != nil || st != http.StatusOK {
				rec.record(dur, false, fmt.Errorf("token %s: status=%d err=%v", mName, st, err))
				return
			}
			tok, _ := tokRes["token"].(string)
			if tok == "" {
				rec.record(dur, false, fmt.Errorf("token %s: empty token", mName))
				return
			}
			rec.record(dur, false, nil)
			machines[i] = enrolledMachine{Name: mName, Token: tok}
		}()
	}
	enrollWG.Wait()

	validMachines := make([]enrolledMachine, 0, cfg.Machines)
	for _, m := range machines {
		if m.Token != "" {
			validMachines = append(validMachines, m)
		}
	}

	// 2. Declare sessions per machine concurrently.
	var (
		sessionsMu sync.Mutex
		sessions   = make([]declaredSession, 0, len(validMachines)*cfg.SessionsPerMachine)
		sessWG     sync.WaitGroup
	)
	for mi, m := range validMachines {
		mi, m := mi, m
		for si := 0; si < cfg.SessionsPerMachine; si++ {
			si := si
			sessWG.Add(1)
			sem <- struct{}{}
			go func() {
				defer sessWG.Done()
				defer func() { <-sem }()

				sName := fmt.Sprintf("lt-%d-m%d-s%d", runID, mi, si)
				st, res, _, dur, err := client.doJSON(ctx, client.httpClient, http.MethodPost, "/api/v3/sessions",
					map[string]string{"X-Agora-Token": m.Token},
					map[string]any{
						"agent_type":  "gemini",
						"adapter":     "gemini",
						"name":        sName,
						"repo":        "agora",
						"role":        "loadtest",
						"session_key": fmt.Sprintf("key-%d-%d-%d", runID, mi, si),
					},
				)
				if err != nil || (st != http.StatusOK && st != http.StatusCreated) {
					rec.record(dur, false, fmt.Errorf("declare session %s: status=%d err=%v", sName, st, err))
					return
				}
				rec.record(dur, false, nil)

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
				sessionsMu.Lock()
				sessions = append(sessions, declaredSession{
					ID:           id,
					IDStr:        fmt.Sprintf("%d", id),
					Ref:          ref,
					MachineToken: m.Token,
				})
				sessionsMu.Unlock()
			}()
		}
	}
	sessWG.Wait()

	// 3. Start active connector long-polls (one per enrolled machine).
	pollCtx, cancelPolls := context.WithCancel(ctx)
	var pollWG sync.WaitGroup
	pollPath := fmt.Sprintf("/api/v3/connector/actions?wait=%d", cfg.PollWaitSeconds)
	for _, m := range validMachines {
		m := m
		pollWG.Add(1)
		go func() {
			defer pollWG.Done()
			for {
				if pollCtx.Err() != nil {
					return
				}
				st, _, _, _, err := client.doJSON(pollCtx, client.pollClient, http.MethodGet, pollPath,
					map[string]string{"X-Agora-Token": m.Token}, nil)
				if err != nil {
					if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) && pollCtx.Err() != nil {
						return
					}
					if pollCtx.Err() != nil {
						return
					}
					rec.recordPoll(fmt.Errorf("poll %s: %w", m.Name, err))
					continue
				}
				if st != http.StatusOK {
					rec.recordPoll(fmt.Errorf("poll %s: status=%d", m.Name, st))
					continue
				}
				rec.recordPoll(nil)
			}
		}()
	}

	// 4. Open threads in parallel (up to min(concurrency, len(sessions)/2)).
	numThreads := len(sessions) / 2
	if numThreads > cfg.Concurrency {
		numThreads = cfg.Concurrency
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
		sem <- struct{}{}
		go func() {
			defer threadWG.Done()
			defer func() { <-sem }()

			st, res, _, dur, err := client.doJSON(ctx, client.httpClient, http.MethodPost, "/api/v3/threads",
				map[string]string{
					"X-Agora-Token":   creator.MachineToken,
					"X-Agora-Session": creator.IDStr,
				},
				map[string]any{
					"subject":      fmt.Sprintf("Loadtest thread %d-%d", runID, ti),
					"goal":         "Measure concurrent throughput",
					"participants": []string{peer.Ref},
				},
			)
			if err != nil || st != http.StatusCreated {
				rec.record(dur, false, fmt.Errorf("open thread %d: status=%d err=%v", ti, st, err))
				return
			}
			rec.record(dur, false, nil)
			tidFloat, _ := res["id"].(float64)
			threadsMu.Lock()
			threads = append(threads, threadTarget{
				ID:      int64(tidFloat),
				Creator: creator,
			})
			threadsMu.Unlock()
		}()
	}
	threadWG.Wait()

	// 5. Send messages concurrently across all opened threads.
	msgPhaseStart := time.Now()
	if len(threads) > 0 {
		jobs := make(chan int, cfg.Messages)
		for i := 0; i < cfg.Messages; i++ {
			jobs <- i
		}
		close(jobs)

		var msgWG sync.WaitGroup
		workers := cfg.Concurrency
		if workers > cfg.Messages {
			workers = cfg.Messages
		}
		for w := 0; w < workers; w++ {
			msgWG.Add(1)
			go func() {
				defer msgWG.Done()
				for idx := range jobs {
					target := threads[idx%len(threads)]
					path := fmt.Sprintf("/api/v3/threads/%d/messages", target.ID)
					st, _, _, dur, err := client.doJSON(ctx, client.httpClient, http.MethodPost, path,
						map[string]string{
							"X-Agora-Token":   target.Creator.MachineToken,
							"X-Agora-Session": target.Creator.IDStr,
						},
						map[string]any{
							"content": fmt.Sprintf("Loadtest message #%d (run %d)", idx+1, runID),
						},
					)
					if err != nil || st != http.StatusCreated {
						rec.record(dur, true, fmt.Errorf("post message %d on thread %d: status=%d err=%v", idx+1, target.ID, st, err))
						continue
					}
					rec.record(dur, true, nil)
				}
			}()
		}
		msgWG.Wait()
	} else {
		rec.record(0, false, errors.New("no threads were opened; cannot send messages"))
	}
	msgPhaseDur := time.Since(msgPhaseStart)
	totalDur := time.Since(benchStart)

	// 6. Stop active long-pollers cleanly.
	cancelPolls()
	pollWG.Wait()

	totalReqs := rec.totalRequests.Load()
	errCount := rec.errCount.Load()
	msgsSent := rec.messagesSent.Load()

	var errorRate float64
	if totalReqs > 0 {
		errorRate = float64(errCount) / float64(totalReqs)
	}
	throughputRPS := 0.0
	if totalDur > 0 {
		throughputRPS = float64(totalReqs) / totalDur.Seconds()
	}
	msgRPS := 0.0
	if msgPhaseDur > 0 {
		msgRPS = float64(msgsSent) / msgPhaseDur.Seconds()
	}

	rec.mu.Lock()
	overallStats := computeLatencyStats(rec.overall)
	msgStats := computeLatencyStats(rec.messages)
	sampleErrs := append([]string(nil), rec.sampleErrors...)
	rec.mu.Unlock()

	return report{
		BaseURL:            cfg.BaseURL,
		Machines:           len(validMachines),
		SessionsPerMachine: cfg.SessionsPerMachine,
		TotalSessions:      len(sessions),
		ThreadsOpened:      len(threads),
		MessagesTarget:     cfg.Messages,
		MessagesSent:       msgsSent,
		Concurrency:        cfg.Concurrency,
		LongPollsCompleted: rec.pollsDone.Load(),
		TotalRequests:      totalReqs,
		Errors:             errCount,
		ErrorRate:          math.Round(errorRate*10000) / 10000,
		DurationMs:         math.Round((float64(totalDur)/float64(time.Millisecond))*100) / 100,
		ThroughputRPS:      math.Round(throughputRPS*100) / 100,
		MessageRPS:         math.Round(msgRPS*100) / 100,
		MessageLatency:     msgStats,
		OverallLatency:     overallStats,
		SampleErrors:       sampleErrs,
	}, nil
}
