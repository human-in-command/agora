// Package shim carries what the tools' hook shim decides on its own, without
// the service: the refusal of `agora` writes by a sub-agent (Claude Code's
// PreToolUse hook), taken as is from `agora-hook --avant-outil`.
//
// This file (split by responsibility): the structural analysis of a Bash
// script (heredocs, simple commands, wrappers) — pure, knowing nothing about
// Agora. The detection of `agora` invocations and the refusal for a
// sub-agent: invocations.go. The `shlex`-like tokenizer, generic: shlex.go.
package shim

import (
	"regexp"
	"strings"
	"unicode"
)

var (
	reAssignment  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*\+?=`)
	shellKeywords = map[string]bool{"if": true, "then": true, "else": true, "elif": true, "fi": true, "do": true,
		"done": true, "while": true, "until": true, "for": true, "case": true, "esac": true, "select": true,
		"function": true, "!": true, "{": true, "}": true, "[[": true, "]]": true, "coproc": true, "time": true}
	// The wrappers of a command, and those of their options that take a
	// value.
	wrappers = map[string]map[string]bool{
		"env": set("-u", "--unset", "-C", "--chdir"), "command": set(), "builtin": set(),
		"exec": set("-a"), "nohup": set(), "setsid": set(), "nice": set("-n", "--adjustment"),
		"ionice":  set("-c", "--class", "-n", "--classdata", "-t"),
		"timeout": set("-s", "--signal", "-k", "--kill-after"),
		"stdbuf":  set("-i", "-o", "-e", "--input", "--output", "--error"),
		"sudo":    set("-u", "--user", "-g", "--group", "-C", "-D", "-h", "-p", "-r", "-t", "-U"),
		"doas":    set("-u", "-C"), "unbuffer": set(), "chronic": set(),
		"xargs": set("-I", "-i", "-n", "-P", "-L", "-l", "-s", "-d", "-E", "-e", "-a",
			"--arg-file", "--delimiter", "--max-args", "--max-procs", "--replace"),
	}
)

func set(l ...string) map[string]bool {
	m := map[string]bool{}
	for _, x := range l {
		m[x] = true
	}
	return m
}

// basename: `os.path.basename`.
func basename(p string) string { return p[strings.LastIndexByte(p, '/')+1:] }

func isIdent(c byte, first bool) bool {
	return c == '_' || (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (!first && c >= '0' && c <= '9')
}

type heredoc struct {
	delim string
	tabs  bool
}

// heredocsOf: the heredocs opened on a line (`RE_HEREDOC.finditer`):
// `(?<!<)<<(?!<)(-?)[ \t]*(['"]?)([A-Za-z_][A-Za-z0-9_]*)\2`.
func heredocsOf(row string) []heredoc {
	var out []heredoc
	for i := 0; i+1 < len(row); {
		if row[i] != '<' || row[i+1] != '<' || (i > 0 && row[i-1] == '<') ||
			(i+2 < len(row) && row[i+2] == '<') {
			i++
			continue
		}
		j := i + 2
		tabs := false
		if j < len(row) && row[j] == '-' {
			tabs = true
			j++
		}
		for j < len(row) && (row[j] == ' ' || row[j] == '\t') {
			j++
		}
		q := byte(0)
		if j < len(row) && (row[j] == '\'' || row[j] == '"') {
			q = row[j]
			j++
		}
		k := j
		if k < len(row) && isIdent(row[k], true) {
			k++
			for k < len(row) && isIdent(row[k], false) {
				k++
			}
		}
		ok := k > j
		if ok && q != 0 {
			ok = k < len(row) && row[k] == q
		}
		if ok {
			out = append(out, heredoc{row[j:k], tabs})
			if q != 0 {
				k++
			}
			i = k
			continue
		}
		i++
	}
	return out
}

// withoutHeredocBodies follows `_sans_corps_heredoc`: the command without the
// body of its heredocs (the text of a message is not a command).
func withoutHeredocBodies(cmd string) string {
	var waiting []heredoc
	var out []string
	for _, row := range strings.Split(cmd, "\n") {
		if len(waiting) > 0 {
			l := row
			if waiting[0].tabs {
				l = strings.TrimLeft(l, "\t")
			}
			if strings.TrimRight(l, "\r") == waiting[0].delim {
				waiting = waiting[1:]
			}
			continue
		}
		out = append(out, row)
		waiting = append(waiting, heredocsOf(row)...)
	}
	return strings.Join(out, "\n")
}

func isOperator(j string) bool {
	if j == "" {
		return false
	}
	for _, c := range j {
		if !strings.ContainsRune("();<>|&", c) {
			return false
		}
	}
	return true
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !unicode.IsDigit(r) {
			return false
		}
	}
	return true
}

// simpleCommands follows `_commandes_simples`.
func simpleCommands(tokens []string) [][]string {
	var cmds [][]string
	var cur []string
	for i := 0; i < len(tokens); {
		t := tokens[i]
		if isOperator(t) && strings.ContainsAny(t, "<>") {
			if len(cur) > 0 && isDigits(cur[len(cur)-1]) {
				cur = cur[:len(cur)-1]
			}
			i += 2
			continue
		}
		if isOperator(t) {
			if len(cur) > 0 {
				cmds = append(cmds, cur)
			}
			cur = nil
		} else {
			cur = append(cur, t)
		}
		i++
	}
	if len(cur) > 0 {
		cmds = append(cmds, cur)
	}
	return cmds
}

// program follows `_programme`: (program, its arguments), "" if none.
func program(words []string) (string, []string, bool) {
	j := 0
	for j < len(words) {
		m := words[j]
		if reAssignment.MatchString(m) || shellKeywords[m] {
			j++
			continue
		}
		name := basename(m)
		if with, ok := wrappers[name]; ok {
			j++
			for j < len(words) && (strings.HasPrefix(words[j], "-") || (name == "env" && reAssignment.MatchString(words[j]))) {
				opt := words[j]
				j++
				if opt == "--" {
					break
				}
				if with[opt] {
					j++
				}
			}
			if name == "timeout" {
				j++ // the duration
			}
			continue
		}
		return m, words[min(j+1, len(words)):], true
	}
	return "", nil, false
}

func pythonScript(args []string) (string, []string) {
	for i := 0; i < len(args); {
		a := args[i]
		if a == "-c" || a == "-m" {
			return "", nil
		}
		if a == "-X" || a == "-W" {
			i += 2
			continue
		}
		if strings.HasPrefix(a, "-") {
			i++
			continue
		}
		return a, args[i+1:]
	}
	return "", nil
}

func shellScript(args []string) (string, bool) {
	for i := 0; i < len(args); {
		a := args[i]
		if strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "--") && strings.Contains(a[1:], "c") {
			if i+1 < len(args) {
				return args[i+1], true
			}
			return "", false
		}
		if a == "-o" || a == "-O" || a == "+o" || a == "+O" {
			i += 2
			continue
		}
		if strings.HasPrefix(a, "-") || strings.HasPrefix(a, "+") {
			i++
			continue
		}
		return "", false
	}
	return "", false
}
