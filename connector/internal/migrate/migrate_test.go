package migrate

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"agora/connector/internal/hooks"
	"agora/connector/internal/machine"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/state"
	"agora/connector/internal/tools/gemini"
)

func TestIsRunningFromLegacyAgora(t *testing.T) {
	if !IsRunningFromLegacyAgora("/home/alice/.agora/bin/agora", "/home/alice", "linux") {
		t.Fatal("expected Linux legacy path to match")
	}
	if IsRunningFromLegacyAgora("/home/alice/.odea/bin/odea", "/home/alice", "linux") {
		t.Fatal("expected Odea path not to match legacy")
	}
	if !IsRunningFromLegacyAgora(filepath.Join("C:", "Users", "Alice", ".agora", "bin", "agora.exe"), filepath.Join("C:", "Users", "Alice"), "windows") {
		t.Fatal("expected Windows legacy path to match")
	}
}

func seedLegacyAgora(t *testing.T, home string) (state.Paths, string) {
	t.Helper()
	legacy := state.LegacyAgora(home, runtime.GOOS)
	// Use legacy French directories (`etat`, `jeton`, `sauvegardes`) to test
	// older hosts as well as canonical layouts.
	etatDir := filepath.Join(legacy.Folder, "etat")
	sauvDir := filepath.Join(legacy.Folder, "sauvegardes")
	for _, d := range []string{legacy.Bin, legacy.Run, etatDir, filepath.Join(etatDir, "off"), sauvDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(legacy.Binary, []byte("#!/bin/sh\necho odea-binary\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacy.Config, []byte(`{"url":"https://odea.example.com"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacy.LegacyToken, []byte("secret-machine-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(etatDir, "livraisons.json"), []byte(`{"61":{"after":"10"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(etatDir, "off", "sess-1"), []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Transient files that must NOT be copied to ~/.odea/state:
	for _, skip := range []string{"connecteur.lock", "maj.json", "relay.sock", "v2_claude.lock"} {
		if err := os.WriteFile(filepath.Join(etatDir, skip), []byte("transient"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(sauvDir, "old.bak"), []byte("bak"), 0o600); err != nil {
		t.Fatal(err)
	}
	return state.LegacyAgora(home, runtime.GOOS), legacy.Binary
}

func TestRunMigrationSuccessPreservesLegacyAgora(t *testing.T) {
	home := t.TempDir()
	legacy, exePath := seedLegacyAgora(t, home)
	binDir := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}

	if !ShouldMigrate(exePath, home, runtime.GOOS) {
		t.Fatal("ShouldMigrate = false before migration, want true")
	}

	var canaryMarked, pathInstalled, hooksRepaired, svcInstalled, readyChecked, stubInstalled, legacyDisabled bool
	migrated, err := Run(Ops{
		Home:         home,
		GOOS:         runtime.GOOS,
		ExePath:      exePath,
		Version:      "0.4.0",
		BinDir:       binDir,
		ReadyTimeout: time.Second,
		Now:          func() time.Time { return time.Date(2026, 12, 14, 22, 0, 0, 0, time.UTC) },
		MarkCanaryReady: func(l state.Paths) error {
			canaryMarked = true
			if l.Folder != legacy.Folder {
				t.Errorf("canary called on %q, want %q", l.Folder, legacy.Folder)
			}
			return nil
		},
		AckWindowsHandover: func(state.Paths, string) error { return nil },
		InstallOdeaPath: func(bin string) error {
			pathInstalled = true
			if !strings.HasSuffix(filepath.ToSlash(bin), "/.odea/bin/"+filepath.Base(state.For(home, runtime.GOOS).Binary)) {
				t.Errorf("unexpected target binary for PATH: %q", bin)
			}
			return nil
		},
		RepairOdeaHooks: func(bin, h, backups string) []string {
			hooksRepaired = true
			return []string{"hooks repaired"}
		},
		InstallOdeaService: func(bin, backups string) error {
			svcInstalled = true
			return nil
		},
		WaitOdeaReady: func(sock, ver string, _ time.Duration) error {
			readyChecked = true
			if ver != "0.4.0" {
				t.Errorf("wantVersion = %q, want 0.4.0", ver)
			}
			return nil
		},
		InstallLegacyRefusalStub: func(bd, _, _ string) error {
			stubInstalled = true
			return nil
		},
		DisableLegacyService: func(string) error {
			legacyDisabled = true
			return nil
		},
	})
	if err != nil || !migrated {
		t.Fatalf("Run() = (%v, %v), want (true, nil)", migrated, err)
	}
	if !canaryMarked || !pathInstalled || !hooksRepaired || !svcInstalled || !readyChecked || !stubInstalled || !legacyDisabled {
		t.Fatalf("missing step: canary=%v path=%v hooks=%v svc=%v ready=%v stub=%v disable=%v",
			canaryMarked, pathInstalled, hooksRepaired, svcInstalled, readyChecked, stubInstalled, legacyDisabled)
	}

	target := state.For(home, runtime.GOOS)
	// Verify copied files exist in ~/.odea
	for _, mustExist := range []string{
		target.Binary,
		target.Config,
		target.Token,
		filepath.Join(target.State, "livraisons.json"),
		filepath.Join(target.State, "off", "sess-1"),
		filepath.Join(target.Backups, "old.bak"),
		MarkerPath(home, runtime.GOOS),
	} {
		if _, err := os.Stat(mustExist); err != nil {
			t.Errorf("expected migrated file %s: %v", mustExist, err)
		}
	}
	// Verify transient runtime files were skipped
	for _, mustSkip := range []string{"connecteur.lock", "maj.json", "relay.sock", "v2_claude.lock"} {
		if _, err := os.Stat(filepath.Join(target.State, mustSkip)); !os.IsNotExist(err) {
			t.Errorf("transient state file %s should not have been copied", mustSkip)
		}
	}
	// Verify ~/.agora remains completely intact for rollback
	for _, legacyFile := range []string{legacy.Binary, legacy.Config, legacy.LegacyToken} {
		if _, err := os.Stat(legacyFile); err != nil {
			t.Errorf("legacy file %s must remain intact: %v", legacyFile, err)
		}
	}
	// Verify idempotency: marker prevents re-running migration
	if ShouldMigrate(exePath, home, runtime.GOOS) {
		t.Fatal("ShouldMigrate = true after marker written, want false")
	}
}

func TestRunMigrationFailureKeepsOldServiceRunning(t *testing.T) {
	home := t.TempDir()
	legacy, exePath := seedLegacyAgora(t, home)

	var stubInstalled, legacyDisabled bool
	migrated, err := Run(Ops{
		Home:               home,
		GOOS:               runtime.GOOS,
		ExePath:            exePath,
		Version:            "0.4.0",
		ReadyTimeout:       time.Second,
		MarkCanaryReady:    func(state.Paths) error { return nil },
		InstallOdeaPath:    func(string) error { return nil },
		RepairOdeaHooks:    func(string, string, string) []string { return nil },
		InstallOdeaService: func(string, string) error { return nil },
		WaitOdeaReady:      func(string, string, time.Duration) error { return errors.New("socket timeout") },
		InstallLegacyRefusalStub: func(string, string, string) error {
			stubInstalled = true
			return nil
		},
		DisableLegacyService: func(string) error {
			legacyDisabled = true
			return nil
		},
	})
	if migrated || err == nil {
		t.Fatalf("Run() = (%v, %v), want (false, error)", migrated, err)
	}
	if stubInstalled {
		t.Fatal("refusal stub must NOT be installed on migration failure")
	}
	if legacyDisabled {
		t.Fatal("legacy service must NOT be disabled on migration failure")
	}
	if _, err := os.Stat(MarkerPath(home, runtime.GOOS)); !os.IsNotExist(err) {
		t.Fatal("migration marker must NOT be written on failure")
	}
	if _, err := os.Stat(legacy.Binary); err != nil {
		t.Fatalf("legacy binary must remain intact: %v", err)
	}
}

func TestUnixRefusalStubRespectsForeignBinary(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX symlink test")
	}
	tmp := t.TempDir()
	binDir := filepath.Join(tmp, "bin")
	legacyBin := filepath.Join(tmp, ".agora", "bin", "agora")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(legacyBin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacyBin, []byte("bin"), 0o755); err != nil {
		t.Fatal(err)
	}

	// 1. Symlink pointing into ~/.agora/bin/agora -> replaced with refusal stub
	linkPath := filepath.Join(binDir, "agora")
	if err := os.Symlink(legacyBin, linkPath); err != nil {
		t.Fatal(err)
	}
	if err := InstallUnixRefusalStub(binDir); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(linkPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got), "exit 127") || !strings.Contains(string(got), "renamed to odea") {
		t.Fatalf("unexpected stub content: %q", string(got))
	}

	// 2. Foreign binary -> untouched
	foreignDir := filepath.Join(tmp, "foreign")
	if err := os.MkdirAll(foreignDir, 0o755); err != nil {
		t.Fatal(err)
	}
	foreignPath := filepath.Join(foreignDir, "agora")
	if err := os.WriteFile(foreignPath, []byte("unrelated user tool"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := InstallUnixRefusalStub(foreignDir); err != nil {
		t.Fatal(err)
	}
	still, _ := os.ReadFile(foreignPath)
	if string(still) != "unrelated user tool" {
		t.Fatalf("foreign binary was modified: %q", string(still))
	}
}

func TestWindowsRefusalStubLeavesLegacyFolderUntouched(t *testing.T) {
	odeaBin := filepath.Join(t.TempDir(), ".odea", "bin")
	if err := InstallWindowsRefusalStub(odeaBin); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(odeaBin, "agora.cmd"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "exit /b 127") || !strings.Contains(string(raw), "renamed to odea") {
		t.Fatalf("unexpected Windows stub: %q", string(raw))
	}
}

func TestLegacyHookRecognitionAndGeminiCleanup(t *testing.T) {
	if !hooks.IsOurs("/home/u/.agora/bin/agora shim claude stop") {
		t.Fatal("hooks.IsOurs must recognize legacy .agora/bin/agora hooks")
	}
	if !hooks.IsOurs("/home/u/.odea/bin/odea shim claude stop") {
		t.Fatal("hooks.IsOurs must recognize .odea/bin/odea hooks")
	}

	// Verify Gemini Install writes "odea" and removes empty legacy "agora" batch.
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	cfgDir := filepath.Join(home, ".gemini", "config")
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	oldHooks := `{"agora":{"PreToolUse":[{"hooks":[{"type":"command","command":"/home/u/.agora/bin/agora shim gemini avant-outil"}]}]},"custom":{"Stop":[]}}` + "\n"
	hooksPath := filepath.Join(cfgDir, "hooks.json")
	if err := os.WriteFile(hooksPath, []byte(oldHooks), 0o600); err != nil {
		t.Fatal(err)
	}
	ag := gemini.New(machine.LocalePath(), nil, nil)
	if _, err := ag.Install(filepath.Join(home, ".odea", "bin", "odea")); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(hooksPath)
	if err != nil {
		t.Fatal(err)
	}
	v, err := pyjson.Load(raw)
	if err != nil {
		t.Fatal(err)
	}
	root := pyjson.Obj(v)
	if !root.Has("odea") {
		t.Fatalf("expected 'odea' hooks batch in %s", string(raw))
	}
	if root.Has("agora") {
		t.Fatalf("legacy empty 'agora' batch should have been removed from %s", string(raw))
	}
	if !root.Has("custom") {
		t.Fatalf("unrelated user 'custom' batch must be preserved in %s", string(raw))
	}
}
