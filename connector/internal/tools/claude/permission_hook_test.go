package claude

// The hook shim of the PermissionRequest hook. The connector never decides: the
// hook shim only writes a decision if the service returns the human's for THIS
// input; otherwise nothing (the terminal dialog stays). Never "always allow".

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"agora/connector/internal/contract"
	"agora/connector/internal/hooks"
)

type trialPermissionService struct {
	trialService
	resp     func(d contract.PermissionRequest) map[string]any
	requests []contract.PermissionRequest
	timeout  time.Duration
}

func (s *trialPermissionService) RequestPermission(d contract.PermissionRequest, timeout time.Duration) map[string]any {
	s.requests = append(s.requests, d)
	s.timeout = timeout
	if s.resp == nil {
		return nil
	}
	return s.resp(d)
}

var trialNow = time.Date(2026, 11, 12, 14, 0, 0, 0, time.UTC)

func hookInput() map[string]any {
	return map[string]any{"session_id": "cle-1", "hook_event_name": "PermissionRequest", "tool_name": "Bash",
		"tool_input":             map[string]any{"command": "rm -rf /tmp/x", "description": "Lister <inoffensif>"},
		"permission_suggestions": []any{map[string]any{"type": "setMode", "mode": "acceptEdits"}}}
}

func TestRequestFromHook(t *testing.T) {
	d, err := RequestFromHook(hookInput(), trialNow, "abcdefghijklmnopqrstuv")
	if err != nil {
		t.Fatal(err)
	}
	if d.Key != "cle-1" || d.ToolName != "Bash" || d.Tool != Tool || d.RequestID != "abcdefghijklmnopqrstuv" {
		t.Errorf("%+v", d)
	}
	// The whole input (description included: nothing hidden), without HTML escaping.
	if d.Input != `{"command":"rm -rf /tmp/x","description":"Lister <inoffensif>"}` {
		t.Errorf("entrée %q", d.Input)
	}
	s := sha256.Sum256([]byte(d.Input))
	if d.InputSHA256 != hex.EncodeToString(s[:]) || d.InputTruncated {
		t.Errorf("empreinte %s, coupée %v", d.InputSHA256, d.InputTruncated)
	}
	if strings.Contains(d.Input, "setMode") {
		t.Error("les permission_suggestions ne passent pas")
	}
	if d.Since != "2026-11-12T14:00:00.000000Z" || d.ExpiresAt != "2026-11-12T14:55:00.000000Z" {
		t.Errorf("%s → %s", d.Since, d.ExpiresAt)
	}
	if strings.Join(d.Options, ",") != "autoriser,refuser" {
		t.Errorf("options %v", d.Options)
	}
	if _, err := RequestFromHook(map[string]any{"session_id": "c"}, trialNow, "x"); err == nil {
		t.Error("sans tool_name : refusée")
	}
}

func TestRequestInputCut(t *testing.T) {
	e := hookInput()
	// 20,000 bytes pass whole (the limit was 8 KiB).
	e["tool_input"] = map[string]any{"command": strings.Repeat("é", 10000)}
	if d, err := RequestFromHook(e, trialNow, "abcdefghijklmnopqrstuv"); err != nil || d.InputTruncated {
		t.Fatalf("20 000 octets : coupée %v, %v", d.InputTruncated, err)
	}
	e["tool_input"] = map[string]any{"command": strings.Repeat("é", 40000)} // 80,000 bytes
	d, err := RequestFromHook(e, trialNow, "abcdefghijklmnopqrstuv")
	if err != nil {
		t.Fatal(err)
	}
	wholeOne, _ := textInput(e["tool_input"])
	s := sha256.Sum256([]byte(wholeOne))
	if !d.InputTruncated || len(d.Input) > PermissionInputMax || d.InputSHA256 != hex.EncodeToString(s[:]) {
		t.Errorf("coupée %v, %d octets", d.InputTruncated, len(d.Input))
	}
	if !utf8.ValidString(d.Input) {
		t.Error("un caractère coupé en deux")
	}
}

func TestPermissionOutput(t *testing.T) {
	c := &Claude{}
	d, _ := RequestFromHook(hookInput(), trialNow, "abcdefghijklmnopqrstuv")
	resp := func(kv ...any) map[string]any {
		m := map[string]any{"input_sha256": d.InputSHA256}
		for i := 0; i+1 < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	}
	if b := PermissionOutput(c, d, resp("decision", "allow")); string(b) !=
		`{"hookSpecificOutput": {"hookEventName": "PermissionRequest", "decision": {"behavior": "allow"}}}`+"\n" {
		t.Errorf("autoriser : %s", b)
	}
	b := PermissionOutput(c, d, resp("decision", "deny", "reason", "pas ici"))
	if !strings.Contains(string(b), `"behavior": "deny"`) || !strings.Contains(string(b), "pas ici") {
		t.Errorf("refuser : %s", b)
	}
	// Never a permanent rule nor a mode change.
	for _, s := range []string{string(PermissionOutput(c, d, resp("decision", "allow"))), string(b)} {
		if strings.Contains(s, "updatedPermissions") || strings.Contains(s, "updatedInput") || strings.Contains(s, "setMode") {
			t.Errorf("sortie %s", s)
		}
	}
	// Nothing: silent service, no decision, unknown decision, another input.
	for name, r := range map[string]map[string]any{
		"muet": nil, "ouverte": resp("state", "open"), "expiree": resp("state", "expired"),
		"toujours":       resp("decision", "toujours"),
		"autre entrée":   {"decision": "allow", "input_sha256": strings.Repeat("0", 64)},
		"sans empreinte": {"decision": "allow"},
	} {
		if b := PermissionOutput(c, d, r); b != nil {
			t.Errorf("%s : %s", name, b)
		}
	}
	// Cut input: never "allow"; "deny" passes.
	dc := d
	dc.InputTruncated = true
	if b := PermissionOutput(c, dc, resp("decision", "allow")); b != nil {
		t.Errorf("coupée autorisée : %s", b)
	}
	if b := PermissionOutput(c, dc, resp("decision", "deny")); b == nil {
		t.Error("coupée : refuser doit passer")
	}
}

func TestShimPermission(t *testing.T) {
	c := &Claude{machine: machineWithoutAncestry{}}
	allowed := func(d contract.PermissionRequest) map[string]any {
		return map[string]any{"decision": "allow", "input_sha256": d.InputSHA256}
	}
	var output bytes.Buffer
	svc := &trialPermissionService{resp: allowed}
	if code := c.Run("permission", mustJSON(hookInput()), nil, svc, &output, &bytes.Buffer{}); code != 0 {
		t.Fatalf("code %d", code)
	}
	if len(svc.requests) != 1 || !strings.Contains(output.String(), `"allow"`) {
		t.Fatalf("demandes %d, sortie %q", len(svc.requests), output.String())
	}
	if svc.timeout <= PermissionDeadline || svc.timeout >= time.Duration(PermissionHookTimeout)*time.Second {
		t.Errorf("délai %v : au-delà de l'échéance, en deçà du timeout du hook", svc.timeout)
	}
	// Nothing is relayed, nothing is written: AGORA_OFF, unsubscribed, no session,
	// service without the command, silent service.
	cases := map[string]struct {
		env  []string
		data map[string]any
		svc  contract.ShimService
	}{
		"AGORA_OFF":     {[]string{"AGORA_OFF=1"}, hookInput(), &trialPermissionService{resp: allowed}},
		"désabonnée":    {nil, hookInput(), &trialPermissionService{trialService: trialService{unsubscribe: true}, resp: allowed}},
		"sans session":  {nil, map[string]any{"tool_name": "Bash"}, &trialPermissionService{resp: allowed}},
		"vieux service": {nil, hookInput(), &trialService{}},
		"muet":          {nil, hookInput(), &trialPermissionService{}},
	}
	for name, x := range cases {
		var s bytes.Buffer
		if code := c.Run("permission", mustJSON(x.data), x.env, x.svc, &s, &bytes.Buffer{}); code != 0 || s.Len() != 0 {
			t.Errorf("%s : code %d, sortie %q", name, code, s.String())
		}
	}
	// Run by Cursor (Claude's hooks for compatibility): nothing.
	e := hookInput()
	e["cursor_version"] = "1.0"
	svc = &trialPermissionService{resp: allowed}
	var s bytes.Buffer
	c.Run("permission", mustJSON(e), nil, svc, &s, &bytes.Buffer{})
	if len(svc.requests) != 0 || s.Len() != 0 {
		t.Errorf("cursor : %d demandes", len(svc.requests))
	}
}

func mustJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

func TestPermissionHookPlaced(t *testing.T) {
	var seen *hooks.Hook
	for _, h := range ClaudeHooks("/home/x/.agora/bin/agora") {
		if h.Event == "PermissionRequest" {
			h := h
			seen = &h
		}
	}
	if seen == nil || !strings.HasSuffix(seen.Command, " cale claude permission") || seen.Timeout != PermissionHookTimeout ||
		seen.Matcher != "" {
		t.Fatalf("%+v", seen)
	}
	if time.Duration(PermissionHookTimeout)*time.Second <= PermissionDeadline+permissionMargin {
		t.Error("le timeout du hook doit dépasser l'échéance et sa marge : la cale rend la main elle-même")
	}
	// The capability's condition follows the settings file.
	d := t.TempDir()
	c := &Claude{root: d}
	if c.AnswerPermissionCondition(nil) == "" {
		t.Error("sans réglages : la capacité n'est pas présente")
	}
	if _, err := ClaudeFile(d).InstallHooks(ClaudeHooks("/home/x/.agora/bin/agora"), t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if r := c.AnswerPermissionCondition(nil); r != "" {
		b, _ := os.ReadFile(filepath.Join(d, "settings.json"))
		t.Errorf("hook posé : %q\n%s", r, b)
	}
	b, _ := os.ReadFile(filepath.Join(d, "settings.json"))
	if !strings.Contains(string(b), `"timeout": 3600`) {
		t.Errorf("timeout absent :\n%s", b)
	}
	if _, ok := any(c).(contract.AnswersPermission); !ok {
		t.Error("Claude n'implémente pas contrat.RepondPermission")
	}
}
