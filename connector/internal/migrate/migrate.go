// Package migrate implements the one-shot, idempotent workstation migration
// from `~/.agora/` to `~/.odea/` when the Odea binary starts for the first
// time at the legacy `~/.agora/bin/agora(.exe)` path after an auto-update.
//
// Invariants:
//   - `~/.agora/` is NEVER moved, deleted, or modified before validation
//     (other than marking the update canary `ready: true` in `maj.json` so the
//     old rollback guard does not revert the binary mid-migration).
//   - Any failure before the new `odea` service answers `pong` on
//     `~/.odea/run/odea.sock` aborts cleanly without writing `~/.odea/.migrated`,
//     without disabling the old service, and without replacing `agora` on PATH,
//     so the caller continues serving seamlessly from `~/.agora/`.
package migrate

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"agora/connector/internal/machine"
	"agora/connector/internal/state"
)

// MarkerName is the marker written inside `~/.odea/` ONLY after the new Odea
// service has been verified live on `~/.odea/run/odea.sock`.
const MarkerName = ".migrated"

// DefaultReadyTimeout bounds how long Run waits for `~/.odea/run/odea.sock`
// to answer `pong` with the migrated Odea version.
const DefaultReadyTimeout = 20 * time.Second

// Ops configures a migration run. Every side-effecting OS/service action is
// injected so the full migration state machine is tested deterministically on
// Linux, macOS, and Windows.
type Ops struct {
	Home         string
	GOOS         string
	ExePath      string
	Version      string
	BinDir       string // Unix PATH link folder (default `~/.local/bin`)
	ReadyTimeout time.Duration

	MarkCanaryReady          func(legacy state.Paths) error
	AckWindowsHandover       func(legacy state.Paths, version string) error
	InstallOdeaPath          func(binary string) error
	RepairOdeaHooks          func(binary, home, backups string) []string
	InstallOdeaService       func(binary, backups string) error
	WaitOdeaReady            func(odeaSock, wantVersion string, timeout time.Duration) error
	InstallLegacyRefusalStub func(binDir, legacyBinDir, odeaBinDir string) error
	DisableLegacyService     func(home string) error
	Now                      func() time.Time
	Log                      func(string)
}

// MarkerPath returns `<home>/.odea/.migrated`.
func MarkerPath(home, goos string) string {
	return filepath.Join(state.For(home, goos).Folder, MarkerName)
}

// IsRunningFromLegacyAgora reports whether exePath lives inside `<home>/.agora/bin`.
func IsRunningFromLegacyAgora(exePath, home, goos string) bool {
	if strings.TrimSpace(exePath) == "" || strings.TrimSpace(home) == "" {
		return false
	}
	legacyBin := filepath.Clean(state.LegacyAgora(home, goos).Bin)
	exeDir := filepath.Clean(filepath.Dir(exePath))
	if goos == "windows" {
		return strings.EqualFold(exeDir, legacyBin)
	}
	return exeDir == legacyBin
}

// ShouldMigrate reports whether the connector should run the one-shot
// `~/.agora` -> `~/.odea` migration at startup.
func ShouldMigrate(exePath, home, goos string) bool {
	if !IsRunningFromLegacyAgora(exePath, home, goos) {
		return false
	}
	legacy := state.LegacyAgora(home, goos)
	if !legacy.Present() {
		return false
	}
	if _, err := os.Stat(MarkerPath(home, goos)); err == nil {
		return false
	}
	return true
}

// Run executes the idempotent `~/.agora` -> `~/.odea` migration.
// It returns `(true, nil)` only when the new Odea service has been verified
// live and the marker has been written; on any error it returns `(false, err)`
// so the caller keeps serving from `~/.agora/`.
func Run(opts Ops) (bool, error) {
	if opts.Home == "" || opts.ExePath == "" {
		return false, errors.New("migrate: home and executable path are required")
	}
	logf := opts.Log
	if logf == nil {
		logf = func(string) {}
	}
	now := time.Now
	if opts.Now != nil {
		now = opts.Now
	}
	timeout := opts.ReadyTimeout
	if timeout <= 0 {
		timeout = DefaultReadyTimeout
	}

	legacy := state.LegacyAgora(opts.Home, opts.GOOS)
	target := state.For(opts.Home, opts.GOOS)

	// 1. Validate the update canary first so ExecStopPost / AtStartupLock
	//    never roll back while we migrate.
	prepareLegacyCanary(opts, legacy, logf)

	// 2. Copy `~/.agora/` -> `~/.odea/` (never move or modify `~/.agora/`).
	if err := copyLegacyToOdea(opts.ExePath, legacy, target, opts.GOOS); err != nil {
		return false, fmt.Errorf("copy ~/.agora to ~/.odea: %w", err)
	}
	logf("migrate: copied ~/.agora to ~/.odea (source left intact)")

	// 3-4. Update pointers, start Odea service, and verify live `pong`.
	if err := configureAndVerifyOdea(opts, target, timeout, logf); err != nil {
		return false, err
	}

	// 5. Finalize ONLY after the new service is confirmed live.
	if err := finalizeMigration(opts, legacy, target, now, logf); err != nil {
		return false, err
	}
	logf("migrate: handover to odea complete")
	return true, nil
}

func prepareLegacyCanary(opts Ops, legacy state.Paths, logf func(string)) {
	if opts.MarkCanaryReady != nil {
		if err := opts.MarkCanaryReady(legacy); err != nil {
			logf(fmt.Sprintf("migrate: canary mark warning: %v", err))
		}
	}
	if opts.GOOS == "windows" && opts.AckWindowsHandover != nil {
		if err := opts.AckWindowsHandover(legacy, opts.Version); err != nil {
			logf(fmt.Sprintf("migrate: windows handover ack warning: %v", err))
		}
	}
}

func configureAndVerifyOdea(opts Ops, target state.Paths, timeout time.Duration, logf func(string)) error {
	if opts.InstallOdeaPath != nil {
		if err := opts.InstallOdeaPath(target.Binary); err != nil {
			logf(fmt.Sprintf("migrate: PATH pointer warning: %v", err))
		}
	}
	if opts.RepairOdeaHooks != nil {
		for _, line := range opts.RepairOdeaHooks(target.Binary, opts.Home, target.Backups) {
			logf("migrate: " + line)
		}
	}
	if opts.InstallOdeaService == nil {
		return errors.New("migrate: InstallOdeaService callback missing")
	}
	if err := opts.InstallOdeaService(target.Binary, target.Backups); err != nil {
		return fmt.Errorf("install odea service: %w", err)
	}
	if opts.WaitOdeaReady == nil {
		return errors.New("migrate: WaitOdeaReady callback missing")
	}
	if err := opts.WaitOdeaReady(target.Socket, opts.Version, timeout); err != nil {
		return fmt.Errorf("odea service did not become ready on %s: %w", target.Socket, err)
	}
	return nil
}

func finalizeMigration(opts Ops, legacy, target state.Paths, now func() time.Time, logf func(string)) error {
	if err := writeMarker(MarkerPath(opts.Home, opts.GOOS), opts.Version, legacy.Folder, now().UTC()); err != nil {
		return fmt.Errorf("write migration marker: %w", err)
	}
	if opts.InstallLegacyRefusalStub != nil {
		if err := opts.InstallLegacyRefusalStub(opts.BinDir, legacy.Bin, target.Bin); err != nil {
			logf(fmt.Sprintf("migrate: refusal stub warning: %v", err))
		}
	}
	if opts.DisableLegacyService != nil {
		if err := opts.DisableLegacyService(opts.Home); err != nil {
			logf(fmt.Sprintf("migrate: disable legacy service warning: %v", err))
		}
	}
	return nil
}

func copyLegacyToOdea(exePath string, legacy, target state.Paths, goos string) error {
	for _, dir := range []string{target.Folder, target.Bin, target.Run, target.State, filepath.Dir(target.Journal), target.Backups} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	if goos == "windows" {
		_ = machine.ProtectDir(target.Folder)
	}
	if err := copyFileAtomic(exePath, target.Binary, 0o755); err != nil {
		return fmt.Errorf("copy binary: %w", err)
	}
	if machine.IsRegularFile(legacy.Config) {
		if err := copyFileAtomic(legacy.Config, target.Config, 0o600); err != nil {
			return fmt.Errorf("copy config.json: %w", err)
		}
	}
	if tok := legacy.ExistingToken(); machine.IsRegularFile(tok) {
		if err := copyFileAtomic(tok, target.Token, 0o600); err != nil {
			return fmt.Errorf("copy token: %w", err)
		}
	}
	if err := copyTree(legacy.State, target.State, skipStateEntry); err != nil {
		return fmt.Errorf("copy state: %w", err)
	}
	if err := copyTree(legacy.Backups, target.Backups, nil); err != nil {
		return fmt.Errorf("copy backups: %w", err)
	}
	return nil
}

type migrationMarker struct {
	MigratedAt string `json:"migrated_at"`
	Version    string `json:"version"`
	From       string `json:"from"`
}

func writeMarker(path, ver, from string, at time.Time) error {
	raw, err := json.MarshalIndent(migrationMarker{
		MigratedAt: at.Format(time.RFC3339),
		Version:    ver,
		From:       from,
	}, "", "  ")
	if err != nil {
		return err
	}
	return machine.WriteAtomic(path, append(raw, '\n'), 0o600)
}
