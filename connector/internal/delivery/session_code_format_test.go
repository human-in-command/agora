package delivery

import (
	"strings"
	"testing"

	"agora/connector/internal/pyjson"
)

func TestNormalizeAndFormatForSessionCode(t *testing.T) {
	item := pyjson.O(
		"kind", "message",
		"cursor", "10.0",
		"message", pyjson.O(
			"id", int64(42),
			"thread", pyjson.O("id", int64(7), "subject", "Sync"),
			"author", pyjson.O(
				"handle", "agent@machine",
				"session_code", "fw2u2",
				"session_role", "Architect",
			),
			"content", "hello",
			"created_at", "2026-10-01T10:00:00Z",
		),
	)
	m, err := Normalize(item)
	if err != nil {
		t.Fatal(err)
	}
	if m.Code != "fw2u2" {
		t.Fatalf("Normalize().Code = %q, want %q", m.Code, "fw2u2")
	}

	got := FormatFor(m, true, false, "commande", false)
	wantHead := `[Agora thread 7 "Sync" · msg 42] agent@machine#fw2u2 "Architect"`
	if !strings.HasPrefix(got, wantHead+"\nhello") {
		t.Errorf("FormatFor(code+role) =\n%s\nwant prefix:\n%s", got, wantHead+"\nhello")
	}

	m.Role = ""
	gotNoRole := FormatFor(m, false, false, "commande", false)
	wantNoRole := "[Agora thread 7 · msg 42] agent@machine#fw2u2\nhello"
	if gotNoRole != wantNoRole {
		t.Errorf("FormatFor(code only) = %q, want %q", gotNoRole, wantNoRole)
	}

	m.Code = ""
	m.Author = "human@agora"
	gotHuman := FormatFor(m, false, false, "commande", false)
	wantHuman := "[Agora thread 7 · msg 42] human@agora\nhello"
	if gotHuman != wantHuman {
		t.Errorf("FormatFor(no code) = %q, want %q", gotHuman, wantHuman)
	}
}

func TestLineForSessionCode(t *testing.T) {
	cases := []struct {
		name    string
		purpose *pyjson.Object
		want    string
	}{
		{
			name: "handle with session_code and session_name",
			purpose: pyjson.O(
				"handle", "agent@machine",
				"session_code", "fw2u2",
				"session_name", "Architect",
				"for_me", false,
			),
			want: ` · for "Architect" (agent@machine#fw2u2), not for you`,
		},
		{
			name: "handle with session_code only",
			purpose: pyjson.O(
				"handle", "agent@machine",
				"session_code", "fw2u2",
			),
			want: " · for agent@machine#fw2u2",
		},
		{
			name: "handle without session_code",
			purpose: pyjson.O(
				"handle", "agent@machine",
				"session_name", "Architect",
			),
			want: ` · for "Architect" (agent@machine)`,
		},
		{
			name:    "for_me true",
			purpose: pyjson.O("for_me", true, "handle", "agent@machine", "session_code", "fw2u2"),
			want:    " · for you",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := LineFor(tc.purpose); got != tc.want {
				t.Errorf("LineFor() = %q, want %q", got, tc.want)
			}
		})
	}
}
