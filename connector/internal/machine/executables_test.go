package machine

import (
	"os"
	"path/filepath"
	"testing"
)

func writeProgram(t *testing.T, mode os.FileMode, parts ...string) string {
	t.Helper()
	p := filepath.Join(parts...)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("x"), mode); err != nil {
		t.Fatal(err)
	}
	return p
}

// Windows: a regular file is enough (os.Stat sets no execution bit there);
// elsewhere, the execution bit is required.
func TestExecutableMode(t *testing.T) {
	if !ExecutableMode(0o666, "windows") || !ExecutableMode(0o444, "windows") {
		t.Error("Windows: a regular file is executable")
	}
	if ExecutableMode(0o644, "linux") || ExecutableMode(0o644, "darwin") || !ExecutableMode(0o755, "linux") {
		t.Error("Unix: the execution bit is required")
	}
	if ExecutableMode(os.ModeDir|0o777, "windows") || ExecutableMode(os.ModeDir|0o755, "linux") {
		t.Error("a folder is never executable")
	}
}

func TestKnownExecutableWindows(t *testing.T) {
	home := t.TempDir()
	const name = "agora-test-tool"
	if p := KnownExecutable(home, name, "windows"); p != "" {
		t.Fatalf("nothing installed: %q", p)
	}
	// The extensionless script npm leaves beside its launcher is not one.
	writeProgram(t, 0o755, home, "AppData", "Roaming", "npm", name)
	if p := KnownExecutable(home, name, "windows"); p != "" {
		t.Fatalf("a script without extension: %q", p)
	}
	npm := writeProgram(t, 0o644, home, "AppData", "Roaming", "npm", name+".cmd")
	if p := KnownExecutable(home, name, "windows"); p != npm {
		t.Fatalf("npm: %q, want %q", p, npm)
	}
	native := writeProgram(t, 0o644, home, ".local", "bin", name+".exe")
	if p := KnownExecutable(home, name, "windows"); p != native {
		t.Fatalf("installer: %q, want %q", p, native)
	}
}

func TestKnownExecutableNewestNode(t *testing.T) {
	home := t.TempDir()
	const name = "agora-test-tool"
	writeProgram(t, 0o755, home, ".nvm", "versions", "node", "v9.11.0", "bin", name)
	newest := writeProgram(t, 0o755, home, ".nvm", "versions", "node", "v22.1.0", "bin", name)
	if p := KnownExecutable(home, name, "linux"); p != newest {
		t.Fatalf("nvm: %q, want %q", p, newest)
	}
}

// A tool installed while the service runs is found by the next lookup.
func TestFindExecutableOutsidePath(t *testing.T) {
	const name = "agora-test-tool"
	home := t.TempDir()
	t.Setenv("PATH", t.TempDir())
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if p := FindExecutable(name); p != "" {
		t.Fatalf("nothing installed: %q", p)
	}
	file := name
	if os.PathSeparator == '\\' {
		file += ".exe"
	}
	want := writeProgram(t, 0o755, home, ".local", "bin", file)
	if p := FindExecutable(name); p != want {
		t.Fatalf("%q, want %q", p, want)
	}
}
