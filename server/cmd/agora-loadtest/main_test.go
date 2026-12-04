package main

import (
	"testing"
	"time"
)

func TestParseFlagsDefaultsAndValidation(t *testing.T) {
	cfg, err := parseFlags(nil)
	if err != nil {
		t.Fatalf("parseFlags(nil) unexpected error: %v", err)
	}
	if cfg.BaseURL != "http://127.0.0.1:8080" {
		t.Fatalf("BaseURL = %q, want http://127.0.0.1:8080", cfg.BaseURL)
	}
	if cfg.Machines != 10 || cfg.SessionsPerMachine != 5 || cfg.Messages != 200 || cfg.Concurrency != 20 {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
	if cfg.Format != "text" {
		t.Fatalf("Format = %q, want text", cfg.Format)
	}

	custom, err := parseFlags([]string{
		"--base-url=http://127.0.0.1:9999/",
		"--machines=20",
		"--sessions-per-machine=5",
		"--messages=500",
		"--concurrency=32",
		"--format=json",
		"--poll-wait=3",
	})
	if err != nil {
		t.Fatalf("parseFlags(custom) unexpected error: %v", err)
	}
	if custom.BaseURL != "http://127.0.0.1:9999" {
		t.Fatalf("BaseURL trailing slash not trimmed: %q", custom.BaseURL)
	}
	if custom.Machines != 20 || custom.SessionsPerMachine != 5 || custom.Messages != 500 || custom.Concurrency != 32 {
		t.Fatalf("unexpected custom values: %+v", custom)
	}
	if custom.Format != "json" || custom.PollWaitSeconds != 3 {
		t.Fatalf("unexpected format/pollWait: %+v", custom)
	}

	badCases := [][]string{
		{"--base-url="},
		{"--machines=0"},
		{"--sessions-per-machine=0"},
		{"--machines=1", "--sessions-per-machine=1"},
		{"--messages=0"},
		{"--concurrency=0"},
		{"--poll-wait=0"},
		{"--poll-wait=60"},
		{"--format=yaml"},
		{"--timeout=0s"},
	}
	for _, tc := range badCases {
		if _, err := parseFlags(tc); err == nil {
			t.Errorf("parseFlags(%v) expected error, got nil", tc)
		}
	}
}

func TestComputeLatencyStatsAndPercentiles(t *testing.T) {
	empty := computeLatencyStats(nil)
	if empty.Count != 0 || empty.P50Ms != 0 || empty.P99Ms != 0 {
		t.Fatalf("expected zero stats for empty input, got %+v", empty)
	}

	// 100 unsorted samples: 1ms..100ms
	samples := make([]time.Duration, 100)
	for i := 0; i < 100; i++ {
		samples[i] = time.Duration(100-i) * time.Millisecond
	}
	st := computeLatencyStats(samples)
	if st.Count != 100 {
		t.Fatalf("Count = %d, want 100", st.Count)
	}
	if st.MinMs != 1 {
		t.Fatalf("MinMs = %v, want 1", st.MinMs)
	}
	if st.P50Ms != 50 {
		t.Fatalf("P50Ms = %v, want 50", st.P50Ms)
	}
	if st.P95Ms != 95 {
		t.Fatalf("P95Ms = %v, want 95", st.P95Ms)
	}
	if st.P99Ms != 99 {
		t.Fatalf("P99Ms = %v, want 99", st.P99Ms)
	}
	if st.MaxMs != 100 {
		t.Fatalf("MaxMs = %v, want 100", st.MaxMs)
	}
	if st.MeanMs != 50.5 {
		t.Fatalf("MeanMs = %v, want 50.5", st.MeanMs)
	}
}
