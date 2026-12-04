// The (pure) functions of spawn and wake-up: the permission mode, the engine's
// environment, the resume text.
package zcode

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"agora/connector/internal/machine"
)

// ModeOf: ZCode's permission mode for the one Agora asks for (`bypassPermissions`
// and unknown: yolo, a deliberate decision).
func ModeOf(permission string) string {
	for _, m := range zcodeModes {
		if m == permission {
			return m
		}
	}
	return "yolo"
}

// LaunchModeFor: contract.LaunchMode — the ZCode mode a spawned conversation
// receives (ModeOf, turns.go).
func (*ZCode) LaunchModeFor(permission string) string { return ModeOf(permission) }

// LaunchEnv: the connector's environment without what belongs to another
// session, plus the machine configuration, the role, the mailbox and the CLI in
// Node mode (like the `~/.local/bin/zcode` launcher) — common core with
// `tools/claude` in `machine.LaunchEnv`.
func LaunchEnv(base []string, extra map[string]string, role string) []string {
	return machine.LaunchEnv(base, discardedEnv, extra, role,
		[2]string{"ZCODE_MESSAGE_ENABLED", "1"}, [2]string{"ELECTRON_RUN_AS_NODE", "1"})
}

// cliLine: the CLI command line from its binary. The ZCode desktop app
// (`ZCode.exe` on Windows, `/opt/ZCode/zcode` on Linux) EMBEDS the CLI: its script
// (`resources/glm/zcode.cjs`, next to the binary) goes as first argument, the app
// then running as Node — LaunchEnv sets `ELECTRON_RUN_AS_NODE=1`, like the
// official `~/.local/bin/zcode` launcher. A configured `.cmd`/`.bat` (a Windows
// machine that sets one) goes through `cmd.exe`: CreateProcess does not run
// scripts. A direct CLI in the PATH goes as is.
func cliLine(binary, script, goos string) []string {
	if goos == "windows" {
		switch filepath.Ext(strings.ToLower(binary)) {
		case ".cmd", ".bat":
			return []string{"cmd.exe", "/c", binary}
		}
	}
	if script != "" {
		return []string{binary, script}
	}
	return []string{binary}
}

// scriptCLI: the script of the embedded CLI next to the app binary ("": none — the
// binary is the CLI itself, or a launcher that knows it).
func scriptCLI(binary string) string {
	s := filepath.Join(machine.Dir(machine.RealPath(binary)), "resources", "glm", "zcode.cjs")
	if machine.IsRegularFile(s) {
		return s
	}
	return ""
}

// ResumeText: the waiting messages grouped into a single turn, in order, under
// promptMax bytes; also returns the files kept.
func ResumeText(msgFiles []string) (string, []string) {
	var b strings.Builder
	b.WriteString(resumeHeader)
	var taken []string
	for _, f := range msgFiles {
		body, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		var env struct {
			Content string `json:"content"`
		}
		if json.Unmarshal(body, &env) != nil || env.Content == "" {
			continue
		}
		chunk := "\n\n" + env.Content
		if len(taken) > 0 && b.Len()+len(chunk) > promptMax {
			break
		}
		b.WriteString(chunk)
		taken = append(taken, f)
	}
	return b.String(), taken
}
