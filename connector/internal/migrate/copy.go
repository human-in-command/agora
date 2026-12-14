package migrate

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// skipStateEntry reports whether a file inside `~/.agora/state` (or `etat`)
// is transient runtime state that must NOT be copied to `~/.odea/state`.
func skipStateEntry(name string) bool {
	if name == "connecteur.lock" || name == "maj.json" {
		return true
	}
	if strings.HasSuffix(name, ".sock") {
		return true
	}
	if strings.HasPrefix(name, "v2_") && strings.HasSuffix(name, ".lock") {
		return true
	}
	return false
}

// copyFileAtomic copies src to dst via a temporary file in dst's directory,
// never modifying src. Parent directories are created with dirMode (0700).
func copyFileAtomic(src, dst string, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()

	tmp, err := os.CreateTemp(filepath.Dir(dst), ".odea-migrate-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := io.Copy(tmp, in); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, dst); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// copyTree copies regular files and directories from srcDir to dstDir,
// skipping symlinks and any entry for which skip(name) returns true.
// srcDir is strictly read-only.
func copyTree(srcDir, dstDir string, skip func(name string) bool) error {
	st, err := os.Stat(srcDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if !st.IsDir() {
		return nil
	}
	if err := os.MkdirAll(dstDir, 0o700); err != nil {
		return err
	}
	return filepath.WalkDir(srcDir, func(path string, d fs.DirEntry, walkErr error) error {
		return copyWalkEntry(srcDir, dstDir, path, d, walkErr, skip)
	})
}

func copyWalkEntry(srcDir, dstDir, path string, d fs.DirEntry, walkErr error, skip func(name string) bool) error {
	if walkErr != nil {
		return walkErr
	}
	rel, err := filepath.Rel(srcDir, path)
	if err != nil || rel == "." {
		return nil
	}
	if skip != nil && skip(d.Name()) {
		if d.IsDir() {
			return filepath.SkipDir
		}
		return nil
	}
	if d.Type()&os.ModeSymlink != 0 {
		return nil
	}
	target := filepath.Join(dstDir, rel)
	if d.IsDir() {
		return os.MkdirAll(target, 0o700)
	}
	if !d.Type().IsRegular() {
		return nil
	}
	if err := copyFileAtomic(path, target, fileModeForEntry(d)); err != nil {
		return fmt.Errorf("copy %s: %w", rel, err)
	}
	return nil
}

func fileModeForEntry(d fs.DirEntry) os.FileMode {
	info, err := d.Info()
	if err != nil {
		return 0o600
	}
	if mode := info.Mode().Perm() & 0o700; mode != 0 {
		return mode
	}
	return 0o600
}
