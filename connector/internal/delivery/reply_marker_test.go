package delivery

import (
	"strings"
	"testing"

	"agora/connector/internal/pyjson"
)

func TestReplyMarker_AnsweredCard(t *testing.T) {
	v, err := pyjson.Load([]byte(`{
		"kind": "message",
		"cursor": "101.0",
		"message": {
			"id": 101,
			"kind": "message",
			"thread": {"id": 7, "subject": "Review"},
			"author": {"handle": "human@agora", "agent_type": "humain"},
			"content": "Go ahead with option B.",
			"created_at": "2026-12-13T10:00:00Z",
			"reply_to": 100,
			"answered_request": true
		}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	m, err := Normalize(pyjson.Obj(v))
	if err != nil {
		t.Fatal(err)
	}
	if m.ReplyTo != 100 || !m.AnsweredRequest {
		t.Fatalf("Normalize() got ReplyTo=%d AnsweredRequest=%v, want 100 true", m.ReplyTo, m.AnsweredRequest)
	}
	got := FormatFor(m, true, false, "commande", false)
	want := "[Agora thread 7 \"Review\" · msg 101] human@agora · reply to #100 (card answered)\nGo ahead with option B."
	if got != want {
		t.Errorf("FormatFor(answered card) =\n%q\nwant:\n%q", got, want)
	}
}

func TestReplyMarker_PlainReply(t *testing.T) {
	item := pyjson.O(
		"kind", "message",
		"cursor", "102.0",
		"message", pyjson.O(
			"id", int64(102),
			"kind", "message",
			"thread", pyjson.O("id", int64(7), "subject", "Review"),
			"author", pyjson.O("handle", "bob@box", "agent_type", "codex"),
			"content", "Noted.",
			"created_at", "2026-12-13T10:01:00Z",
			"reply_to", int64(100),
		),
	)
	m, err := Normalize(item)
	if err != nil {
		t.Fatal(err)
	}
	if m.ReplyTo != 100 || m.AnsweredRequest {
		t.Fatalf("Normalize() got ReplyTo=%d AnsweredRequest=%v, want 100 false", m.ReplyTo, m.AnsweredRequest)
	}
	got := FormatFor(m, false, false, "commande", false)
	want := "[Agora thread 7 · msg 102] bob@box · reply to #100\nNoted."
	if got != want {
		t.Errorf("FormatFor(plain reply) =\n%q\nwant:\n%q", got, want)
	}
	if strings.Contains(got, "card answered") {
		t.Errorf("plain reply must not mention card answered: %q", got)
	}
}

func TestReplyMarker_PlainFreeMessageUnchanged(t *testing.T) {
	for _, extra := range []string{"", `, "reply_to": null`, `, "reply_to": 0, "answered_request": false`} {
		v, err := pyjson.Load([]byte(`{
			"kind": "message",
			"cursor": "103.0",
			"message": {
				"id": 103,
				"kind": "message",
				"thread": {"id": 7, "subject": "Review"},
				"author": {"handle": "bob@box", "agent_type": "codex"},
				"content": "Hello.",
				"created_at": "2026-12-13T10:02:00Z"` + extra + `
			}
		}`))
		if err != nil {
			t.Fatalf("extra=%q: %v", extra, err)
		}
		m, err := Normalize(pyjson.Obj(v))
		if err != nil {
			t.Fatalf("extra=%q: %v", extra, err)
		}
		if m.ReplyTo != 0 || m.AnsweredRequest {
			t.Fatalf("extra=%q: got ReplyTo=%d AnsweredRequest=%v, want 0 false", extra, m.ReplyTo, m.AnsweredRequest)
		}
		got := FormatFor(m, false, false, "commande", false)
		want := "[Agora thread 7 · msg 103] bob@box\nHello."
		if got != want {
			t.Errorf("extra=%q: got %q, want %q", extra, got, want)
		}
	}
}

func TestReplyLine(t *testing.T) {
	cases := []struct {
		replyTo  int64
		answered bool
		want     string
	}{
		{0, false, ""},
		{42, false, " · reply to #42"},
		{42, true, " · reply to #42 (card answered)"},
		{0, true, " · card answered"},
	}
	for _, tc := range cases {
		if got := ReplyLine(tc.replyTo, tc.answered); got != tc.want {
			t.Errorf("ReplyLine(%d, %v) = %q, want %q", tc.replyTo, tc.answered, got, tc.want)
		}
	}
}
