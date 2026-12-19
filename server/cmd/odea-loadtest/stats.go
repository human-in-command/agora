package main

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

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

func formatReportText(r report) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Odea Loadtest Report (%s)\n", r.BaseURL)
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

// buildReport assembles the final report from the recorder and the phase counts.
func buildReport(cfg config, rec *recorder, machines, sessions, threads int, totalDur, msgPhaseDur time.Duration) report {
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
		Machines:           machines,
		SessionsPerMachine: cfg.SessionsPerMachine,
		TotalSessions:      sessions,
		ThreadsOpened:      threads,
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
	}
}
