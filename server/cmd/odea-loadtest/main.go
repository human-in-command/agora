// Command odea-loadtest runs an end-to-end HTTP load benchmark against an
// Odea v3 server: it bootstraps or logs in as an operator, enrolls machines,
// declares sessions, opens threads, maintains active connector action
// long-polls, sends concurrent messages, and prints throughput, error rate,
// and p50/p95/p99 latencies.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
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

func parseFlags(args []string) (config, error) {
	fs := flag.NewFlagSet("odea-loadtest", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	baseURL := fs.String("base-url", "http://127.0.0.1:8080", "target Odea server base URL")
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
