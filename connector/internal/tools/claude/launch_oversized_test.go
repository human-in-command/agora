package claude

import (
	"errors"
	"os"
	"path/filepath"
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

// The brief files of earlier versions are removed, and only them.
func TestRemoveLaunchLeftovers(t *testing.T) {
	state := t.TempDir()
	spill := filepath.Join(state, "launch-instructions")
	if err := os.MkdirAll(spill, 0o700); err != nil {
		t.Fatal(err)
	}
	kept := filepath.Join(state, "other")
	for _, p := range []string{filepath.Join(spill, "launch-1.md"), kept} {
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	removeLaunchLeftovers(state)
	if _, err := os.Stat(spill); !os.IsNotExist(err) {
		t.Fatal("the leftover brief folder survived")
	}
	if _, err := os.Stat(kept); err != nil {
		t.Fatal("another state file was removed")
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
