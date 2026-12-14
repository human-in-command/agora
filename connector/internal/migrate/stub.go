package migrate

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// RefusalStubUnix is installed in place of the legacy `~/.local/bin/agora`
// symlink once the Odea service is confirmed live. Per ADR 0001 it is NOT an
// alias: it refuses with exit 127 and points the caller to `odea`.
const RefusalStubUnix = "#!/bin/sh\n" +
	"# Installed by Odea migration (ADR 0001: explicit refusal, no compatibility alias).\n" +
	"echo \"agora has been renamed to odea — run: odea $*\" >&2\n" +
	"exit 127\n"

// RefusalStubWindows is placed in `~/.odea/bin/agora.cmd` on Windows so any
// lingering `agora ...` invocation fails explicitly with exit code 127 without
// modifying `~/.agora/bin/agora.exe` (kept intact for rollback).
const RefusalStubWindows = "@echo off\r\n" +
	"echo agora has been renamed to odea -- run: odea %* 1>&2\r\n" +
	"exit /b 127\r\n"

func isLegacyAgoraSymlinkTarget(target string) bool {
	base := filepath.Base(target)
	if (base == "agora" || base == "agora.exe") && strings.Contains(filepath.Base(filepath.Dir(target)), "agora") {
		return true
	}
	return strings.Contains(target, filepath.Join(".agora", "bin"))
}

// InstallUnixRefusalStub replaces `<binDir>/agora` with RefusalStubUnix ONLY
// when `<binDir>/agora` is a symlink pointing to an Agora binary (or already
// our refusal stub). An unrelated program is never touched.
func InstallUnixRefusalStub(binDir string) error {
	if strings.TrimSpace(binDir) == "" {
		return nil
	}
	p := filepath.Join(binDir, "agora")
	st, err := os.Lstat(p)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if st.Mode()&os.ModeSymlink != 0 {
		target, err := os.Readlink(p)
		if err != nil {
			return err
		}
		if !isLegacyAgoraSymlinkTarget(target) {
			return nil
		}
		if err := os.Remove(p); err != nil {
			return err
		}
	} else {
		raw, err := os.ReadFile(p)
		if err != nil || !strings.Contains(string(raw), "agora has been renamed to odea") {
			return nil
		}
	}
	tmp, err := os.CreateTemp(binDir, ".agora-stub-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if _, err := tmp.WriteString(RefusalStubUnix); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Chmod(0o755); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, p); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("replace %s with refusal stub: %w", p, err)
	}
	return nil
}

// InstallWindowsRefusalStub writes `<odeaBinDir>\agora.cmd` with
// RefusalStubWindows, leaving `%USERPROFILE%\.agora` completely untouched.
func InstallWindowsRefusalStub(odeaBinDir string) error {
	if strings.TrimSpace(odeaBinDir) == "" {
		return nil
	}
	if err := os.MkdirAll(odeaBinDir, 0o700); err != nil {
		return err
	}
	p := filepath.Join(odeaBinDir, "agora.cmd")
	tmp, err := os.CreateTemp(odeaBinDir, ".agora-stub-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if _, err := tmp.WriteString(RefusalStubWindows); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, p); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("write %s: %w", p, err)
	}
	return nil
}
