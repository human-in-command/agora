package operations

import (
	"strings"
	"testing"

	"agora/connector/internal/pyjson"
)

func TestCLIContractOperationsParsing(t *testing.T) {
	t.Run("thread pending invitations with and without expiry", func(t *testing.T) {
		g, _ := fakeOperations(pyjson.O(
			"id", int64(42),
			"subject", "Contract check",
			"state", "open",
			"participants", []any{},
			"pending_invitations", []any{
				pyjson.O("agent", "worker@host-a", "expires_at", "2026-12-07T15:30:00Z"),
				pyjson.O("target_agent_name", "partner-bot", "expires_at", nil),
			},
			"me", pyjson.O("participant", true),
		), nil)
		out, err := g.thread(A{"thread": int64(42)}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.Text, "Pending invitations: worker@host-a (until ") {
			t.Fatalf("missing timed pending invitation: %s", out.Text)
		}
		if !strings.Contains(out.Text, ", partner-bot") {
			t.Fatalf("missing approval pending invitation without expiry: %s", out.Text)
		}
	})

	t.Run("invite pending approval flag", func(t *testing.T) {
		g, _ := fakeOperations(pyjson.O(
			"pending", true,
			"pending_invitation", true,
			"participant", pyjson.O("name", "partner-bot"),
		), nil)
		out, err := g.invite(A{"thread": int64(42), "addresses": []any{"partner-bot"}}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.Text, "invitation waiting for its next session") {
			t.Fatalf("unexpected invite output: %s", out.Text)
		}
	})

	t.Run("invite already in thread", func(t *testing.T) {
		g, _ := fakeOperations(pyjson.O(
			"added", false,
			"participant", pyjson.O("name", "partner-bot"),
		), nil)
		out, err := g.invite(A{"thread": int64(42), "addresses": []any{"partner-bot"}}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.Text, "ok partner-bot is already in thread 42") {
			t.Fatalf("expected already-in-thread output: %s", out.Text)
		}
		if strings.Contains(out.Text, "joins thread") {
			t.Fatalf("already-present invite must not read as a new join: %s", out.Text)
		}
	})

	t.Run("invite newly added", func(t *testing.T) {
		g, _ := fakeOperations(pyjson.O(
			"added", true,
			"participant", pyjson.O("name", "partner-bot"),
		), nil)
		out, err := g.invite(A{"thread": int64(42), "addresses": []any{"partner-bot"}}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.Text, "ok partner-bot joins thread 42") {
			t.Fatalf("expected joins output for a new participant: %s", out.Text)
		}
	})

	t.Run("invite pending offline invitation is not already-in-thread", func(t *testing.T) {
		g, _ := fakeOperations(pyjson.O(
			"added", false,
			"pending_invitation", true,
			"participant", pyjson.O("name", "partner-bot"),
		), nil)
		out, err := g.invite(A{"thread": int64(42), "addresses": []any{"partner-bot"}}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.Text, "ok partner-bot joins thread 42 — invitation waiting for its next session") {
			t.Fatalf("expected pending-invitation output: %s", out.Text)
		}
		if strings.Contains(out.Text, "already in thread") {
			t.Fatalf("pending invitation must not read as already in thread: %s", out.Text)
		}
	})

	t.Run("spawn auto tool from top-level and english parameters", func(t *testing.T) {
		g, _ := fakeOperations(pyjson.O(
			"id", int64(88),
			"state", "pending",
			"tool", "codex",
			"action", pyjson.O("id", int64(88), "state", "pending", "parameters", pyjson.O("tool", "codex")),
		), nil)
		out, err := g.launch(A{"thread": int64(42), "machine": "host-a", "role": "Worker", "repo": "demo"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.Text, "codex on host-a") {
			t.Fatalf("expected resolved tool codex, got: %s", out.Text)
		}
	})

	t.Run("spawn states the level fallback", func(t *testing.T) {
		g, _ := fakeOperations(pyjson.O(
			"id", int64(89),
			"tool", "claude-code",
			"level_fallback", pyjson.O("line", "Level expert requested, advanced obtained: x (subscription saturated)."),
		), nil)
		out, err := g.launch(A{"thread": int64(42), "machine": "host-a", "role": "Worker", "repo": "demo", "level": "expert"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.Text, "\nLevel expert requested, advanced obtained: x (subscription saturated).\n") {
			t.Fatalf("missing level fallback: %s", out.Text)
		}
	})

	t.Run("pulse delivery_blocked object and query filters", func(t *testing.T) {
		g, seen := fakeOperations(pyjson.O(
			"items", []any{
				pyjson.O(
					"handle", "worker@host-a",
					"sessions", []any{
						pyjson.O(
							"session_id", int64(5),
							"code", "abc12",
							"state", "listening",
							"delivery_blocked", pyjson.O("reason", "guard active", "since", "2026-12-07T14:00:00Z"),
						),
					},
				),
			},
		), nil)
		out, err := g.pulse(A{"machine": "host-a", "agent": "worker"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.Text, "delivery blocked: guard active") {
			t.Fatalf("missing delivery blocked reason: %s", out.Text)
		}
		if len(*seen) != 1 || !strings.Contains((*seen)[0].path, "machine=host-a") || !strings.Contains((*seen)[0].path, "agent=worker") {
			t.Fatalf("expected machine and agent query filters, got %+v", *seen)
		}
	})
}
