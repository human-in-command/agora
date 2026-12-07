// Answering from Agora a permission that Claude Code is waiting for
// (docs/conception-permissions.md, part 2). The `PermissionRequest` hook calls
// `agora cale claude permission` when the dialog appears; the hook shim passes
// the request to the machine service (local socket), which declares it to Agora
// and waits for the human's answer. The terminal dialog is shown at the same
// time: the first answer counts (an answer at the terminal kills the hook,
// SIGTERM — measured).
//
// The connector never decides. The hook shim only writes a decision if the
// service returns the human's, for THIS input (fingerprint re-read); without it
// (Agora down, silent, deadline, service absent, error), it outputs nothing, and
// the dialog stays. Never "always allow": the output carries neither
// `updatedPermissions` nor `updatedInput`.
package claude

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
)

const (
	// PermissionDeadline: beyond it, the request expires and the hook shim hands
	// back control without a decision. Under the hook's `timeout`, so that the hook
	// shim says so itself rather than being killed.
	PermissionDeadline = 55 * time.Minute
	// PermissionHookTimeout: the `timeout` (s) set in Claude Code's settings for
	// this hook — the deadline, plus the socket margin.
	PermissionHookTimeout = 3600
	// permissionMargin: the hook shim's wait beyond the deadline (the service hands
	// back control at the deadline; the margin covers its withdrawal).
	permissionMargin = 30 * time.Second
	// PermissionInputMax: the input passed to Agora, in bytes (64 KiB; 8 KiB
	// before). The server's limit (`ENTREE_MAX`) is the same: beyond it, the input is
	// sent cut and cannot be allowed from Agora.
	PermissionInputMax = 65536
)

// formatDate: Agora's timestamp (UTC, to the microsecond).
const formatDate = "2006-01-02T15:04:05.000000Z"

// PermissionOptions: what the hook can return to Claude Code.
var PermissionOptions = []string{"autoriser", "refuser"}

// placedPermissionRe: the Go hook shim of PermissionRequest.
var placedPermissionRe = regexp.MustCompile(`agora(\.exe)?["']? (cale|shim) claude permission`)

// AnswerPermission: contract.AnswersPermission — the output of the
// `PermissionRequest` hook (official Claude Code API): `allow` (this time), or
// `deny` with the reason, which the model reads.
func (*Claude) AnswerPermission(allow bool, pattern string) []byte {
	d := pyjson.O("behavior", "allow")
	if !allow {
		m := strings.TrimSpace(pattern)
		if m == "" {
			m = "denied by the human from Agora"
		} else {
			m = "denied by the human from Agora: " + m
		}
		d = pyjson.O("behavior", "deny", "message", m)
	}
	return []byte(pyjson.Dumps(pyjson.O("hookSpecificOutput",
		pyjson.O("hookEventName", "PermissionRequest", "decision", d)), -1) + "\n")
}

// AnswerPermissionCondition: Agora's PermissionRequest hook is set.
func (c *Claude) AnswerPermissionCondition(*contract.LocalSession) string {
	if !placedHook(c.root, "PermissionRequest", placedPermissionRe) {
		return "Agora PermissionRequest hook missing from ~/.claude/settings.json (re-run agora install)"
	}
	return ""
}

// requestID: 16 random bytes, in URL base64 (22 characters).
func requestID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err) // no source of randomness: nothing goes out (the hook shim recovers, exit 0)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// textInput: the tool input as compact JSON (sorted keys, no HTML escaping),
// as Agora will show it.
func textInput(v any) (string, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return "", err
	}
	return strings.TrimRight(buf.String(), "\n"), nil
}

// cutUTF8: at most `n` bytes, without cutting a character.
func cutUTF8(s string, n int) string {
	if len(s) <= n {
		return s
	}
	s = s[:n]
	for len(s) > 0 && !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}

// RequestFromHook: the request drawn from the PermissionRequest hook input
// (`tool_name`, `tool_input`, `session_id`). Claude Code's
// `permission_suggestions` are ignored. Beyond 64 KiB, the input is cut
// (`InputTruncated`), the fingerprint remaining that of the whole input.
func RequestFromHook(data map[string]any, now time.Time, id string) (contract.PermissionRequest, error) {
	key := strings.TrimSpace(chain(data["session_id"]))
	tool := strings.TrimSpace(chain(data["tool_name"]))
	if key == "" || tool == "" {
		return contract.PermissionRequest{}, errors.New("input missing session_id or tool_name")
	}
	entry, err := textInput(pyjson.Or(data["tool_input"], map[string]any{}))
	if err != nil {
		return contract.PermissionRequest{}, err
	}
	sum := sha256.Sum256([]byte(entry))
	d := contract.PermissionRequest{Tool: Tool, Key: key, RequestID: id, ToolName: tool,
		Input: entry, InputSHA256: hex.EncodeToString(sum[:]),
		Options: append([]string(nil), PermissionOptions...),
		Since:   now.UTC().Format(formatDate), ExpiresAt: now.Add(PermissionDeadline).UTC().Format(formatDate)}
	if len(entry) > PermissionInputMax {
		d.Input, d.InputTruncated = cutUTF8(entry, PermissionInputMax), true
	}
	return d, nil
}

// PermissionOutput: what the hook shim writes to the tool from the service's
// answer; nil: nothing (the terminal dialog stays). A decision only holds for the
// requested input (equal fingerprint); never "allow" for a cut input.
func PermissionOutput(r contract.AnswersPermission, d contract.PermissionRequest, resp map[string]any) []byte {
	if resp == nil || chain(resp["input_sha256"]) != d.InputSHA256 {
		return nil
	}
	switch chain(resp["decision"]) {
	case "allow":
		if d.InputTruncated {
			return nil
		}
		return r.AnswerPermission(true, "")
	case "deny":
		return r.AnswerPermission(false, chain(resp["reason"]))
	}
	return nil
}

// shimPermission: the PermissionRequest hook. Always exit code 0, nothing on
// standard output without a human decision.
func (c *Claude) shimPermission(data map[string]any, env map[string]string, svc contract.ShimService, output io.Writer) int {
	if len(data) == 0 || env["AGORA_OFF"] == "1" {
		return 0
	}
	key := strings.TrimSpace(chain(data["session_id"]))
	if key == "" || svc.Unsubscribed(key) || nonInteractiveLaunch(env, c.machine) {
		return 0 // a session Agora does not know: nothing to relay
	}
	sp, ok := svc.(contract.PermissionService)
	if !ok {
		return 0
	}
	d, err := RequestFromHook(data, time.Now(), requestID())
	if err != nil {
		svc.Log("permission not relayed: " + err.Error())
		return 0
	}
	if b := PermissionOutput(c, d, sp.RequestPermission(d, PermissionDeadline+permissionMargin)); b != nil {
		_, _ = output.Write(b)
	}
	return 0
}
