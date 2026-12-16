package claude

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"agora/connector/internal/contract"
)

// oversizedLaunchBench wires a Claude whose CLI is simulated and whose folder is
// an approved repository; the first CLI call is the `--bg` launch.
func oversizedLaunchBench(t *testing.T) (*Claude, *simulatedCLI, contract.Launch) {
	t.Helper()
	b := newBench(t)
	trialCheckedRepo(b.c)
	cli := &simulatedCLI{}
	b.c.runCmd = cli.execute
	writeConfig(t, configBefore) // throwaway HOME so the folder approval succeeds
	cli.response = func(cmd []string) (int, string) {
		if len(cmd) > 1 && cmd[1] == "agents" {
			return 0, `[{"id": "` + bgJob + `", "sessionId": "` + bgKey + `", "pid": 4343}]`
		}
		return 0, "backgrounded · " + bgJob
	}
	d := contract.Launch{Folder: t.TempDir(), Permission: "bypassPermissions", Name: "agora-9-x",
		Instruction: "hello", Binary: "/x/claude"}
	return b.c, cli, d
}

// An instruction over promptMax is spilled to a private file: no CLI argument
// exceeds the limit, the file holds the instruction byte for byte, the spill
// directory is added with --add-dir, and the CLI prompt points at the file.
func TestLaunchOversizedInstructionSpilledToFile(t *testing.T) {
	c, cli, d := oversizedLaunchBench(t)
	instruction := strings.Repeat("s", promptMax+50*1024)
	d.Instruction = instruction
	if _, err := c.Launch(d); err != nil {
		t.Fatal(err)
	}
	cmd := withoutScope(cli.calls[0].cmd)
	for _, arg := range cmd {
		if len(arg) > promptMax {
			t.Fatalf("CLI argument of %d bytes exceeds promptMax", len(arg))
		}
	}
	spillDir := filepath.Join(c.stateDir, "launch-instructions")
	addDir := false
	for i, arg := range cmd {
		if arg == "--add-dir" && i+1 < len(cmd) && cmd[i+1] == spillDir {
			addDir = true
		}
	}
	if !addDir {
		t.Fatalf("--add-dir %s missing from %q", spillDir, cmd)
	}
	prompt := cmd[len(cmd)-1]
	entries, err := os.ReadDir(spillDir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("spill directory: %v (%d entries)", err, len(entries))
	}
	path := filepath.Join(spillDir, entries[0].Name())
	if !strings.Contains(prompt, path) {
		t.Fatalf("CLI prompt %q does not reference the spilled file %s", prompt, path)
	}
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != instruction {
		t.Fatalf("spilled file holds %d bytes, want the %d-byte instruction", len(body), len(instruction))
	}
	if info, err := os.Stat(path); err == nil && runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("spilled file mode %v, want 0600", info.Mode().Perm())
	}
}

// An instruction within the limit is passed inline: no file, no --add-dir.
func TestLaunchInstructionWithinLimitStaysInline(t *testing.T) {
	c, cli, d := oversizedLaunchBench(t)
	d.Instruction = strings.Repeat("i", promptMax)
	if _, err := c.Launch(d); err != nil {
		t.Fatal(err)
	}
	cmd := withoutScope(cli.calls[0].cmd)
	if cmd[len(cmd)-1] != d.Instruction {
		t.Fatal("the instruction is not the last CLI argument")
	}
	for _, arg := range cmd {
		if arg == "--add-dir" {
			t.Fatal("--add-dir added although the instruction fits")
		}
	}
	if _, err := os.Stat(filepath.Join(c.stateDir, "launch-instructions")); !os.IsNotExist(err) {
		t.Fatal("spill directory created although the instruction fits")
	}
}

// A hyphen-prefixed instruction is refused as before, oversized or not, and
// spills nothing.
func TestLaunchOversizedHyphenInstructionRefused(t *testing.T) {
	c, _, d := oversizedLaunchBench(t)
	d.Instruction = "-" + strings.Repeat("h", promptMax+1024)
	_, err := c.Launch(d)
	if !isRefusal(err) || !strings.Contains(err.Error(), "hyphen") {
		t.Fatalf("refusal expected, got %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(c.stateDir, "launch-instructions")); !os.IsNotExist(statErr) {
		t.Fatal("spill directory created despite the refusal")
	}
}

// The purge removes spills older than 24 h and keeps the recent ones.
func TestLaunchSpillPurgeKeepsRecentFiles(t *testing.T) {
	b := newBench(t)
	dir := filepath.Join(b.c.stateDir, "launch-instructions")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(dir, "launch-old.md")
	fresh := filepath.Join(dir, "launch-fresh.md")
	for _, p := range []string{old, fresh} {
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	stale := time.Now().Add(-25 * time.Hour)
	if err := os.Chtimes(old, stale, stale); err != nil {
		t.Fatal(err)
	}
	if _, _, err := b.c.spillLaunchInstruction("y"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatal("the stale spill survived the purge")
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Fatal("the fresh spill was purged")
	}
}

// A generic OS launch failure keeps its cause in the message instead of a bare
// OSError.
func TestLaunchProcessErrorKeepsOSErrorDetail(t *testing.T) {
	c, _, d := oversizedLaunchBench(t)
	c.runCmd = func([]string, string, []string, time.Duration) (int, string, string, error) {
		return 0, "", "", errors.New("no such device")
	}
	_, err := c.Launch(d)
	if err == nil || !strings.Contains(err.Error(), "no such device") {
		t.Fatalf("the OSError detail is missing: %v", err)
	}
}
