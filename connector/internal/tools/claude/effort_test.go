package claude

import (
	"os"
	"path/filepath"
	"testing"

	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
)

func TestNormalizeEffort(t *testing.T) {
	for in, want := range map[string]string{"HIGH": "high", " xhigh ": "xhigh", "extra-high": "xhigh",
		"med": "medium", "max": "max", "low": "low", "": "", "turbo": ""} {
		if got := NormalizeEffort(in); got != want {
			t.Errorf("NormalizeEffort(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestEffortFromCmdlineAndEnviron(t *testing.T) {
	if got := EffortFromCmdline([]byte("claude\x00--effort\x00High\x00")); got != "high" {
		t.Errorf("cmdline flag: %q", got)
	}
	if got := EffortFromCmdline([]byte("claude\x00--effort=max\x00")); got != "max" {
		t.Errorf("cmdline equals: %q", got)
	}
	if got := EffortFromCmdline([]byte("claude\x00--effort\x00bogus\x00")); got != "" {
		t.Errorf("cmdline bogus: %q", got)
	}
	if got := EffortFromEnviron([]byte("A=1\x00CLAUDE_CODE_EFFORT_LEVEL=low\x00")); got != "low" {
		t.Errorf("environ: %q", got)
	}
}

func TestEffortFromTranscript(t *testing.T) {
	text := `{"type":"assistant","effort":"high"}` + "\n" + `{"type":"user","effort":"low"}` + "\n" +
		`{"type":"assistant","effort":"xhigh"}` + "\n" + `{"type":"system"}`
	if got := EffortFromTranscript(text); got != "xhigh" {
		t.Errorf("got %q", got)
	}
}

func TestReadReasoningPriority(t *testing.T) {
	root, proc, folder := t.TempDir(), t.TempDir(), t.TempDir()
	oldProc := procRoot
	procRoot = proc
	defer func() { procRoot = oldProc }()
	c := &Claude{machine: machine.LocalePath(), root: root, launchedList: map[string]*launchedConversation{}, readings: map[string]*reading{}}
	s := &contract.LocalSession{Key: "k1", PID: 42, Folder: folder}

	write := func(p, content string) {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if got := c.ReadReasoning(s); got != "" {
		t.Fatalf("nothing configured: %q", got)
	}
	write(filepath.Join(root, "settings.json"), `{"effortLevel":"low"}`)
	if got := c.ReadReasoning(s); got != "low" {
		t.Fatalf("user settings: %q", got)
	}
	write(filepath.Join(folder, ".claude", "settings.json"), `{"effortLevel":"medium"}`)
	if got := c.ReadReasoning(s); got != "medium" {
		t.Fatalf("project settings: %q", got)
	}
	write(filepath.Join(folder, ".claude", "settings.local.json"), `{"effortLevel":"high"}`)
	if got := c.ReadReasoning(s); got != "high" {
		t.Fatalf("local settings: %q", got)
	}
	write(filepath.Join(proc, "42", "environ"), "CLAUDE_CODE_EFFORT_LEVEL=max\x00")
	if got := c.ReadReasoning(s); got != "max" {
		t.Fatalf("environ: %q", got)
	}
	write(filepath.Join(proc, "42", "cmdline"), "claude\x00--effort\x00xhigh\x00")
	if got := c.ReadReasoning(s); got != "xhigh" {
		t.Fatalf("cmdline: %q", got)
	}
	c.launchedList["j"] = &launchedConversation{Key: "k1", Reasoning: "low"}
	if got := c.ReadReasoning(s); got != "low" {
		t.Fatalf("spawn override: %q", got)
	}
}
