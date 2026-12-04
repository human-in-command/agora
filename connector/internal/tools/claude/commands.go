// The wake-up commands (pure): the line that resumes a dead conversation, the
// grouping of the waiting messages and the reading of the turn's output (ZCode,
// which was inspired by it, moved to the live engine).
package claude

import (
	"encoding/json"
	"os"
	"strings"
)

// ResumeCommand: one wake-up turn on the conversation (bounded: `-p`). The
// working directory is the process's, not the line's.
func ResumeCommand(binary, key, text, mode string) []string {
	return []string{binary, "--resume", key, "-p", text, "--permission-mode", mode, "--output-format", "json"}
}

// BgResumeCommand: the wake-up of a conversation spawned by Agora as a
// background session under the same key (`--bg --resume`, CLI 2.1.292:
// "continues that session in the background under the same ID, or starts a copy
// and says so when the session is already running"), with its original name,
// model and effort: it does not stop at the end of a turn. Never
// `--remote-control`, even for a conversation spawned with it (the stopped job is
// removed first, and its saved options, RC included, are not taken over:
// removeStoppedJob). The text is the last argument (it never starts with a dash:
// resumeHeader). The original isolation is carried over too (`--settings` when
// the session works on the repository: the removed job keeps nothing of it, and
// without it the resume loses the right to write).
func BgResumeCommand(binary, key, mode, name, model, effort, isolation string, text string) []string {
	cmd := []string{binary, "--bg", "--resume", key, "--permission-mode", mode, "-n", name}
	if model != "" {
		cmd = append(cmd, "--model", model)
	}
	if effort != "" {
		cmd = append(cmd, "--effort", effort)
	}
	// the original isolation (`IsolationSettings`).
	cmd = append(cmd, IsolationSettings(isolation)...)
	return append(cmd, text)
}

// ResumeText: the waiting messages grouped into a single turn, in order, under
// promptMax bytes; also returns the files that were kept.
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

// TurnSucceeded: the output of a resume turn (`claude -p --output-format json`: a
// `result` object of subtype `success`) states its success. A missing or
// unreadable output is not one: its messages are retried after the failure
// pause.
func TurnSucceeded(output []byte) bool {
	s := strings.TrimSpace(string(output))
	if i := strings.IndexByte(s, '{'); i > 0 {
		s = s[i:]
	}
	var r struct {
		Type    string `json:"type"`
		Subtype string `json:"subtype"`
	}
	if json.Unmarshal([]byte(s), &r) != nil {
		return false
	}
	return r.Type == "result" && r.Subtype == "success"
}
