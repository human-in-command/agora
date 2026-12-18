package mcpconf

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// ExcludeGitPath adds relPath (for example `.cursor/mcp.json`) to the common
// repository's `.git/info/exclude` (a worktree shares that of its main repo).
func ExcludeGitPath(folder, relPath string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "-C", folder, "rev-parse", "--path-format=absolute", "--git-common-dir")
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
	out, err := cmd.Output()
	if err != nil {
		return err
	}
	common := strings.TrimSpace(string(out))
	if common == "" || !filepath.IsAbs(common) {
		return errors.New("git project not found")
	}
	info := filepath.Join(common, "info")
	path := filepath.Join(info, "exclude")
	if IsSymlink(info) || IsSymlink(path) {
		return errors.New("symlink")
	}
	if err := os.MkdirAll(info, 0o755); err != nil {
		return err
	}
	current, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if wholeLine(current, relPath) {
		return nil
	}
	var buf bytes.Buffer
	if len(current) > 0 && !bytes.HasSuffix(current, []byte("\n")) {
		buf.WriteByte('\n')
	}
	buf.WriteString("# odea\n" + relPath + "\n")
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, err = f.Write(buf.Bytes())
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

func wholeLine(b []byte, line string) bool {
	for _, l := range bytes.Split(b, []byte("\n")) {
		if string(bytes.TrimSpace(l)) == line {
			return true
		}
	}
	return false
}

// FilePresent reports whether path exists and is not a directory.
func FilePresent(path string) bool {
	fi, err := os.Lstat(path)
	return err == nil && !fi.IsDir()
}

// IsSymlink reports whether path is a symbolic link.
func IsSymlink(path string) bool {
	fi, err := os.Lstat(path)
	return err == nil && fi.Mode()&os.ModeSymlink != 0
}

// ReadObject reads a JSON object from path, bounded by MaxFileSize.
func ReadObject(path string) (map[string]any, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if len(b) > MaxFileSize {
		return nil, errors.New("too large")
	}
	var m map[string]any
	if json.Unmarshal(b, &m) != nil || m == nil {
		return nil, errors.New("unreadable")
	}
	return m, nil
}

// WriteObject atomically writes v as indented JSON with mode 0600.
func WriteObject(path string, v any) error {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return err
	}
	tmp := fmt.Sprintf("%s.%d.tmp", path, os.Getpid())
	if err := os.WriteFile(tmp, buf.Bytes(), 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}
