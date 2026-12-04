package machine

// Atomic write and dated backup — a single common utility (there were 3
// identical copies: here, `installation` and `hooks`, plus a variant without
// mode in `delivery` and `update`); `installation` and `hooks` can both depend
// on `machine` without a cycle, so it lives here.

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"agora/connector/internal/config"
)

// horodatage: the suffix of backups (the machine's local time). timestampFormat:
// the suffix of backups (the machine's local time).
var timestampFormat = func() string { return time.Now().Format("20060102-150405") }

// ecrireAtomique: writes through a temporary file in the same folder, then
// renames (never a half written file). WriteAtomic: writes through a
// temporary file in the same folder, then renames (never a half written
// file).
func WriteAtomic(path string, body []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	// A unique name per write, not only per process: two concurrent writes
	// of the same file within one connector stole each other's temporary
	// file ("chmod …tmp: no such file", Gemini state lost once).
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	if _, err := f.Write(body); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Chmod(tmp, mode); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}

// Copy: copies a file (mode kept), atomically.
func Copy(src, dst string) error {
	st, err := os.Stat(src)
	if err != nil {
		return err
	}
	b, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return WriteAtomic(dst, b, st.Mode().Perm())
}

// sauvegarder: a dated copy of `chemin` in `dossier` (never overwritten);
// returns its path. Backup: a dated copy of `chemin` in `dossier`
// (never overwritten); returns its path.
func Backup(path, folder string) (string, error) {
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return "", err
	}
	base := strings.TrimPrefix(filepath.Base(path), ".")
	if p := filepath.Base(filepath.Dir(path)); p != "" && p != "." && p != "/" {
		base = strings.TrimPrefix(p, ".") + "-" + base
	}
	dst := filepath.Join(folder, base+"."+timestampFormat())
	for n := 2; ; n++ {
		if _, err := os.Lstat(dst); os.IsNotExist(err) {
			break
		}
		dst = filepath.Join(folder, fmt.Sprintf("%s.%s-%d", base, timestampFormat(), n))
	}
	return dst, Copy(path, dst)
}

// writeIfChanged: writes `texte` if it differs (backup of the old one);
// returns true if the file changed.
func writeIfChanged(path, text, backups string, mode os.FileMode) (bool, error) {
	if b, err := os.ReadFile(path); err == nil {
		if string(b) == text {
			return false, nil
		}
		if _, err := Backup(path, backups); err != nil {
			return false, err
		}
	}
	return true, WriteAtomic(path, []byte(text), mode)
}

// Exists: the path exists (file, folder or link), in the sense of `os.Lstat`
// (never followed) — distinct from IsRegularFile (os.Stat, regular only,
// follows links).
func Exists(p string) bool { _, err := os.Lstat(p); return err == nil }

// WithoutActivation: AGORA_SANS_SYSTEMCTL=1 (no service manager called:
// systemctl, launchctl, schtasks; only the declaration file is written).
func WithoutActivation() bool { return config.Read().NoSystemctl }
