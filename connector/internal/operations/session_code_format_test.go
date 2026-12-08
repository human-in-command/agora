package operations

import (
	"strings"
	"testing"

	"agora/connector/internal/grammar"
	"agora/connector/internal/local"
	"agora/connector/internal/pyjson"
)

func TestWhoCanonicalAddress(t *testing.T) {
	cases := []struct {
		name  string
		ident *pyjson.Object
		want  string
	}{
		{
			name:  "code and role",
			ident: pyjson.O("handle", "agent@machine", "session_code", "fw2u2", "session_role", "Architect"),
			want:  `agent@machine#fw2u2 "Architect"`,
		},
		{
			name:  "code without role",
			ident: pyjson.O("handle", "agent@machine", "session_code", "fw2u2"),
			want:  "agent@machine#fw2u2",
		},
		{
			name:  "human without code or role",
			ident: pyjson.O("handle", "human@agora"),
			want:  "human@agora",
		},
		{
			name:  "role without code",
			ident: pyjson.O("handle", "agent@machine", "session_role", "Worker"),
			want:  `agent@machine "Worker"`,
		},
		{
			name:  "nil identity",
			ident: nil,
			want:  "Agora",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Who(tc.ident); got != tc.want {
				t.Errorf("Who() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestPulseCanonicalAddress(t *testing.T) {
	payload := pyjson.O("items", []any{
		pyjson.O("handle", "agent@machine", "sessions", []any{
			pyjson.O("session_id", int64(4971), "code", "fw2u2", "role", "Architect", "state", "listening"),
			pyjson.O("session_id", int64(4972), "code", "abc12", "state", "busy"),
			pyjson.O("session_id", int64(77), "role", "Legacy", "state", "listening"),
		}),
	})
	g := NewOnes(func(method, path string, body any) (any, error) {
		return payload, nil
	}, &local.Identification{SessionID: 1}, nil)

	out, err := g.pulse(A{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Join([]string{
		`agent@machine#fw2u2 "Architect" · listening`,
		`agent@machine#abc12 · busy`,
		`agent@machine "Legacy" #77 · listening`,
	}, "\n")
	if out.Text != want {
		t.Errorf("pulse output:\ngot:\n%s\nwant:\n%s", out.Text, want)
	}
	if strings.Contains(out.Text, "#4971") || strings.Contains(out.Text, "#4972") {
		t.Errorf("pulse output leaked numeric session id when code was present:\n%s", out.Text)
	}
}

func TestWhoamiCanonicalAddress(t *testing.T) {
	gr, err := grammar.Embedded()
	if err != nil {
		t.Fatal(err)
	}
	sessions := []any{
		pyjson.O(
			"session_id", int64(4971),
			"code", "fw2u2",
			"handle", "agent@machine",
			"agent_type", "gemini",
			"session_key", "key-4971",
		),
	}
	sv := &Service{
		API: func(method, path string, body any, session int64) (any, error) {
			if path == "/api/v3/connector/sessions" {
				return pyjson.O("sessions", sessions), nil
			}
			return pyjson.O("metrics", nil, "launched", []any{
				pyjson.O("action_id", int64(900), "code", "xyz99", "role", "Worker", "declared", true),
			}), nil
		},
		Machine: fakeMachine{},
		Grammar: gr,
	}
	rep := sv.Handle(map[string]any{
		"v": gr.Protocol, "command": "whoami", "args": map[string]any{},
		"hints": map[string]any{"AGORA_SESSION_ID": "4971"},
	}, 0, false)
	got := pyjson.Str(rep.Get("output"))
	if !strings.Contains(got, "agent@machine#fw2u2 (session #4971, gemini)") {
		t.Errorf("whoami missing canonical handle#code:\n%s", got)
	}
	if !strings.Contains(got, `#900 "Worker" (#xyz99)`) {
		t.Errorf("whoami launchedLines missing #code:\n%s", got)
	}
}
