package operations

import (
	"errors"
	"testing"

	"agora/connector/internal/api"
	"agora/connector/internal/cmdusage"
	"agora/connector/internal/grammar"
	"agora/connector/internal/local"
	"agora/connector/internal/pyjson"
)

func TestOutcomeSeparatesRefusalsFromErrors(t *testing.T) {
	for _, c := range []struct {
		name          string
		u             use
		code          int
		outcome, slug string
	}{
		{"served", use{}, grammar.OK, cmdusage.OK, ""},
		{"guardrail", use{err: api.NewRefusal(409, map[string]any{"error": "not_received"})}, grammar.REFUSAL, cmdusage.Refused, "not_received"},
		{"right", use{err: api.NewRefusal(403, map[string]any{"error": "access_denied"})}, grammar.REFUSAL, cmdusage.Refused, "access_denied"},
		{"not found", use{err: api.NewRefusal(404, nil)}, grammar.REFUSAL, cmdusage.Error, "http_404"},
		{"server", use{err: api.NewRefusal(500, nil)}, grammar.REFUSAL, cmdusage.Error, "http_500"},
		{"stale", use{err: &local.LocalRefusal{Code: "stale_version"}}, grammar.REFUSAL, cmdusage.Refused, "stale_version"},
		{"stranger", use{err: &local.LocalRefusal{Code: "unknown_session"}}, grammar.REFUSAL, cmdusage.Error, "unknown_session"},
		{"excluded", use{slug: "excluded_tool"}, grammar.REFUSAL, cmdusage.Refused, "excluded_tool"},
		{"broken", use{err: errors.New("boom")}, grammar.REFUSAL, cmdusage.Error, "connector_error"},
		{"usage", use{}, grammar.USAGE, cmdusage.Error, "usage"},
		{"half", use{}, grammar.REFUSAL, cmdusage.Error, "incomplete"},
	} {
		if o, s := c.u.outcome(c.code); o != c.outcome || s != c.slug {
			t.Errorf("%s: %s/%s, want %s/%s", c.name, o, s, c.outcome, c.slug)
		}
	}
}

func TestProjectsUsageTellsReadingFromEditing(t *testing.T) {
	for op, want := range map[string]string{
		"": "projects", "list": "projects", "a typed search": "projects",
		"show": "projects-show", "voir": "projects-show", "Show": "projects-show",
		"edit": "projects-edit", "describe": "projects-edit", "verify": "projects-edit",
	} {
		if got := projectsUsage(op); got != want {
			t.Errorf("%q: %s, want %s", op, got, want)
		}
	}
}

func TestHandleCountsCommandsAndNothingTyped(t *testing.T) {
	g, err := grammar.Embedded()
	if err != nil {
		t.Fatal(err)
	}
	var sent []cmdusage.Total
	sv := &Service{Machine: fakeMachine{}, Grammar: g,
		API: func(string, string, any, int64) (any, error) { return pyjson.O("sessions", []any{}), nil },
		Usage: &cmdusage.Collector{Send: func(l []cmdusage.Total) error {
			sent = append(sent, l...)
			return nil
		}}}
	ask := func(command string, operation ...any) {
		args := map[string]any{}
		if len(operation) > 0 {
			args["operation"] = operation[0]
		}
		sv.Handle(map[string]any{"v": int64(g.Protocol), "command": command, "args": args}, 4242, true)
	}
	ask("ping")
	ask("help")
	ask("my secret word")
	ask("whoami")
	ask("projects", "show")
	sv.Usage.Flush()
	got := map[string]string{}
	for _, x := range sent {
		got[x.Command] = x.Outcome + "/" + x.Error
	}
	if len(got) != 3 || got["projects-show"] != "error/unknown_session" || got[cmdusage.Unknown] != "error/usage" || got["whoami"] != "error/unknown_session" {
		t.Fatalf("got %+v", got)
	}
}
