package cursor

// Translation of the `.mcp.json` (Claude Code format) into the directory's
// `.cursor/mcp.json`, for cursor-agent 2026.10.01 (measured).
//
// The CLI reads `<directory>/.cursor/mcp.json`. An http server has `url` and
// `headers` (strings). `${env:NAME}` is replaced by the process environment;
// without the variable, the literal string goes out as is. `headersHelper` is not
// executed by the CLI.
//
// This package runs the helper when the turn starts (5 s). The value goes into
// `AGORA_MCP_<SERVER>_<HEADER>`; the file only carries `${env:…}` and the
// `agoraMcp` mark. A `.cursor/mcp.json` already there without this mark is not
// modified. `~/.cursor/mcp.json` is neither read nor written. A helper's output
// enters neither a log, nor an error, nor the file. The git exclusion is
// `.git/info/exclude` of the common repository, not the `.gitignore`.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"
)

const (
	helperTimeout   = 5 * time.Second
	maxHelperOutput = 64 << 10
	maxMCP          = 1 << 20
	mcpMark         = "v1"
	mcpMarkKey      = "agoraMcp"
)

// mcpServer: a server of the `.mcp.json`, not translated yet.
type mcpServer struct {
	name    string
	kind    string // http, sse, stdio
	url     string
	headers map[string]string
	helper  string
	command string
	args    []string
	env     map[string]string
	cwd     string
}

// mcpHelper: runs a headersHelper in the directory (nil: bash). Replaceable by
// tests. The returned error does not contain the output.
func (a *Agent) launchHelper(folder, helper string) (map[string]string, error) {
	if a.mcpHelper != nil {
		return a.mcpHelper(folder, helper)
	}
	return runHelper(folder, helper)
}

// turnEnv: the environment of a turn, including the MCP headers.
func (a *Agent) turnEnv(extra map[string]string, role, folder string, sup [][2]string) []string {
	all := make([][2]string, 0, len(sup)+8)
	all = append(all, sup...)
	all = append(all, a.mcpVariables(folder)...)
	return a.environment(extra, role, all)
}

// mcpVariables: sets `.cursor/mcp.json` (if it is ours) and returns the turn's
// variables. No `.mcp.json`, or someone else's file: nothing. An error does not
// prevent the turn.
func (a *Agent) mcpVariables(folder string) [][2]string {
	if folder == "" {
		return nil
	}
	dir := filepath.Join(folder, ".cursor")
	path := filepath.Join(dir, "mcp.json")
	if link(dir) || link(path) {
		a.journal("mcp %s : lien symbolique, non traduit", folder)
		return nil
	}
	ours := false
	if filePresent(path) {
		doc, err := readObject(path)
		if err != nil || !isOurMCP(doc) {
			a.journal("mcp %s: .cursor/mcp.json already present, not translated", folder)
			return nil
		}
		ours = true
	}
	b, err := os.ReadFile(filepath.Join(folder, ".mcp.json"))
	if err != nil {
		if !os.IsNotExist(err) {
			a.journal("mcp %s: cannot read .mcp.json", folder)
		}
		return nil
	}
	if len(b) > maxMCP {
		a.journal("mcp %s: .mcp.json too large, ignored", folder)
		return nil
	}
	var src map[string]any
	if json.Unmarshal(b, &src) != nil {
		a.journal("mcp %s: .mcp.json unreadable, ignored", folder)
		return nil
	}
	servers, notes := parseMCP(src)
	resolvedSet := map[string]map[string]string{}
	failures := map[string]string{}
	for _, s := range servers {
		if s.helper == "" {
			continue
		}
		headers, err := a.launchHelper(folder, s.helper)
		if err != nil {
			failures[s.name] = err.Error()
			continue
		}
		if err := safeHeaders(headers); err != nil {
			failures[s.name] = err.Error()
			continue
		}
		if len(headers) == 0 {
			failures[s.name] = "no headers"
			continue
		}
		resolvedSet[s.name] = headers
	}
	doc, env, notes2 := translateMCP(servers, resolvedSet, failures)
	notes = append(notes, notes2...)
	if len(serversOf(doc)) == 0 && !ours {
		for _, n := range notes {
			a.journal("mcp %s : %s", folder, n)
		}
		return nil
	}
	if err := excludeMCP(folder); err != nil {
		a.journal("mcp %s: git exclude failed, not translated", folder)
		return nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil || writeObject(path, doc) != nil {
		a.journal("mcp %s: cannot write .cursor/mcp.json", folder)
		return nil
	}
	for _, n := range notes {
		a.journal("mcp %s : %s", folder, n)
	}
	if len(env) > 0 {
		names := make([]string, len(env))
		for i, kv := range env {
			names[i] = kv[0]
		}
		a.journal("mcp %s : %s", folder, strings.Join(names, ", "))
	}
	return env
}

// isOurMCP: any non-empty mark is ours, so that files written by an earlier
// connector, with another value, are still recognized.
func isOurMCP(doc map[string]any) bool {
	s, _ := doc[mcpMarkKey].(string)
	return s != ""
}

func serversOf(doc map[string]any) map[string]any {
	m, _ := doc["mcpServers"].(map[string]any)
	return m
}

func parseMCP(doc map[string]any) ([]mcpServer, []string) {
	raw, ok := doc["mcpServers"].(map[string]any)
	if !ok || len(raw) == 0 {
		return nil, nil
	}
	names := make([]string, 0, len(raw))
	for n := range raw {
		names = append(names, n)
	}
	slices.Sort(names)
	var out []mcpServer
	var notes []string
	for _, name := range names {
		s, note := oneServer(name, raw[name])
		if note != "" {
			notes = append(notes, note)
		}
		if s.name != "" {
			out = append(out, s)
		}
	}
	return out, notes
}

func oneServer(name string, v any) (mcpServer, string) {
	m, ok := v.(map[string]any)
	if !ok {
		return mcpServer{}, name + " ignored: malformed definition"
	}
	kind, _ := m["type"].(string)
	if kind == "remote" {
		kind = "http"
	}
	url, _ := m["url"].(string)
	command, _ := m["command"].(string)
	if kind == "" {
		switch {
		case url != "":
			kind = "http"
		case command != "":
			kind = "stdio"
		default:
			return mcpServer{}, name + " ignored: missing type"
		}
	}
	switch kind {
	case "http", "sse":
		if url == "" {
			return mcpServer{}, name + " ignored: " + kind + " server missing url"
		}
		s := mcpServer{name: name, kind: kind, url: url}
		if h, ok := m["headersHelper"].(string); ok && strings.TrimSpace(h) != "" {
			s.helper = h
			return s, ""
		}
		if raw, ok := m["headers"].(map[string]any); ok {
			h, note := literalHeaders(name, raw)
			if note != "" {
				return mcpServer{}, note
			}
			s.headers = h
		}
		return s, ""
	case "stdio":
		if url != "" {
			// A url takes precedence: it is a server to translate, not a stdio one.
			return oneServer(name, map[string]any{"type": "http", "url": url, "headers": m["headers"], "headersHelper": m["headersHelper"]})
		}
		if command == "" {
			return mcpServer{}, name + " ignored: stdio server missing command"
		}
		s := mcpServer{name: name, kind: "stdio", command: command}
		if cwd, ok := m["cwd"].(string); ok {
			s.cwd = cwd
		}
		if args, ok := m["args"].([]any); ok {
			for _, a := range args {
				as, ok := a.(string)
				if !ok {
					return mcpServer{}, name + " ignored: non-string args"
				}
				s.args = append(s.args, as)
			}
		}
		if env, ok := m["env"].(map[string]any); ok {
			s.env = map[string]string{}
			keys := make([]string, 0, len(env))
			for k := range env {
				keys = append(keys, k)
			}
			slices.Sort(keys)
			for _, k := range keys {
				vs, ok := env[k].(string)
				if !ok {
					return mcpServer{}, name + " ignored: non-string env"
				}
				s.env[k] = vs
			}
		}
		return s, ""
	default:
		if url != "" {
			return oneServer(name, map[string]any{"type": "http", "url": url, "headers": m["headers"], "headersHelper": m["headersHelper"]})
		}
		return mcpServer{}, fmt.Sprintf("%s ignored: type %q has no equivalent", name, kind)
	}
}

func literalHeaders(name string, raw map[string]any) (map[string]string, string) {
	out := map[string]string{}
	for k, v := range raw {
		s, ok := v.(string)
		if !ok {
			return nil, name + " ignored: non-string header"
		}
		out[k] = s
	}
	return out, ""
}

func safeHeaders(m map[string]string) error {
	for k, v := range m {
		if k == "" || strings.ContainsAny(k, "\r\n\x00") || strings.ContainsAny(v, "\r\n\x00") {
			return errors.New("unreadable header")
		}
	}
	return nil
}

// translateMCP: the Cursor document (mark included) and the variables.
// `resolus`: headers of the successful helpers. `echecs`: safe cause (without
// output) of the failed helpers. A stdio server with a secret env name is omitted.
// Values only enter the variables.
func translateMCP(servers []mcpServer, resolvedSet map[string]map[string]string, failures map[string]string) (map[string]any, [][2]string, []string) {
	out := map[string]any{}
	var env [][2]string
	var notes []string
	taken := map[string]bool{}
	for _, s := range servers {
		if cause, ok := failures[s.name]; ok {
			notes = append(notes, fmt.Sprintf("%s ignored: headersHelper failed (%s)", s.name, cause))
			continue
		}
		switch s.kind {
		case "http", "sse":
			h := map[string]string{}
			if ents, ok := resolvedSet[s.name]; ok {
				placeHeaders(s.name, ents, h, &env, taken)
			} else if s.helper != "" {
				notes = append(notes, s.name+" ignored: headersHelper failed (no headers)")
				continue
			} else {
				literals := map[string]string{}
				for k, v := range s.headers {
					if secretName(k) {
						placeHeaders(s.name, map[string]string{k: v}, h, &env, taken)
					} else {
						literals[k] = v
					}
				}
				for k, v := range literals {
					h[k] = v
				}
			}
			m := map[string]any{"type": s.kind, "url": s.url}
			if len(h) > 0 {
				m["headers"] = h
			}
			out[s.name] = m
		case "stdio":
			if stdioSecret(s) {
				notes = append(notes, s.name+" omis : env secret")
				continue
			}
			m := map[string]any{"type": "stdio", "command": s.command}
			if len(s.args) > 0 {
				m["args"] = s.args
			}
			if len(s.env) > 0 {
				m["env"] = s.env
			}
			if s.cwd != "" {
				m["cwd"] = s.cwd
			}
			out[s.name] = m
		}
	}
	return map[string]any{mcpMarkKey: mcpMark, "mcpServers": out}, env, notes
}

func placeHeaders(server string, ents, dest map[string]string, env *[][2]string, taken map[string]bool) {
	keys := make([]string, 0, len(ents))
	for k := range ents {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		name := freeName(variableName(server, k), taken)
		dest[k] = "${env:" + name + "}"
		*env = append(*env, [2]string{name, ents[k]})
	}
}

func variableName(server, header string) string {
	return "AGORA_MCP_" + segment(server) + "_" + segment(header)
}

func segment(s string) string {
	var b strings.Builder
	gap := false
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(unicode.ToUpper(r))
			gap = false
			continue
		}
		if !gap && b.Len() > 0 {
			b.WriteByte('_')
			gap = true
		}
	}
	out := strings.Trim(b.String(), "_")
	if out == "" {
		return "X"
	}
	return out
}

func freeName(base string, taken map[string]bool) string {
	n := base
	for i := 2; taken[n]; i++ {
		n = fmt.Sprintf("%s_%d", base, i)
	}
	taken[n] = true
	return n
}

func stdioSecret(s mcpServer) bool {
	for k := range s.env {
		if secretName(k) {
			return true
		}
	}
	return false
}

func secretName(name string) bool {
	var b strings.Builder
	for _, r := range name {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(unicode.ToUpper(r))
		} else if b.Len() > 0 && !strings.HasSuffix(b.String(), " ") {
			b.WriteByte(' ')
		}
	}
	for _, word := range strings.Fields(b.String()) {
		switch word {
		case "CREDENTIAL", "CREDENTIALS", "KEY", "PASSPHRASE", "PASSWORD", "SECRET", "TOKEN":
			return true
		}
	}
	return false
}

// runHelper: bash -c, short timeout. The error never contains the output
// (it may carry a secret).
func runHelper(folder, helper string) (map[string]string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), helperTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "bash", "-c", helper)
	cmd.Dir = folder
	cmd.Stderr = io.Discard
	var output bound
	output.n = maxHelperOutput
	cmd.Stdout = &output
	err := cmd.Run()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return nil, errors.New("timeout")
	}
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return nil, fmt.Errorf("code de retour %d", ee.ExitCode())
		}
		return nil, errors.New("failed to start")
	}
	if output.excess {
		return nil, errors.New("sortie trop grosse")
	}
	var raw map[string]any
	if json.Unmarshal(bytes.TrimSpace(output.b.Bytes()), &raw) != nil {
		return nil, errors.New("sortie non JSON")
	}
	out := make(map[string]string, len(raw))
	for k, v := range raw {
		s, ok := v.(string)
		if !ok {
			return nil, errors.New("output is not a headers object")
		}
		out[k] = s
	}
	return out, nil
}

// bound: at most n bytes. Beyond that, the rest is thrown away and trop becomes
// true.
type bound struct {
	n      int
	b      bytes.Buffer
	excess bool
}

func (w *bound) Write(p []byte) (int, error) {
	n := len(p)
	if w.b.Len() >= w.n {
		w.excess = true
		return n, nil
	}
	if len(p) > w.n-w.b.Len() {
		w.excess = true
		p = p[:w.n-w.b.Len()]
	}
	_, _ = w.b.Write(p)
	return n, nil
}

// excludeMCP: adds `.cursor/mcp.json` to the `info/exclude` of the common
// repository (a worktree shares that of the main repository).
func excludeMCP(folder string) error {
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
	if link(info) || link(path) {
		return errors.New("lien symbolique")
	}
	if err := os.MkdirAll(info, 0o755); err != nil {
		return err
	}
	current, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if wholeLine(current, ".cursor/mcp.json") {
		return nil
	}
	var buf bytes.Buffer
	if len(current) > 0 && !bytes.HasSuffix(current, []byte("\n")) {
		buf.WriteByte('\n')
	}
	buf.WriteString("# agora\n.cursor/mcp.json\n")
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write(buf.Bytes())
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

func filePresent(path string) bool {
	fi, err := os.Lstat(path)
	return err == nil && !fi.IsDir()
}

func link(path string) bool {
	fi, err := os.Lstat(path)
	return err == nil && fi.Mode()&os.ModeSymlink != 0
}

func readObject(path string) (map[string]any, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if len(b) > maxMCP {
		return nil, errors.New("trop gros")
	}
	var m map[string]any
	if json.Unmarshal(b, &m) != nil || m == nil {
		return nil, errors.New("unreadable")
	}
	return m, nil
}

func writeObject(path string, v any) error {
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
