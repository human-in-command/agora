// Command odea-server is the composition root for the Odea Go server.
// It parses startup configuration, initializes structured JSON logging,
// connects PostgreSQL (and Valkey in cluster profile), runs optional
// migrations, exposes the HTTP /api/v3/ API and/or background worker loop,
// and shuts down gracefully on SIGINT or SIGTERM.
package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"runtime/debug"
	"strings"
	"syscall"
	_ "time/tzdata" // zone data for hosts and images that ship none

	"agora/server/internal/adapters/httpapi"
	"agora/server/internal/ports"
)

// ServerVersion is overridden at build time via -ldflags "-X main.ServerVersion=...".
var ServerVersion = "dev"

// ServerCommit is overridden at build time via -ldflags "-X main.ServerCommit=...".
var ServerCommit = ""

func resolveBuildVersion(override string) string {
	if v := strings.TrimSpace(override); v != "" {
		return v
	}
	return "dev"
}

func resolveBuildCommit(override string) string {
	if c := strings.TrimSpace(override); c != "" {
		return c
	}
	if bi, ok := debug.ReadBuildInfo(); ok && bi != nil {
		for _, s := range bi.Settings {
			if s.Key == "vcs.revision" {
				rev := strings.TrimSpace(s.Value)
				if rev != "" {
					if len(rev) > 12 {
						return rev[:12]
					}
					return rev
				}
			}
		}
	}
	return "dev"
}

type healthPayload struct {
	Status     string `json:"status"`
	ServerTime string `json:"server_time"`
	Version    string `json:"version"`
	Commit     string `json:"commit"`
	DeepCheck  bool   `json:"deep_check"`
}

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level: slog.LevelInfo,
	}))

	cfg, err := parseConfig(os.Args[1:], os.Getenv)
	if err != nil {
		logger.Error("invalid server configuration", slog.String("error", err.Error()))
		os.Exit(2)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	if err := run(ctx, cfg, ports.RealClock{}, logger, nil); err != nil {
		logger.Error("odea-server exited with error", slog.String("error", err.Error()))
		os.Exit(1)
	}
}

// newHandler builds a minimal health-only router when no database is wired
// (used by lightweight unit tests).
func newHandler(clk ports.Clock) http.Handler {
	return httpapi.NewRouter(httpapi.Dependencies{
		Version: resolveBuildVersion(ServerVersion),
		Commit:  resolveBuildCommit(ServerCommit),
		Clock:   clk,
	})
}
