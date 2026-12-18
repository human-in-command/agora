package main

import (
	"fmt"
	"os"
	"runtime"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"agora/connector/internal/grammar"
)

// Wait for the text: 10 s if it is mandatory, 0.5 s if it is optional (a
// pipe left open by the tool, with nothing in it, does not block).
func textWait(required bool) time.Duration {
	if required {
		return 10 * time.Second
	}
	return 500 * time.Millisecond
}

// readText: the text of standard input, never read from a terminal, nothing
// if the input is empty (`lire_texte` in Python).
//
// textFileOption reads the text from a file instead, the safe way with
// PowerShell 5.1; the option is not sent to the connector.
func readText(g *grammar.Grammar, cmd *grammar.Command, entry *os.File, args map[string]any) (*string, error) {
	required := cmd.Text == "requis"
	reason := fmt.Sprintf("%s expected on standard input (odea %s … <<'EOF' … EOF)", cmd.NameText, cmd.Name)
	if flag := textFileFlag(cmd); flag != "" {
		reason += " or in " + flag + " <path>"
	}
	if files, _ := args["file"].([]any); cmd.Name == "write" && len(files) > 0 {
		reason = "nothing was sent: --file only attaches. To send the file's text: " + writeFromFile(args, files[0])
	}
	missingOne := &grammar.UsageError{Reason: reason, Command: cmd.Name}
	nothing := func() (*string, error) {
		if required {
			return nil, missingOne
		}
		return nil, nil
	}
	option := textFileOption(cmd)
	path, _ := args[option].(string)
	if cmd.Name == "write" {
		delete(args, option) // an option of this program only, even unset
	}
	if path != "" {
		delete(args, option)
		text, err := readTextFile(path, g.Limits.MaxText, entryPages())
		if err != nil {
			return nil, &grammar.UsageError{Reason: err.Error(), Command: cmd.Name}
		}
		if strings.TrimSpace(text) == "" {
			return nothing()
		}
		return &text, nil
	}
	if entry == nil {
		return nothing()
	}
	if st, err := entry.Stat(); err != nil || st.Mode()&os.ModeCharDevice != 0 {
		return nothing()
	}
	max := g.Limits.MaxText
	raw, ready := readWithTimeout(entry, max+1, textWait(required))
	if !ready {
		return nothing()
	}
	if len(raw) > max {
		return nil, &grammar.UsageError{Reason: fmt.Sprintf("text too long (%d bytes at most)", max), Command: cmd.Name}
	}
	text := decodeInput(raw, entryPages())
	if strings.TrimSpace(text) == "" {
		return nothing()
	}
	return &text, nil
}

// writeFromFile: the command to copy, which sends the text of the file that
// `odea write --file` was given.
func writeFromFile(args map[string]any, file any) string {
	quoted := func(v any) string {
		t, apostrophe, safe := fmt.Sprint(v), `'\''`, "/._-"
		if runtime.GOOS == "windows" { // PowerShell
			apostrophe, safe = "''", `\/._-:`
		}
		if strings.IndexFunc(t, func(r rune) bool {
			return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune(safe, r)
		}) < 0 {
			return t
		}
		return "'" + strings.ReplaceAll(t, "'", apostrophe) + "'"
	}
	line := fmt.Sprintf("odea write %v --text-file %s", args["thread"], quoted(file))
	if v := args["reply_to"]; v != nil {
		line += fmt.Sprintf(" --reply-to %v", v)
	}
	if v, ok := args["summary"].(string); ok && v != "" {
		line += " --summary " + quoted(v)
	}
	return line
}

// readWithTimeout: like `select` then `read` in Python. If nothing arrives
// (neither data nor end) within the delay, the input is not ready; otherwise
// we read up to the end (or max bytes).
func readWithTimeout(f *os.File, max int, timeout time.Duration) ([]byte, bool) {
	first := make(chan struct{})
	type result struct{ b []byte }
	end := make(chan result, 1)
	go func() {
		var all []byte
		buffer := make([]byte, 64*1024)
		reported := false
		for len(all) < max {
			n, err := f.Read(buffer[:min(len(buffer), max-len(all))])
			if !reported {
				close(first)
				reported = true
			}
			all = append(all, buffer[:n]...)
			if err != nil {
				break
			}
		}
		if !reported {
			close(first)
		}
		end <- result{all}
	}()
	select {
	case <-first:
	case <-time.After(timeout):
		return nil, false
	}
	return (<-end).b, true
}

// decodeReplace: Python's `bytes.decode("utf-8", "replace")`, which
// replaces each invalid "maximal subpart" with a single U+FFFD
// (strings.ToValidUTF8 would replace a whole run of invalid bytes with a
// single one).
func decodeReplace(b []byte) string {
	var s strings.Builder
	for len(b) > 0 {
		r, n := utf8.DecodeRune(b)
		if r == utf8.RuneError && n == 1 {
			s.WriteRune(utf8.RuneError)
			b = b[maximalSubPart(b):]
			continue
		}
		s.Write(b[:n])
		b = b[n:]
	}
	return s.String()
}

// maximalSubPart: the length of the valid start of a truncated UTF-8
// sequence (at least 1).
func maximalSubPart(b []byte) int {
	c := b[0]
	var n int
	low, high := byte(0x80), byte(0xbf)
	switch {
	case c >= 0xc2 && c <= 0xdf:
		n = 2
	case c == 0xe0:
		n, low = 3, 0xa0
	case c == 0xed:
		n, high = 3, 0x9f
	case c >= 0xe1 && c <= 0xef:
		n = 3
	case c == 0xf0:
		n, low = 4, 0x90
	case c == 0xf4:
		n, high = 4, 0x8f
	case c >= 0xf1 && c <= 0xf3:
		n = 4
	default:
		return 1
	}
	k := 1
	if len(b) > 1 && b[1] >= low && b[1] <= high {
		k = 2
		for k < n && k < len(b) && b[k] >= 0x80 && b[k] <= 0xbf {
			k++
		}
	}
	return k
}
