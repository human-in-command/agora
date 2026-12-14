package operations

import (
	"strings"
	"testing"

	"agora/connector/internal/local"
	"agora/connector/internal/pyjson"
)

func TestPulseShowsQuadrupletWhenMetadataPresent(t *testing.T) {
	payload := pyjson.O("items", []any{
		pyjson.O(
			"handle", "worker-opencode@workstation",
			"machine", "workstation",
			"agent_type", "opencode",
			"sessions", []any{
				pyjson.O(
					"session_id", int64(77),
					"code", "abc12",
					"role", "Builder",
					"state", "listening",
					"account_label", "Local Gateway",
					"provider", "local",
					"model", "local/qwen-35b",
				),
			},
		),
	})
	g := NewOnes(func(method, path string, body any) (any, error) {
		return payload, nil
	}, &local.Identification{SessionID: 1}, nil)

	out, err := g.pulse(A{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := `worker-opencode@workstation#abc12 "Builder" · listening · workstation · opencode · Local Gateway · local/qwen-35b`
	if out.Text != want {
		t.Errorf("pulse quadruplet output:\ngot:\n%s\nwant:\n%s", out.Text, want)
	}
}

func TestSpawnShowsResolvedAccountAndModelWhenPresent(t *testing.T) {
	g, _ := fakeOperations(pyjson.O(
		"id", int64(91),
		"state", "pending",
		"tool", "opencode",
		"account_label", "Local Gateway",
		"model", "local/qwen-35b",
		"action", pyjson.O("id", int64(91), "state", "pending"),
	), nil)
	out, err := g.launch(A{
		"thread":  int64(42),
		"machine": "workstation",
		"tool":    "opencode",
		"role":    "Builder",
		"repo":    "demo",
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.Text, `opencode on workstation (Local Gateway · local/qwen-35b), role "Builder"`) {
		t.Fatalf("expected quadruplet in spawn output, got: %s", out.Text)
	}
}
