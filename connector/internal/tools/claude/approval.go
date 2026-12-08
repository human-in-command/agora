// Approval of a directory for Claude Code at spawn time.
//
// Claude Code refuses `claude --bg` in a directory that was never approved
// ("Workspace not trusted"). When the user spawns a session in a directory that
// the connector has ALREADY validated under the confirmed roots of the machine
// (connector/actions.go, before any call to Start), the adapter sets the
// approval itself: `projects["<directory>"].hasTrustDialogAccepted = true` in the
// global configuration file that Claude Code reads. Nothing else writes it:
// neither discovery nor the directory browser (they only read, ApprovalJudge).
//
// What is taken from Claude Code 2.1.291 (read in its binary):
//   - the file: `<CLAUDE_CONFIG_DIR or ~/.claude>/.config.json` if it exists
//     (former location), otherwise `<CLAUDE_CONFIG_DIR or
//     home>/.claude<suffix>.json`, with an empty suffix in production,
//     "-custom-oauth" under CLAUDE_CODE_CUSTOM_OAUTH_URL;
//   - the key: the resolved current directory (getcwd: symbolic links
//     resolved), with forward slashes on Windows; trust is looked up from the
//     current directory up to the git root, and the exact entry is enough;
//   - its own writes: under the `<file>.lock` lock (a directory,
//     proper-lockfile, stale after 10 s), the file is re-read under that lock,
//     then `JSON.stringify(config, null, 2)` with mode 0600. Taking the same lock
//     serializes the connector's write with those of the live Claude processes:
//     they re-read the file under the lock and therefore keep the key set here.
package claude

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
	"agora/connector/internal/pyjson"
)

// staleLock: the default `stale` of proper-lockfile. lockWait: how long
// to wait for a lock held by a Claude process (a variable: tests shorten it).
const staleLock = 10 * time.Second

var lockWait = 5 * time.Second

// envValue: the last value of `nom` in a `K=V` environment (case-insensitive
// on Windows); "" if absent.
func envValue(env []string, name string) string {
	v := ""
	for _, kv := range env {
		k, val, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		if k == name || (runtime.GOOS == "windows" && strings.EqualFold(k, name)) {
			v = val
		}
	}
	return v
}

// ConfigFile: the global configuration file that a Claude Code process
// spawned with the environment `env` will read (see the header).
func ConfigFile(env []string) string {
	cd := envValue(env, "CLAUDE_CONFIG_DIR")
	home := ""
	if runtime.GOOS == "windows" {
		home = envValue(env, "USERPROFILE")
	} else {
		home = envValue(env, "HOME")
	}
	if home == "" {
		home = machine.PersonalFolder()
	}
	confFolder := filepath.Join(home, ".claude")
	if cd != "" {
		confFolder = machine.Expand(cd)
	}
	if old := filepath.Join(confFolder, ".config.json"); exists(old) {
		return old
	}
	base := home
	if cd != "" {
		base = machine.Expand(cd)
	}
	suffix := ""
	if envValue(env, "CLAUDE_CODE_CUSTOM_OAUTH_URL") != "" {
		suffix = "-custom-oauth"
	}
	return filepath.Join(base, ".claude"+suffix+".json")
}

// ProjectKey: the `projects` key under which Claude Code looks up the trust of a
// directory: cleaned path, links resolved (its cwd is physical), with forward
// slashes (Windows).
func ProjectKey(folder string) string {
	p := filepath.Clean(folder)
	if r, err := filepath.EvalSymlinks(p); err == nil {
		p = r
	}
	return filepath.ToSlash(p)
}

// takeLock: Claude Code's lock on its configuration file (`<file>.lock`, a
// directory). A stale lock (older than 10 s, the proper-lockfile rule that Claude
// Code itself applies) is taken over. Returns the release function.
func takeLock(file string) (func(), error) {
	v := file + ".lock"
	end := time.Now().Add(lockWait)
	for {
		err := os.Mkdir(v, 0o777)
		if err == nil {
			return func() { _ = os.Remove(v) }, nil
		}
		if !errors.Is(err, fs.ErrExist) {
			return nil, fmt.Errorf("lock %s: %w", v, err)
		}
		if st, e := os.Stat(v); e == nil && time.Since(st.ModTime()) > staleLock {
			_ = os.Remove(v)
			continue
		}
		if time.Now().After(end) {
			return nil, fmt.Errorf("lock %s held by a Claude process for more than %s", v, lockWait)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// ApproveFolder sets `projects[ProjectKey(dossier)].hasTrustDialogAccepted
// = true` in `fichier`, nothing else: re-read under Claude Code's lock, rewritten
// in Claude Code's format (key order, numbers as they are) if the CONTENT read
// back from the planned write is the original plus that key (content, not byte
// identity), into a temporary file of the same directory then renamed, same
// permissions, re-read afterwards. Already approved: nothing is written (ecrit is
// false). The DIRECTORY must have been validated by the caller.
func ApproveFolder(file, folder string) (key string, written bool, err error) {
	key = ProjectKey(folder)
	if !filepath.IsAbs(folder) {
		return key, false, fmt.Errorf("non-absolute folder: %s", folder)
	}
	if IsApproved(key, Projects(file)) {
		return key, false, nil
	}
	target := file
	if r, e := filepath.EvalSymlinks(file); e == nil {
		target = r // Claude Code writes through a link (allowSymlink)
	}
	released, err := takeLock(file)
	if err != nil {
		return key, false, err
	}
	defer released()
	raw, err := os.ReadFile(target)
	if err != nil {
		return key, false, fmt.Errorf("reading %s: %w", file, err)
	}
	st, err := os.Stat(target)
	if err != nil {
		return key, false, err
	}
	// The guard bears on the CONTENT, not on the bytes. A file rewritten by a third
	// party (accents as \uXXXX, another indentation) can still be approved: the
	// planned write, read back, must give the original object plus only the added
	// key.
	root, expected, err := readRoot(raw)
	if err != nil {
		return key, false, fmt.Errorf("%s : %v", file, err)
	}
	if IsApproved(key, pyjson.Obj(root.Get("projects"))) { // set by a Claude process in the meantime
		return key, false, nil
	}
	if err := placeApproval(root, key); err != nil {
		return key, false, fmt.Errorf("%s : %v", file, err)
	}
	if err := placeApproval(expected, key); err != nil {
		return key, false, fmt.Errorf("%s : %v", file, err)
	}
	writing := []byte(ClaudeJSON(root))
	if reread, err := pyjson.Load(writing); err != nil || !sameContents(reread, expected) {
		return key, false, fmt.Errorf("%s: planned write does not match original content plus approval: nothing written", file)
	}
	if err := replace(target, writing, st.Mode().Perm()); err != nil {
		return key, false, err
	}
	after, err := os.ReadFile(target)
	if err != nil {
		return key, false, fmt.Errorf("%s re-read after write: %w", file, err)
	}
	if v, err := pyjson.Load(after); err != nil || !sameContents(v, expected) || !IsApproved(key, Projects(target)) {
		return key, false, fmt.Errorf("%s re-read after write: approval for %s is missing, or content changed", file, key)
	}
	return key, true, nil
}

// readRoot: the file read twice, into two independent objects (one is
// written, the other says what the file must contain afterwards). Refuses what is
// not a JSON object, and what a rewrite would alter: bytes that are not UTF-8, a
// \uD800-\uDFFF surrogate without its pair (the decoder replaces them with U+FFFD
// without saying anything).
func readRoot(raw []byte) (root, copied *pyjson.Object, err error) {
	if !lossless(raw) {
		return nil, nil, errors.New("contains invalid UTF-8 or lone \\u surrogate: nothing written")
	}
	v, e1 := pyjson.Load(raw)
	w, e2 := pyjson.Load(raw)
	root, copied = pyjson.Obj(v), pyjson.Obj(w)
	if e1 != nil || e2 != nil || root == nil || copied == nil {
		return nil, nil, errors.New("unreadable (not a JSON object)")
	}
	return root, copied, nil
}

// placeApproval: `projects[cle].hasTrustDialogAccepted = true`, absent keys
// are created at the end of the object.
func placeApproval(root *pyjson.Object, key string) error {
	projects := root.Get("projects")
	if projects == nil {
		projects = pyjson.New()
		root.Set("projects", projects)
	}
	po := pyjson.Obj(projects)
	if po == nil {
		return errors.New("\"projects\" is not an object")
	}
	entry := po.Get(key)
	if entry == nil {
		entry = pyjson.New()
		po.Set(key, entry)
	}
	eo := pyjson.Obj(entry)
	if eo == nil {
		return fmt.Errorf("entry %s is not an object", key)
	}
	eo.Set("hasTrustDialogAccepted", true)
	return nil
}

// sameContents: do two values read by pyjson.Load have the same content?
// Exact: numbers compared on their text, keys in the same order, distinct types
// are never equal (no 1 == 1.0 == true).
func sameContents(a, b any) bool {
	switch x := a.(type) {
	case nil:
		return b == nil
	case bool:
		y, ok := b.(bool)
		return ok && x == y
	case json.Number:
		y, ok := b.(json.Number)
		return ok && x == y
	case string:
		y, ok := b.(string)
		return ok && x == y
	case []any:
		y, ok := b.([]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for i := range x {
			if !sameContents(x[i], y[i]) {
				return false
			}
		}
		return true
	case *pyjson.Object:
		y, ok := b.(*pyjson.Object)
		if !ok || x.Len() != y.Len() {
			return false
		}
		cx, cy := x.Keys(), y.Keys()
		for i, k := range cx {
			if k != cy[i] || !sameContents(x.Get(k), y.Get(k)) {
				return false
			}
		}
		return true
	}
	return false
}

// lossless: is the JSON valid UTF-8, with each \uD800-\uDBFF followed by its
// low half and no low half alone? Any doubt means refusal.
func lossless(raw []byte) bool {
	if !utf8.Valid(raw) {
		return false
	}
	hex4 := func(i int) (rune, bool) {
		if i+6 > len(raw) || raw[i] != '\\' || raw[i+1] != 'u' {
			return 0, false
		}
		n, err := strconv.ParseUint(string(raw[i+2:i+6]), 16, 16)
		return rune(uint16(n)), err == nil
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] != '\\' {
			continue
		}
		if i+1 < len(raw) && raw[i+1] != 'u' {
			i++ // \" \\ \n…: the next character is not the start of an escape
			continue
		}
		r, ok := hex4(i)
		if !ok {
			continue // invalid JSON: Load will say so
		}
		switch {
		case r >= 0xd800 && r <= 0xdbff:
			b, ok := hex4(i + 6)
			if !ok || b < 0xdc00 || b > 0xdfff {
				return false
			}
			i += 11
		case r >= 0xdc00 && r <= 0xdfff:
			return false
		default:
			i += 5
		}
	}
	return true
}

// replace: write to a temporary file of the same directory, then rename.
func replace(target string, contents []byte, mode fs.FileMode) error {
	f, err := os.CreateTemp(filepath.Dir(target), "."+filepath.Base(target)+".agora-*")
	if err != nil {
		return fmt.Errorf("temp file next to %s: %w", target, err)
	}
	tmp := f.Name()
	ok := false
	defer func() {
		if !ok {
			_ = os.Remove(tmp)
		}
	}()
	if err := f.Chmod(mode); err != nil && runtime.GOOS != "windows" {
		f.Close()
		return fmt.Errorf("permissions de %s : %w", tmp, err)
	}
	if _, err := f.Write(contents); err != nil {
		f.Close()
		return fmt.Errorf("writing %s: %w", tmp, err)
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return fmt.Errorf("writing %s: %w", tmp, err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("writing %s: %w", tmp, err)
	}
	if err := os.Rename(tmp, target); err != nil {
		return fmt.Errorf("renaming to %s: %w", target, err)
	}
	ok = true
	return nil
}

// ClaudeJSON: Claude Code's `JSON.stringify(v, null, 2)`, for values read by
// pyjson.Load (numbers rendered as they were read).
func ClaudeJSON(v any) string {
	var b strings.Builder
	jsJSON(&b, v, 0)
	return b.String()
}

func jsJSON(b *strings.Builder, v any, level int) {
	nl := func(n int) {
		b.WriteByte('\n')
		b.WriteString(strings.Repeat("  ", n))
	}
	switch x := v.(type) {
	case nil:
		b.WriteString("null")
	case bool:
		if x {
			b.WriteString("true")
		} else {
			b.WriteString("false")
		}
	case json.Number:
		b.WriteString(string(x))
	case string:
		jsString(b, x)
	case []any:
		if len(x) == 0 {
			b.WriteString("[]")
			return
		}
		b.WriteByte('[')
		for i, e := range x {
			if i > 0 {
				b.WriteByte(',')
			}
			nl(level + 1)
			jsJSON(b, e, level+1)
		}
		nl(level)
		b.WriteByte(']')
	case *pyjson.Object:
		if x.Len() == 0 {
			b.WriteString("{}")
			return
		}
		b.WriteByte('{')
		for i, k := range x.Keys() {
			if i > 0 {
				b.WriteByte(',')
			}
			nl(level + 1)
			jsString(b, k)
			b.WriteString(": ")
			jsJSON(b, x.Get(k), level+1)
		}
		nl(level)
		b.WriteByte('}')
	default:
		// outside the values of pyjson.Load: never produced here
		b.WriteString(pyjson.Dumps(x, 2))
	}
}

// jsString: a string as JSON.stringify writes it (controls as lowercase \u00xx).
func jsString(b *strings.Builder, s string) {
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if r < 0x20 {
				fmt.Fprintf(b, `\u%04x`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
}

// approveForLaunch: the approval at spawn time, with the file chosen from
// the session environment. Returns the result text (empty if the directory was
// already approved).
func (c *Claude) approveForLaunch(folder string, env []string) (string, error) {
	file := ConfigFile(env)
	if !exists(file) {
		return "", contract.NewFailure("cannot approve folder for Claude Code: %s missing (run claude once on this machine)", file)
	}
	key, written, err := ApproveFolder(file, folder)
	if err != nil {
		c.journal("approval of %s refused: %v", key, err)
		return "", contract.NewFailure("cannot approve folder for Claude Code: %v", err)
	}
	if !written {
		return "", nil
	}
	c.journal("folder approved for Claude Code: %s (%s)", key, file)
	// give the daemon time to re-read the trust.
	pause(trustRereadDelay)
	return "folder approved for Claude Code: " + key, nil
}

// `claude --bg` hands the session to a spare process of the daemon (`claude
// bg-spare`), started in advance, which keeps the global configuration in memory
// and only re-reads the file afterwards. A trust set just before `claude --bg`
// (the first spawn in a new repository) is not seen there yet: the session is
// born in a directory it judges unapproved and skips all its hooks,
// `SessionStart` included, so it does not declare itself.
// Measured on a Linux server (CLI 2.1.327, witness hook in --settings): without a
// delay, 2 sessions out of 3 stay silent; with 0.5 s, 1 s or 3 s, 3 out of 3
// declare themselves. Two seconds, only when the trust has just been written (an
// already approved directory does not wait).
const trustRereadDelay = 2 * time.Second

var pause = time.Sleep
