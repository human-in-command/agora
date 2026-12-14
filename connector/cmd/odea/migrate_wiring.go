package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"agora/connector/internal/config"
	"agora/connector/internal/connector"
	"agora/connector/internal/contract"
	"agora/connector/internal/grammar"
	"agora/connector/internal/installation"
	"agora/connector/internal/local"
	"agora/connector/internal/machine"
	"agora/connector/internal/migrate"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/state"
	"agora/connector/internal/tools"
	"agora/connector/internal/update"
	"agora/connector/internal/version"
)

// maybeMigrateFromLegacy checks whether `odea connector` was just started from
// `~/.agora/bin/agora(.exe)` after an auto-update and performs the one-shot
// `~/.agora` -> `~/.odea` migration.
//
// Returns `(true, 0, nil)` when the new Odea service is confirmed live and the
// caller should exit cleanly. On failure (or when already serving from legacy
// fallback), returns `(false, 0, &legacyPaths)` so `primeConnector` keeps
// serving seamlessly from `~/.agora/` without leaving the workstation silent.
func maybeMigrateFromLegacy(m contract.Machine, o connectorOptions) (handled bool, exitCode int, legacyFallback *state.Paths) {
	if o.one || o.config != "" {
		return false, 0, nil
	}
	exe, err := os.Executable()
	if err != nil {
		return false, 0, nil
	}
	home := machine.PersonalFolder()
	if !migrate.IsRunningFromLegacyAgora(exe, home, runtime.GOOS) {
		return false, 0, nil
	}
	legacy := state.LegacyAgora(home, runtime.GOOS)
	if !migrate.ShouldMigrate(exe, home, runtime.GOOS) {
		// Marker exists or ~/.agora absent while still invoked from ~/.agora/bin.
		if legacy.Present() {
			return false, 0, &legacy
		}
		return false, 0, nil
	}
	logf := func(msg string) {
		_, _ = fmt.Fprintln(os.Stderr, time.Now().Format("2006-01-02T15:04:05")+" odea-connector: "+msg)
	}
	binDir := config.Read().BinDir
	if binDir == "" {
		binDir = filepath.Join(home, ".local", "bin")
	}
	ok, err := migrate.Run(migrate.Ops{
		Home:         home,
		GOOS:         runtime.GOOS,
		ExePath:      exe,
		Version:      version.Version,
		BinDir:       binDir,
		ReadyTimeout: migrate.DefaultReadyTimeout,
		Log:          logf,
		MarkCanaryReady: func(l state.Paths) error {
			return update.MarkReady(l)
		},
		AckWindowsHandover: func(l state.Paths, ver string) error {
			return ackLegacySocketOnce(m, l.Socket, ver)
		},
		InstallOdeaPath: func(binary string) error {
			ptr := m.PointerPath()
			if ptr == nil {
				return nil
			}
			_, err := ptr.Install(binary)
			return err
		},
		RepairOdeaHooks: func(binary, h, backups string) []string {
			return repairAllHooksForMigration(m, binary, h, backups, logf)
		},
		InstallOdeaService: func(binary, backups string) error {
			svc := m.Service()
			if svc == nil {
				return fmt.Errorf("no service manager on %s", runtime.GOOS)
			}
			_, err := svc.Install(binary, backups, true)
			return err
		},
		WaitOdeaReady: func(odeaSock, wantVer string, timeout time.Duration) error {
			return waitSocketVersion(m, odeaSock, wantVer, timeout)
		},
		InstallLegacyRefusalStub: func(bd, _, odeaBin string) error {
			if runtime.GOOS == "windows" {
				return migrate.InstallWindowsRefusalStub(odeaBin)
			}
			return migrate.InstallUnixRefusalStub(bd)
		},
		DisableLegacyService: migrate.DisableLegacyServiceDetached,
	})
	if ok && err == nil {
		return true, 0, nil
	}
	logf(fmt.Sprintf("migration to ~/.odea failed (%v): continuing to serve from ~/.agora", err))
	return false, 0, &legacy
}

func localProtocolVersion() int {
	if g, err := grammar.Embedded(); err == nil && g != nil && g.Protocol > 0 {
		return g.Protocol
	}
	return 2
}

func waitSocketVersion(m contract.Machine, sock, wantVer string, timeout time.Duration) error {
	proto := localProtocolVersion()
	deadline := time.Now().Add(timeout)
	for {
		rep, err := local.SendCompat(m, sock, map[string]any{"v": proto, "command": "ping"}, local.Limits{Timeout: 2 * time.Second, MaxReply: 1 << 20})
		if err == nil && rep != nil {
			if got := update.PingVersion(map[string]any(rep)); wantVer == "" || got == wantVer {
				return nil
			}
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("timeout waiting for odea %s on %s", wantVer, sock)
		}
		time.Sleep(250 * time.Millisecond)
	}
}

func ackLegacySocketOnce(m contract.Machine, legacySock, ver string) error {
	if runtime.GOOS != "windows" {
		return nil
	}
	proto := localProtocolVersion()
	done := make(chan struct{}, 1)
	srv := &local.Server{
		Address:  legacySock,
		Machine:  m,
		Protocol: proto,
		Handle: func(_ any, _ int, _ bool) *pyjson.Object {
			select {
			case done <- struct{}{}:
			default:
			}
			return pyjson.O("v", proto, "code", 0, "output", "pong", "version", ver)
		},
	}
	if err := srv.Start(); err != nil {
		return nil // socket already closed or held by legacy process; non-fatal
	}
	defer srv.Stop()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
	}
	return nil
}

func repairAllHooksForMigration(m contract.Machine, binary, home, backups string, logf func(string)) []string {
	var lines []string
	conf, _ := connector.ReadConf(state.For(home, runtime.GOOS).Config)
	for _, t := range tools.All(m, conf, logf) {
		h, ok := t.(contract.Hooks)
		if !ok {
			continue
		}
		before, err := h.Verify()
		if err != nil || before == "in place" || before == "none (tool not wired)" || strings.HasSuffix(before, " missing") {
			continue
		}
		if l, err := h.Install(binary); err != nil {
			lines = append(lines, fmt.Sprintf("hooks %s: %v", t.Name(), err))
		} else {
			lines = append(lines, l)
		}
	}
	// Ensure cursor-agent has Shell(odea) when ~/.cursor/cli-config.json already exists.
	cliCfg := installation.CLIConfigPath(home, runtime.GOOS)
	if machine.IsRegularFile(cliCfg) {
		if l, err := installation.MergeCLIPermission(cliCfg, backups); err != nil {
			lines = append(lines, fmt.Sprintf("cursor permission: %v", err))
		} else if l != "" {
			lines = append(lines, l)
		}
	}
	return lines
}

// activeConnectorPaths returns the legacy ~/.agora paths when falling back
// from a failed migration, otherwise the canonical ~/.odea paths.
func activeConnectorPaths(legacy *state.Paths) state.Paths {
	if legacy != nil {
		return *legacy
	}
	ch, _ := state.Here()
	return ch
}

// applyLegacyFallbackEnv points the current process's connector configuration
// to `~/.agora/` when automatic migration failed, so the old service keeps
// running without dropping sessions.
func applyLegacyFallbackEnv(legacy state.Paths) {
	if os.Getenv("ODEA_POSTE_CONFIG") == "" {
		_ = os.Setenv("ODEA_POSTE_CONFIG", legacy.Config)
	}
	if os.Getenv("ODEA_TOKEN_FILE") == "" {
		_ = os.Setenv("ODEA_TOKEN_FILE", legacy.ExistingToken())
	}
	if os.Getenv("ODEA_SOCKET") == "" {
		_ = os.Setenv("ODEA_SOCKET", legacy.Socket)
	}
}
