// Command agora-loadtest runs an end-to-end HTTP load benchmark against an
// Agora v3 server: it bootstraps or logs in as an operator, enrolls machines,
// declares sessions, opens threads, maintains active connector action
// long-polls, sends concurrent messages, and prints throughput, error rate,
// and p50/p95/p99 latencies.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"os/signal"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

type config struct {
	BaseURL            string
	Machines           int
	SessionsPerMachine int
	Messages           int
	Concurrency        int
	AdminLogin         string
	AdminCode          string
	PollWaitSeconds    int
	Timeout            time.Duration
	Format             string
}

type latencyStats struct {
	Count  int     `json:"count"`
	MinMs  float64 `json:"min_ms"`
	MeanMs float64 `json:"mean_ms"`
	P50Ms  float64 `json:"p50_ms"`
	P95Ms  float64 `json:"p95_ms"`
	P99Ms  float64 `json:"p99_ms"`
	MaxMs  float64 `json:"max_ms"`
}

type report struct {
	BaseURL            string       `json:"base_url"`
	Machines           int          `json:"machines"`
	SessionsPerMachine int          `json:"sessions_per_machine"`
	TotalSessions      int          `json:"total_sessions"`
	ThreadsOpened      int          `json:"threads_opened"`
	MessagesTarget     int          `json:"messages_target"`
	MessagesSent       int64        `json:"messages_sent"`
	Concurrency        int          `json:"concurrency"`
	LongPollsCompleted int64        `json:"long_polls_completed"`
	TotalRequests      int64        `json:"total_requests"`
	Errors             int64        `json:"errors"`
	ErrorRate          float64      `json:"error_rate"`
	DurationMs         float64      `json:"duration_ms"`
	ThroughputRPS      float64      `json:"throughput_rps"`
	MessageRPS         float64      `json:"message_rps"`
	MessageLatency     latencyStats `json:"message_latency_ms"`
	OverallLatency     latencyStats `json:"overall_latency_ms"`
	SampleErrors       []string     `json:"sample_errors,omitempty"`
}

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

type recorder struct {
	mu           sync.Mutex
	overall      []time.Duration
	messages     []time.Duration
	sampleErrors []string

	totalRequests atomic.Int64
	messagesSent  atomic.Int64
	pollsDone     atomic.Int64
	errCount      atomic.Int64
}

func (r *recorder) record(d time.Duration, isMessage bool, err error) {
	r.totalRequests.Add(1)
	if err != nil {
		r.errCount.Add(1)
		r.mu.Lock()
		if len(r.sampleErrors) < 10 {
			r.sampleErrors = append(r.sampleErrors, err.Error())
		}
		r.mu.Unlock()
		return
	}
	r.mu.Lock()
	r.overall = append(r.overall, d)
	if isMessage {
		r.messages = append(r.messages, d)
	}
	r.mu.Unlock()
	if isMessage {
		r.messagesSent.Add(1)
	}
}

func (r *recorder) recordPoll(err error) {
	if err != nil {
		r.errCount.Add(1)
		r.mu.Lock()
		if len(r.sampleErrors) < 10 {
			r.sampleErrors = append(r.sampleErrors, err.Error())
		}
		r.mu.Unlock()
		return
	}
	r.pollsDone.Add(1)
}

func parseFlags(args []string) (config, error) {
	fs := flag.NewFlagSet("agora-loadtest", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	baseURL := fs.String("base-url", "http://127.0.0.1:8080", "target Agora server base URL")
	machines := fs.Int("machines", 10, "number of machines to enroll")
	sessionsPerMachine := fs.Int("sessions-per-machine", 5, "number of sessions to declare per machine")
	messages := fs.Int("messages", 200, "total number of messages to send")
	concurrency := fs.Int("concurrency", 20, "number of concurrent workers")
	adminLogin := fs.String("admin-login", "admin", "operator login for setup/approval")
	adminCode := fs.String("admin-code", "loadtest-admin-pass-2026", "operator personal code for setup/login")
	pollWait := fs.Int("poll-wait", 5, "connector long-poll wait duration in seconds (1..55)")
	timeout := fs.Duration("timeout", 15*time.Second, "per-request HTTP timeout")
	format := fs.String("format", "text", "output format: text or json")

	if err := fs.Parse(args); err != nil {
		return config{}, err
	}

	cfg := config{
		BaseURL:            strings.TrimRight(strings.TrimSpace(*baseURL), "/"),
		Machines:           *machines,
		SessionsPerMachine: *sessionsPerMachine,
		Messages:           *messages,
		Concurrency:        *concurrency,
		AdminLogin:         strings.TrimSpace(*adminLogin),
		AdminCode:          strings.TrimSpace(*adminCode),
		PollWaitSeconds:    *pollWait,
		Timeout:            *timeout,
		Format:             strings.ToLower(strings.TrimSpace(*format)),
	}

	if cfg.BaseURL == "" {
		return config{}, errors.New("--base-url must not be empty")
	}
	if cfg.Machines < 1 {
		return config{}, fmt.Errorf("--machines must be >= 1, got %d", cfg.Machines)
	}
	if cfg.SessionsPerMachine < 1 {
		return config{}, fmt.Errorf("--sessions-per-machine must be >= 1, got %d", cfg.SessionsPerMachine)
	}
	if cfg.Machines*cfg.SessionsPerMachine < 2 {
		return config{}, errors.New("total sessions (machines * sessions-per-machine) must be >= 2 to open threads")
	}
	if cfg.Messages < 1 {
		return config{}, fmt.Errorf("--messages must be >= 1, got %d", cfg.Messages)
	}
	if cfg.Concurrency < 1 {
		return config{}, fmt.Errorf("--concurrency must be >= 1, got %d", cfg.Concurrency)
	}
	if cfg.AdminLogin == "" {
		return config{}, errors.New("--admin-login must not be empty")
	}
	if cfg.AdminCode == "" {
		return config{}, errors.New("--admin-code must not be empty")
	}
	if cfg.PollWaitSeconds < 1 || cfg.PollWaitSeconds > 55 {
		return config{}, fmt.Errorf("--poll-wait must be between 1 and 55, got %d", cfg.PollWaitSeconds)
	}
	if cfg.Timeout <= 0 {
		return config{}, fmt.Errorf("--timeout must be positive, got %s", cfg.Timeout)
	}
	if cfg.Format != "text" && cfg.Format != "json" {
		return config{}, fmt.Errorf("--format must be text or json, got %q", cfg.Format)
	}
	return cfg, nil
}

func percentile(sorted []time.Duration, p float64) time.Duration {
	if len(sorted) == 0 {
		return 0
	}
	if p <= 0 {
		return sorted[0]
	}
	if p >= 100 {
		return sorted[len(sorted)-1]
	}
	idx := int(math.Ceil((p/100.0)*float64(len(sorted)))) - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(sorted) {
		idx = len(sorted) - 1
	}
	return sorted[idx]
}

func computeLatencyStats(samples []time.Duration) latencyStats {
	if len(samples) == 0 {
		return latencyStats{}
	}
	sorted := make([]time.Duration, len(samples))
	copy(sorted, samples)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })

	var sum time.Duration
	for _, d := range sorted {
		sum += d
	}
	toMs := func(d time.Duration) float64 {
		return math.Round((float64(d)/float64(time.Millisecond))*1000) / 1000
	}
	mean := time.Duration(int64(sum) / int64(len(sorted)))
	return latencyStats{
		Count:  len(sorted),
		MinMs:  toMs(sorted[0]),
		MeanMs: toMs(mean),
		P50Ms:  toMs(percentile(sorted, 50)),
		P95Ms:  toMs(percentile(sorted, 95)),
		P99Ms:  toMs(percentile(sorted, 99)),
		MaxMs:  toMs(sorted[len(sorted)-1]),
	}
}

type apiClient struct {
	baseURL    string
	httpClient *http.Client
	pollClient *http.Client
}

func newAPIClient(cfg config) *apiClient {
	poolSize := cfg.Concurrency + cfg.Machines + 16
	tr := &http.Transport{
		MaxIdleConns:        poolSize * 2,
		MaxIdleConnsPerHost: poolSize * 2,
		MaxConnsPerHost:     0,
		IdleConnTimeout:     60 * time.Second,
	}
	pollTr := tr.Clone()
	return &apiClient{
		baseURL: cfg.BaseURL,
		httpClient: &http.Client{
			Timeout:   cfg.Timeout,
			Transport: tr,
		},
		pollClient: &http.Client{
			Timeout:   time.Duration(cfg.PollWaitSeconds+15) * time.Second,
			Transport: pollTr,
		},
	}
}

func (c *apiClient) doJSON(ctx context.Context, client *http.Client, method, path string, headers map[string]string, body any) (int, map[string]any, http.Header, time.Duration, error) {
	var bodyReader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return 0, nil, nil, 0, fmt.Errorf("marshal %s %s: %w", method, path, err)
		}
		bodyReader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, bodyReader)
	if err != nil {
		return 0, nil, nil, 0, fmt.Errorf("build %s %s: %w", method, path, err)
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}

	start := time.Now()
	resp, err := client.Do(req)
	dur := time.Since(start)
	if err != nil {
		return 0, nil, nil, dur, fmt.Errorf("%s %s: %w", method, path, err)
	}
	defer resp.Body.Close()

	rawResp, err := io.ReadAll(resp.Body)
	if err != nil {
		return resp.StatusCode, nil, resp.Header, dur, fmt.Errorf("read %s %s: %w", method, path, err)
	}
	var parsed map[string]any
	if len(bytes.TrimSpace(rawResp)) > 0 {
		_ = json.Unmarshal(rawResp, &parsed)
	}
	return resp.StatusCode, parsed, resp.Header, dur, nil
}

func extractOperatorCookie(hdrs http.Header) string {
	for _, raw := range hdrs.Values("Set-Cookie") {
		parts := strings.Split(raw, ";")
		if len(parts) == 0 {
			continue
		}
		kv := strings.SplitN(strings.TrimSpace(parts[0]), "=", 2)
		if len(kv) != 2 {
			continue
		}
		if (kv[0] == "__Host-agora_interface" || kv[0] == "agora_interface") && kv[1] != "" {
			return kv[1]
		}
	}
	return ""
}

func (c *apiClient) ensureOperatorCookie(ctx context.Context, cfg config) (string, error) {
	status, _, hdrs, _, err := c.doJSON(ctx, c.httpClient, http.MethodPost, "/api/v3/ui/setup",
		map[string]string{"X-Agora-Interface": "1"},
		map[string]any{
			"login":             cfg.AdminLogin,
			"email":             cfg.AdminLogin + "@example.com",
			"display_name":      "Loadtest Admin",
			"organization_name": "Loadtest Org",
			"personal_code":     cfg.AdminCode,
		},
	)
	if err != nil {
		return "", fmt.Errorf("setup request: %w", err)
	}
	if status == http.StatusCreated {
		if ck := extractOperatorCookie(hdrs); ck != "" {
			return ck, nil
		}
	}

	// Instance already initialized (or setup did not set cookie directly): log in.
	status, body, hdrs, _, err := c.doJSON(ctx, c.httpClient, http.MethodPost, "/api/v3/ui/login",
		map[string]string{"X-Agora-Interface": "1"},
		map[string]any{
			"login": cfg.AdminLogin,
			"code":  cfg.AdminCode,
		},
	)
	if err != nil {
		return "", fmt.Errorf("login request: %w", err)
	}
	if status != http.StatusOK {
		return "", fmt.Errorf("login failed: status=%d body=%v", status, body)
	}
	ck := extractOperatorCookie(hdrs)
	if ck == "" {
		return "", errors.New("login succeeded but did not return agora_interface cookie")
	}
	return ck, nil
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
		"Cookie":            "agora_interface=" + opCookie,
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

func formatReportText(r report) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Agora Loadtest Report (%s)\n", r.BaseURL)
	fmt.Fprintf(&b, "  Machines:        %d (%d sessions/machine = %d sessions)\n", r.Machines, r.SessionsPerMachine, r.TotalSessions)
	fmt.Fprintf(&b, "  Threads opened:  %d\n", r.ThreadsOpened)
	fmt.Fprintf(&b, "  Messages sent:   %d / %d (concurrency=%d)\n", r.MessagesSent, r.MessagesTarget, r.Concurrency)
	fmt.Fprintf(&b, "  Long-polls done: %d\n", r.LongPollsCompleted)
	fmt.Fprintf(&b, "  Total requests:  %d (errors=%d, error_rate=%.2f%%)\n", r.TotalRequests, r.Errors, r.ErrorRate*100)
	fmt.Fprintf(&b, "  Duration:        %.2f ms\n", r.DurationMs)
	fmt.Fprintf(&b, "  Throughput:      %.2f req/s (messages: %.2f msg/s)\n", r.ThroughputRPS, r.MessageRPS)
	fmt.Fprintf(&b, "  Message latency: p50=%.3fms  p95=%.3fms  p99=%.3fms  min=%.3fms  max=%.3fms\n",
		r.MessageLatency.P50Ms, r.MessageLatency.P95Ms, r.MessageLatency.P99Ms, r.MessageLatency.MinMs, r.MessageLatency.MaxMs)
	fmt.Fprintf(&b, "  Overall latency: p50=%.3fms  p95=%.3fms  p99=%.3fms  min=%.3fms  max=%.3fms\n",
		r.OverallLatency.P50Ms, r.OverallLatency.P95Ms, r.OverallLatency.P99Ms, r.OverallLatency.MinMs, r.OverallLatency.MaxMs)
	if len(r.SampleErrors) > 0 {
		fmt.Fprintf(&b, "  Sample errors:\n")
		for _, e := range r.SampleErrors {
			fmt.Fprintf(&b, "    - %s\n", e)
		}
	}
	return b.String()
}

func main() {
	cfg, err := parseFlags(os.Args[1:])
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(2)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	rep, err := runLoadTest(ctx, cfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}

	if cfg.Format == "json" {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(rep); err != nil {
			fmt.Fprintf(os.Stderr, "error encoding JSON report: %v\n", err)
			os.Exit(1)
		}
	} else {
		fmt.Print(formatReportText(rep))
	}

	if rep.Errors > 0 || rep.ErrorRate > 0 {
		os.Exit(1)
	}
}
