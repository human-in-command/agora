package app

import (
	"context"
	"testing"

	"agora/server/internal/domain"
)

// A tool the built-in catalog does not list (Cursor) is only known by what the machine declares:
// a level asked with it picks among those models, never `auto`, never a max model unasked.
func TestLaunchWithDeclaredOnlyToolFollowsTheLevel(t *testing.T) {
	installations := []domain.Installation{
		{ID: 1, MachineID: 10, Tool: "cursor-agent", Capabilities: []byte(
			`{"models":["auto","claude-sonnet-5-5-medium","claude-sonnet-5-5-medium-fast","claude-opus-5-5-high","claude-fable-5-2-high"]}`)},
	}
	svc, _, _ := newSpawnCatalogTestEnv(installations, nil, nil)
	actor := domain.Actor{Kind: domain.ActorOperator, UserID: 1}
	ctx := context.Background()

	cases := []struct{ level, want string }{
		{"", "claude-sonnet-5-5-medium"}, // no level: standard
		{"standard", "claude-sonnet-5-5-medium"},
		{"expert", "claude-opus-5-5-high"},
	}
	for _, c := range cases {
		res, err := svc.LaunchSession(ctx, actor, LaunchSessionInput{
			Machine: "workstation", Tool: "cursor-agent", Level: c.level, Role: "Worker",
		})
		if err != nil || res.ChosenModel != c.want {
			t.Fatalf("level %q: model %q err %v, want %s", c.level, res.ChosenModel, err, c.want)
		}
	}
}
